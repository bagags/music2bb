package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	music2bb "github.com/bagags/music2bb-go"
)

// conversionSession is the shared controller boundary used by both terminal
// frontends. It owns conversion policy while leaving presentation to the
// caller.
type conversionSession struct {
	backend      Backend
	browser      BrowserManager
	rawURL       string
	options      convertOptions
	policy       music2bb.BrowserPolicy
	loginMu      sync.Mutex
	account      music2bb.Account
	loggedIn     bool
	writeBlocked bool
	haltReason   music2bb.RiskControlReason
	state        *conversionState
	refreshOnce  sync.Once
	refreshErr   error
	telemetryMu  sync.Mutex
	telemetry    conversionTelemetry
	fingerprint  matchFingerprint
	profileMu    sync.Mutex
}

type conversionTelemetry struct {
	anonymousRequests int
	sessionRequests   int
	cacheHits         int
	budgetCapacity    int
}

func newConversionSession(backend Backend, browser BrowserManager, rawURL string, options convertOptions, policy music2bb.BrowserPolicy) *conversionSession {
	if options.target == "" {
		options.target = music2bb.TargetBilibili
	}
	session := &conversionSession{backend: backend, browser: browser, rawURL: rawURL, options: options, policy: policy}
	if provider, ok := backend.(interface{ PersistentStatePaths() (string, string) }); ok {
		configDir, _ := provider.PersistentStatePaths()
		session.state = newConversionStateForTarget(configDir, options.target, rawURL, time.Now)
	}
	return session
}

func (s *conversionSession) setMatchFingerprint(fingerprint matchFingerprint) {
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	s.fingerprint = fingerprint
	s.options.keywordProfile = string(fingerprint.Profile)
	if s.state != nil {
		s.state.setMatchFingerprint(fingerprint)
	}
}

func (s *conversionSession) ensureMatchFingerprint() error {
	s.profileMu.Lock()
	if s.fingerprint.SHA256 != "" {
		s.profileMu.Unlock()
		return nil
	}
	s.profileMu.Unlock()
	name, digest, err := s.backend.ResolveKeywordProfile(music2bb.KeywordProfile(s.options.keywordProfile))
	if err != nil {
		return err
	}
	s.setMatchFingerprint(matchFingerprint{Mode: s.options.matchMode(), Profile: name, SHA256: digest})
	return nil
}

func shouldUseTUI(io IO, disabled bool) bool {
	return io.Interactive && !disabled && !strings.EqualFold(os.Getenv("TERM"), "dumb")
}

func (s *conversionSession) login(ctx context.Context, observer music2bb.Observer) (music2bb.Account, error) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loggedIn {
		return s.account, nil
	}
	var account music2bb.Account
	var err error
	if target := s.targetHandle(); target != nil {
		generic, loginErr := target.LoginWithTargetOptions(ctx, music2bb.TargetLoginOptions{UseStoredCredentials: true, Interactive: s.options.qrLogin}, legacyTargetObserver(observer))
		account, err = music2bb.Account{Name: generic.Name}, loginErr
		account.ID, _ = strconv.ParseInt(generic.ID, 10, 64)
	} else {
		account, err = s.backend.LoginWithOptions(ctx, music2bb.LoginOptions{UseStoredCookies: true, AllowQR: s.options.qrLogin}, observer)
	}
	if err == nil {
		s.account, s.loggedIn = account, true
	}
	return account, err
}

func (s *conversionSession) parse(ctx context.Context, observer music2bb.Observer) ([]music2bb.Song, error) {
	incomplete := false
	tracking := music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.Kind == music2bb.EventWarning && event.Operation == "parse_playlist" && event.Total > 0 && event.Current < event.Total {
			incomplete = true
		}
		if observer != nil {
			observer.Observe(event)
		}
	})
	songs, err := s.backend.ParsePlaylistWithOptions(ctx, s.rawURL, music2bb.ParseOptions{BrowserPolicy: s.policy}, tracking)
	if (err == nil && !incomplete) || s.policy == music2bb.BrowserNever || s.browser == nil {
		return songs, err
	}
	status, statusErr := s.browser.Status(ctx)
	if statusErr != nil || status.Installed {
		return songs, err
	}
	message := fmt.Sprintf("Chromium 尚未就绪，正在自动下载并安装校验版（%s）后重试。", browserDownloadSize(status))
	emitSessionWarning(observer, "parse_playlist", message)
	if _, installErr := s.browser.Install(ctx, true); installErr != nil {
		emitSessionWarning(observer, "parse_playlist", fmt.Sprintf("浏览器安装失败: %v", installErr))
		return songs, err
	}
	retrySongs, retryErr := s.backend.ParsePlaylistWithOptions(ctx, s.rawURL, music2bb.ParseOptions{BrowserPolicy: music2bb.BrowserAlways}, observer)
	if err != nil || retryErr == nil {
		return retrySongs, retryErr
	}
	emitSessionWarning(observer, "parse_playlist", fmt.Sprintf("Chromium 回退失败，将继续使用 HTTP 部分结果: %v", retryErr))
	return songs, err
}

func (s *conversionSession) match(ctx context.Context, songs []music2bb.Song, observer music2bb.Observer) ([]music2bb.MatchResult, error) {
	if err := s.ensureMatchFingerprint(); err != nil {
		return nil, err
	}
	s.telemetryMu.Lock()
	s.telemetry = conversionTelemetry{}
	s.telemetryMu.Unlock()
	if err := s.prepareSearchState(ctx); err != nil {
		return nil, err
	}
	restored, err := s.state.restore(songs, s.options.fresh)
	if err != nil {
		return nil, persistentStateError("restore conversion", err)
	}
	outcomes := make([]music2bb.MatchResult, len(songs))
	pendingSongs := make([]music2bb.Song, 0, len(songs))
	pendingIndexes := make([]int, 0, len(songs))
	restoredCount := 0
	for index, song := range songs {
		song = songWithStableID(song)
		if outcome, ok := restored[stableSongID(song)]; ok {
			outcomes[index] = outcome
			restoredCount++
			if observer != nil {
				copy := outcome
				event := music2bb.ProgressEvent{Kind: music2bb.EventSong, Operation: "match", Current: restoredCount, Total: len(songs), Song: &copy.Song, Outcome: &copy}
				if copy.HasSelection {
					event.Match = &copy
				}
				observer.Observe(event)
			}
			continue
		}
		outcomes[index] = music2bb.MatchResult{
			Song: song, NeedsReview: true, ReviewReason: music2bb.ReviewNotSearched,
			SearchStatus: music2bb.SearchStatusNotSearched,
		}
		pendingSongs = append(pendingSongs, song)
		pendingIndexes = append(pendingIndexes, index)
	}
	s.telemetryMu.Lock()
	s.telemetry.budgetCapacity = len(pendingSongs) * normalizedSearchBudget(s.options.searchBudget)
	s.telemetryMu.Unlock()
	if len(pendingSongs) == 0 {
		changed := alignClassicalWorkSelections(outcomes, s.options.matchMode(), music2bb.KeywordProfile(s.options.keywordProfile))
		for _, index := range changed {
			if saveErr := s.state.saveOutcome(outcomes[index]); saveErr != nil {
				return outcomes, persistentStateError("save aligned conversion checkpoint", saveErr)
			}
		}
		s.emitVerboseSearchSummary(observer, outcomes)
		return outcomes, nil
	}
	var persistenceMu sync.Mutex
	var persistenceErr error
	trackingObserver := music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.Kind == music2bb.EventSong && event.Operation == "match" {
			event.Current += restoredCount
			event.Total = len(songs)
			if event.Outcome != nil {
				if saveErr := s.state.saveOutcome(*event.Outcome); saveErr != nil {
					persistenceMu.Lock()
					if persistenceErr == nil {
						persistenceErr = persistentStateError("save conversion checkpoint", saveErr)
					}
					persistenceMu.Unlock()
				}
			}
		}
		if observer != nil {
			observer.Observe(event)
		}
	})
	pendingOutcomes, matchErr := s.matchUnrestored(ctx, pendingSongs, trackingObserver)
	for position, index := range pendingIndexes {
		if position < len(pendingOutcomes) {
			outcomes[index] = pendingOutcomes[position]
		}
	}
	changed := alignClassicalWorkSelections(outcomes, s.options.matchMode(), music2bb.KeywordProfile(s.options.keywordProfile))
	toSave := make(map[int]struct{}, len(pendingIndexes)+len(changed))
	for _, index := range pendingIndexes {
		toSave[index] = struct{}{}
	}
	for _, index := range changed {
		toSave[index] = struct{}{}
	}
	for index := range outcomes {
		if _, ok := toSave[index]; !ok {
			continue
		}
		if saveErr := s.state.saveOutcome(outcomes[index]); saveErr != nil && persistenceErr == nil {
			persistenceErr = persistentStateError("save conversion checkpoint", saveErr)
		}
	}
	persistenceMu.Lock()
	defer persistenceMu.Unlock()
	s.emitVerboseSearchSummary(observer, outcomes)
	return outcomes, joinSessionErrors(matchErr, persistenceErr)
}

func (s *conversionSession) matchUnrestored(ctx context.Context, songs []music2bb.Song, observer music2bb.Observer) ([]music2bb.MatchResult, error) {
	if s.options.manual {
		outcomes := make([]music2bb.MatchResult, len(songs))
		for index, song := range songs {
			outcomes[index] = music2bb.MatchResult{Song: song, NeedsReview: true, ReviewReason: music2bb.ReviewNoCandidates}
		}
		return outcomes, nil
	}
	if err := s.ensureSearchAllowed(); err != nil {
		return nil, err
	}
	identity := music2bb.SearchIdentityAnonymous
	if s.options.target == music2bb.TargetYouTube {
		identity = music2bb.SearchIdentityPublic
	}
	if s.options.searchIdentity == string(music2bb.SearchIdentitySession) {
		if _, err := s.login(ctx, observer); err != nil {
			return nil, err
		}
		identity = music2bb.SearchIdentitySession
	}
	baseOptions := music2bb.MatchOptions{
		SearchPages:       s.options.searchPages,
		TopK:              s.options.topK,
		Workers:           s.options.workers,
		Mode:              s.options.matchMode(),
		Profile:           music2bb.KeywordProfile(s.options.keywordProfile),
		SearchIdentity:    identity,
		SearchBudget:      s.options.searchBudget,
		SearchCachePolicy: s.searchCachePolicy(),
	}
	outcomes, err := s.matchBackend(ctx, songs, baseOptions, observer)
	s.addRemoteRequests(identity, outcomes)
	if s.options.target != music2bb.TargetBilibili || riskReasonOf(err) == "" || identity == music2bb.SearchIdentitySession || s.options.searchIdentity != "auto" {
		if riskReasonOf(err) != "" {
			s.blockWrites(riskReasonOf(err))
		}
		return outcomes, err
	}
	if _, loginErr := s.login(ctx, observer); loginErr != nil {
		s.blockWrites(riskReasonOf(err))
		return outcomes, loginErr
	}
	pending := 0
	for _, outcome := range outcomes {
		if outcome.SearchStatus == music2bb.SearchStatusNotSearched || outcome.SearchStatus == music2bb.SearchStatusRiskControl {
			pending++
		}
	}
	emitSessionWarning(observer, "search_identity", fmt.Sprintf("匿名搜索触发风控；已切换登录态继续 %d 首未完成歌曲。", pending))
	var firstErr error
	for index := range outcomes {
		if outcomes[index].SearchStatus != music2bb.SearchStatusNotSearched && outcomes[index].SearchStatus != music2bb.SearchStatusRiskControl {
			continue
		}
		remaining := s.options.searchBudget - outcomes[index].RemoteRequests
		if remaining <= 0 {
			outcomes[index].SearchStatus = music2bb.SearchStatusBudgetExhausted
			if outcomes[index].ReviewReason == music2bb.ReviewNone || outcomes[index].ReviewReason == music2bb.ReviewNotSearched {
				outcomes[index].ReviewReason = music2bb.ReviewBudgetExhausted
			}
			outcomes[index].RiskReason = ""
			continue
		}
		fallbackOptions := baseOptions
		fallbackOptions.Workers = 1
		fallbackOptions.SearchIdentity = music2bb.SearchIdentitySession
		fallbackOptions.SearchBudget = remaining
		fallback, fallbackErr := s.matchBackend(ctx, []music2bb.Song{songs[index]}, fallbackOptions, observer)
		s.addRemoteRequests(music2bb.SearchIdentitySession, fallback)
		if len(fallback) == 1 {
			fallback[0].RemoteRequests += outcomes[index].RemoteRequests
			fallback[0].CacheHits += outcomes[index].CacheHits
			outcomes[index] = fallback[0]
		}
		if reason := riskReasonOf(fallbackErr); reason != "" {
			s.blockWrites(reason)
			for pending := index + 1; pending < len(outcomes); pending++ {
				if outcomes[pending].SearchStatus == music2bb.SearchStatusNotSearched || outcomes[pending].SearchStatus == music2bb.SearchStatusRiskControl {
					outcomes[pending].SearchStatus = music2bb.SearchStatusNotSearched
					outcomes[pending].ReviewReason = music2bb.ReviewNotSearched
					outcomes[pending].RiskReason = ""
				}
			}
			return outcomes, fallbackErr
		}
		if fallbackErr != nil && firstErr == nil {
			firstErr = fallbackErr
		}
	}
	return outcomes, firstErr
}

func (s *conversionSession) search(ctx context.Context, song music2bb.Song, query string, observer music2bb.Observer) ([]music2bb.MatchResult, error) {
	if err := s.ensureMatchFingerprint(); err != nil {
		return nil, err
	}
	if err := s.ensureSearchAllowed(); err != nil {
		return nil, err
	}
	if err := s.prepareSearchState(ctx); err != nil {
		return nil, err
	}
	identity := music2bb.SearchIdentityAnonymous
	if s.options.target == music2bb.TargetYouTube {
		identity = music2bb.SearchIdentityPublic
	}
	if s.options.searchIdentity == string(music2bb.SearchIdentitySession) {
		if _, err := s.login(ctx, observer); err != nil {
			return nil, err
		}
		identity = music2bb.SearchIdentitySession
	}
	options := music2bb.CandidateSearchOptions{
		Limit: 10, Mode: s.options.matchMode(), Profile: music2bb.KeywordProfile(s.options.keywordProfile), SearchIdentity: identity,
		SearchCachePolicy: s.searchCachePolicy(),
	}
	candidates, err := s.searchBackend(ctx, song, query, options)
	if s.options.target != music2bb.TargetBilibili || riskReasonOf(err) == "" || s.options.searchIdentity != "auto" {
		if reason := riskReasonOf(err); reason != "" {
			s.blockWrites(reason)
		}
		return candidates, err
	}
	if _, loginErr := s.login(ctx, observer); loginErr != nil {
		s.blockWrites(riskReasonOf(err))
		return nil, loginErr
	}
	options.SearchIdentity = music2bb.SearchIdentitySession
	candidates, err = s.searchBackend(ctx, song, query, options)
	if reason := riskReasonOf(err); reason != "" {
		s.blockWrites(reason)
	}
	return candidates, err
}

func (s *conversionSession) prepareSearchState(ctx context.Context) error {
	if !s.options.refreshSearch || s.options.target != music2bb.TargetBilibili {
		return nil
	}
	s.refreshOnce.Do(func() {
		resetter, ok := s.backend.(interface{ ResetAnonymousIdentity(context.Context) error })
		if !ok {
			s.refreshErr = &music2bb.Error{Category: music2bb.ErrorInternal, Operation: "refresh search", Message: "backend does not support anonymous identity reset"}
			return
		}
		s.refreshErr = resetter.ResetAnonymousIdentity(ctx)
	})
	return s.refreshErr
}

func (s *conversionSession) searchCachePolicy() music2bb.SearchCachePolicy {
	if s.options.refreshSearch {
		return music2bb.SearchCacheRefresh
	}
	return music2bb.SearchCacheDefault
}

func (s *conversionSession) recordDecision(outcome music2bb.MatchResult, skipped bool) error {
	if err := s.state.saveDecision(outcome, skipped); err != nil {
		return persistentStateError("save manual decision", err)
	}
	return nil
}

func (s *conversionSession) clearDecision(song music2bb.Song) error {
	if err := s.state.removeDecision(song); err != nil {
		return persistentStateError("clear manual decision", err)
	}
	return nil
}

func persistentStateError(operation string, err error) error {
	if err == nil {
		return nil
	}
	return &music2bb.Error{Category: music2bb.ErrorInternal, Operation: operation, Err: err}
}

func joinSessionErrors(primary, persistence error) error {
	if primary == nil {
		return persistence
	}
	if persistence == nil {
		return primary
	}
	return errors.Join(primary, persistence)
}

func (s *conversionSession) videoDetail(ctx context.Context, bvid string) (music2bb.Video, error) {
	if target := s.targetHandle(); target != nil {
		item, err := target.ItemDetail(ctx, bvid)
		return videoFromTargetItem(item), err
	}
	return s.backend.VideoDetail(ctx, bvid)
}

func (s *conversionSession) favorites(ctx context.Context) ([]music2bb.Favorite, error) {
	if target := s.targetHandle(); target != nil {
		collections, err := target.ListCollections(ctx)
		result := make([]music2bb.Favorite, len(collections))
		for index, collection := range collections {
			result[index] = favoriteFromTargetCollection(collection)
		}
		return result, err
	}
	return s.backend.ListFavorites(ctx)
}

func (s *conversionSession) collections(ctx context.Context) ([]music2bb.TargetCollection, error) {
	if target := s.targetHandle(); target != nil {
		return target.ListCollections(ctx)
	}
	favorites, err := s.backend.ListFavorites(ctx)
	result := make([]music2bb.TargetCollection, len(favorites))
	for index, favorite := range favorites {
		result[index] = music2bb.TargetCollection{Platform: music2bb.TargetBilibili, ID: strconv.FormatInt(favorite.ID, 10), Title: favorite.Title, Count: favorite.Count, ItemCount: favorite.MediaCount}
	}
	return result, err
}

func (s *conversionSession) prepareWrite(ctx context.Context, observer music2bb.Observer, outcomes []music2bb.MatchResult) (music2bb.Account, error) {
	if err := s.ensureWritesAllowed(); err != nil {
		return music2bb.Account{}, err
	}
	if err := ensureOutcomesResolved(outcomes); err != nil {
		return music2bb.Account{}, err
	}
	return s.login(ctx, observer)
}

func (s *conversionSession) createFavorite(ctx context.Context, request music2bb.CreateFavoriteRequest) (music2bb.Favorite, error) {
	if err := s.ensureWritesAllowed(); err != nil {
		return music2bb.Favorite{}, err
	}
	if target := s.targetHandle(); target != nil {
		collection, err := target.CreateCollection(ctx, music2bb.CreateCollectionRequest{Title: request.Title, Intro: request.Intro, Private: request.Private})
		return favoriteFromTargetCollection(collection), err
	}
	return s.backend.CreateFavorite(ctx, request)
}

func (s *conversionSession) createCollection(ctx context.Context, request music2bb.CreateCollectionRequest) (music2bb.TargetCollection, error) {
	if err := s.ensureWritesAllowed(); err != nil {
		return music2bb.TargetCollection{}, err
	}
	if target := s.targetHandle(); target != nil {
		return target.CreateCollection(ctx, request)
	}
	favorite, err := s.backend.CreateFavorite(ctx, music2bb.CreateFavoriteRequest{Title: request.Title, Intro: request.Intro, Private: request.Private})
	return music2bb.TargetCollection{Platform: music2bb.TargetBilibili, ID: strconv.FormatInt(favorite.ID, 10), Title: favorite.Title, Count: favorite.Count, ItemCount: favorite.MediaCount}, err
}

func (s *conversionSession) writeCollection(ctx context.Context, collectionID string, outcomes []music2bb.MatchResult, observer music2bb.Observer) (music2bb.TargetWriteResult, error) {
	result := music2bb.TargetWriteResult{Platform: s.options.target, CollectionID: collectionID}
	if err := s.ensureWritesAllowed(); err != nil {
		return result, err
	}
	if err := ensureOutcomesResolved(outcomes); err != nil {
		return result, err
	}
	already, err := s.state.successfulTargetWrites(collectionID)
	if err != nil {
		return result, persistentStateError("load write receipts", err)
	}
	pending := make([]music2bb.MatchResult, 0, len(outcomes))
	seen := make(map[string]struct{}, len(outcomes))
	for _, outcome := range outcomes {
		if !outcome.HasSelection || outcome.Video == nil || strings.TrimSpace(outcome.Video.BVID) == "" {
			continue
		}
		itemID := outcome.Video.BVID
		if _, duplicate := seen[itemID]; duplicate {
			continue
		}
		seen[itemID] = struct{}{}
		if _, done := already[itemID]; done {
			result.Skipped = append(result.Skipped, itemID)
			continue
		}
		pending = append(pending, outcome)
	}
	if len(pending) == 0 {
		return result, nil
	}
	var persistenceMu sync.Mutex
	var persistenceErr error
	receiptSeen := make(map[string]struct{})
	tracking := music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.Kind == music2bb.EventTargetItem && event.Operation == "write_collection" && event.TargetWriteReceipt != nil {
			item := *event.TargetWriteReceipt
			persistenceMu.Lock()
			receiptSeen[string(item.Status)+"\x00"+item.ItemID] = struct{}{}
			persistenceMu.Unlock()
			if saveErr := s.state.saveTargetWriteReceipt(item); saveErr != nil {
				persistenceMu.Lock()
				if persistenceErr == nil {
					persistenceErr = persistentStateError("save write receipt", saveErr)
				}
				persistenceMu.Unlock()
			}
		}
		if observer != nil {
			observer.Observe(event)
		}
	})
	target := s.targetHandle()
	if target == nil {
		favoriteID, parseErr := strconv.ParseInt(collectionID, 10, 64)
		if parseErr != nil || favoriteID <= 0 {
			return result, &music2bb.Error{Category: music2bb.ErrorInvalidInput, Operation: "write", Message: "Bilibili collection ID must be a positive integer"}
		}
		legacy, writeErr := s.backend.AddToFavorite(ctx, favoriteID, pending, observer)
		result.Succeeded, result.Skipped = append(result.Succeeded, legacy.Succeeded...), append(result.Skipped, legacy.Skipped...)
		for _, failure := range legacy.Failed {
			result.Failed = append(result.Failed, music2bb.TargetWriteFailure{ItemID: failure.BVID, Reason: failure.Reason})
		}
		return result, writeErr
	}
	written, writeErr := target.AddToCollection(ctx, collectionID, targetResultsFromMatches(pending, s.options.target), tracking)
	result.Succeeded = append(result.Succeeded, written.Succeeded...)
	result.Skipped = append(result.Skipped, written.Skipped...)
	result.Failed = append(result.Failed, written.Failed...)
	for _, itemID := range written.Succeeded {
		key := string(music2bb.TargetWriteWritten) + "\x00" + itemID
		if _, ok := receiptSeen[key]; ok {
			continue
		}
		if saveErr := s.state.saveTargetWriteReceipt(music2bb.TargetWriteReceipt{Platform: s.options.target, CollectionID: collectionID, ItemID: itemID, Succeeded: true, Status: music2bb.TargetWriteWritten}); saveErr != nil && persistenceErr == nil {
			persistenceErr = persistentStateError("save write receipt", saveErr)
		}
	}
	for _, itemID := range written.Skipped {
		key := string(music2bb.TargetWriteSkipped) + "\x00" + itemID
		if _, ok := receiptSeen[key]; ok {
			continue
		}
		if saveErr := s.state.saveTargetWriteReceipt(music2bb.TargetWriteReceipt{Platform: s.options.target, CollectionID: collectionID, ItemID: itemID, Succeeded: true, Status: music2bb.TargetWriteSkipped}); saveErr != nil && persistenceErr == nil {
			persistenceErr = persistentStateError("save write receipt", saveErr)
		}
	}
	for _, failure := range written.Failed {
		key := string(music2bb.TargetWriteFailed) + "\x00" + failure.ItemID
		if _, ok := receiptSeen[key]; ok {
			continue
		}
		if saveErr := s.state.saveTargetWriteReceipt(music2bb.TargetWriteReceipt{Platform: s.options.target, CollectionID: collectionID, ItemID: failure.ItemID, Status: music2bb.TargetWriteFailed, Reason: failure.Reason}); saveErr != nil && persistenceErr == nil {
			persistenceErr = persistentStateError("save write receipt", saveErr)
		}
	}
	return result, joinSessionErrors(writeErr, persistenceErr)
}

func (s *conversionSession) write(ctx context.Context, favoriteID int64, outcomes []music2bb.MatchResult, observer music2bb.Observer) (music2bb.AddResult, error) {
	if err := s.ensureWritesAllowed(); err != nil {
		return music2bb.AddResult{}, err
	}
	if err := ensureOutcomesResolved(outcomes); err != nil {
		return music2bb.AddResult{}, err
	}
	already, err := s.state.successfulWrites(favoriteID)
	if err != nil {
		return music2bb.AddResult{}, persistentStateError("load write receipts", err)
	}
	result := music2bb.AddResult{FavoriteID: favoriteID}
	pending := make([]music2bb.MatchResult, 0, len(outcomes))
	seen := make(map[string]struct{}, len(outcomes))
	for _, outcome := range outcomes {
		if !outcome.HasSelection || outcome.Video == nil || strings.TrimSpace(outcome.Video.BVID) == "" {
			continue
		}
		bvid := outcome.Video.BVID
		if _, duplicate := seen[bvid]; duplicate {
			continue
		}
		seen[bvid] = struct{}{}
		if _, done := already[bvid]; done {
			result.Skipped = append(result.Skipped, bvid)
			continue
		}
		pending = append(pending, outcome)
	}
	if len(pending) == 0 {
		return result, nil
	}
	var persistenceMu sync.Mutex
	var persistenceErr error
	receiptSeen := make(map[string]struct{})
	tracking := music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.Kind == music2bb.EventVideo && event.Operation == "add_favorite" && event.Message != "" {
			item := event.WriteReceipt
			if item == nil {
				item = &music2bb.WriteReceipt{FavoriteID: favoriteID, BVID: event.Message, Succeeded: true}
			}
			persistenceMu.Lock()
			receiptSeen[writeReceiptKey(item.BVID, item.Succeeded)] = struct{}{}
			persistenceMu.Unlock()
			if saveErr := s.state.saveWriteReceipt(*item); saveErr != nil {
				persistenceMu.Lock()
				if persistenceErr == nil {
					persistenceErr = persistentStateError("save write receipt", saveErr)
				}
				persistenceMu.Unlock()
			}
		}
		if observer != nil {
			observer.Observe(event)
		}
	})
	written, writeErr := s.writeBackend(ctx, favoriteID, pending, tracking)
	result.Succeeded = append(result.Succeeded, written.Succeeded...)
	result.Failed = append(result.Failed, written.Failed...)
	for _, bvid := range written.Succeeded {
		if _, ok := receiptSeen[writeReceiptKey(bvid, true)]; ok {
			continue
		}
		if saveErr := s.state.saveWriteReceipt(music2bb.WriteReceipt{FavoriteID: favoriteID, BVID: bvid, Succeeded: true}); saveErr != nil {
			persistenceMu.Lock()
			if persistenceErr == nil {
				persistenceErr = persistentStateError("save write receipt", saveErr)
			}
			persistenceMu.Unlock()
		}
	}
	for _, failure := range written.Failed {
		if _, ok := receiptSeen[writeReceiptKey(failure.BVID, false)]; ok {
			continue
		}
		if saveErr := s.state.saveWriteReceipt(music2bb.WriteReceipt{FavoriteID: favoriteID, BVID: failure.BVID, Reason: failure.Reason}); saveErr != nil {
			persistenceMu.Lock()
			if persistenceErr == nil {
				persistenceErr = persistentStateError("save write receipt", saveErr)
			}
			persistenceMu.Unlock()
		}
	}
	persistenceMu.Lock()
	defer persistenceMu.Unlock()
	return result, joinSessionErrors(writeErr, persistenceErr)
}

func (s *conversionSession) targetHandle() *music2bb.Target {
	provider, ok := s.backend.(interface {
		Target(music2bb.TargetPlatform) (*music2bb.Target, error)
	})
	if !ok {
		return nil
	}
	target, err := provider.Target(s.options.target)
	if err != nil {
		return nil
	}
	return target
}

func (s *conversionSession) matchBackend(ctx context.Context, songs []music2bb.Song, options music2bb.MatchOptions, observer music2bb.Observer) ([]music2bb.MatchResult, error) {
	if target := s.targetHandle(); target != nil {
		values, err := target.Match(ctx, songs, options, legacyTargetObserver(observer))
		return matchResultsFromTarget(values), err
	}
	return s.backend.Match(ctx, songs, options, observer)
}

func (s *conversionSession) searchBackend(ctx context.Context, song music2bb.Song, query string, options music2bb.CandidateSearchOptions) ([]music2bb.MatchResult, error) {
	if target := s.targetHandle(); target != nil {
		values, err := target.SearchCandidatesWithOptions(ctx, song, query, options)
		return matchResultsFromTarget(values), err
	}
	return s.backend.SearchCandidatesWithOptions(ctx, song, query, options)
}

func (s *conversionSession) writeBackend(ctx context.Context, favoriteID int64, outcomes []music2bb.MatchResult, observer music2bb.Observer) (music2bb.AddResult, error) {
	if target := s.targetHandle(); target != nil {
		values := targetResultsFromMatches(outcomes, s.options.target)
		written, err := target.AddToCollection(ctx, strconv.FormatInt(favoriteID, 10), values, legacyTargetObserver(observer))
		result := music2bb.AddResult{FavoriteID: favoriteID, Succeeded: append([]string(nil), written.Succeeded...), Skipped: append([]string(nil), written.Skipped...)}
		for _, failure := range written.Failed {
			result.Failed = append(result.Failed, music2bb.AddFailure{BVID: failure.ItemID, Reason: failure.Reason})
		}
		return result, err
	}
	return s.backend.AddToFavorite(ctx, favoriteID, outcomes, observer)
}

func matchResultsFromTarget(values []music2bb.TargetMatchResult) []music2bb.MatchResult {
	result := make([]music2bb.MatchResult, len(values))
	for index, value := range values {
		result[index] = matchResultFromTarget(value)
	}
	return result
}

func matchResultFromTarget(value music2bb.TargetMatchResult) music2bb.MatchResult {
	result := music2bb.MatchResult{Song: value.Song, Score: value.Score, TitleScore: value.TitleScore, ArtistScore: value.ArtistScore, PreferenceScore: value.PreferenceScore, PopularityScore: value.PopularityScore, UploaderScore: value.CreatorScore, Matched: value.Matched, HasSelection: value.HasSelection, ManualOverride: value.ManualOverride, NeedsReview: value.NeedsReview, ReviewReason: value.ReviewReason, SearchIdentity: value.SearchIdentity, SearchStatus: value.SearchStatus, RemoteRequests: value.RemoteRequests, CacheHits: value.CacheHits, RiskReason: value.RiskReason}
	if value.Item != nil {
		video := videoFromTargetItem(*value.Item)
		result.Video = &video
	}
	if value.Failure != nil {
		failure := *value.Failure
		result.Failure = &failure
	}
	result.Candidates = matchResultsFromTarget(value.Candidates)
	return result
}

func targetResultsFromMatches(values []music2bb.MatchResult, platform music2bb.TargetPlatform) []music2bb.TargetMatchResult {
	result := make([]music2bb.TargetMatchResult, len(values))
	for index, value := range values {
		converted := music2bb.TargetMatchResult{Song: value.Song, Score: value.Score, TitleScore: value.TitleScore, ArtistScore: value.ArtistScore, PreferenceScore: value.PreferenceScore, PopularityScore: value.PopularityScore, CreatorScore: value.UploaderScore, Matched: value.Matched, HasSelection: value.HasSelection, ManualOverride: value.ManualOverride, NeedsReview: value.NeedsReview, ReviewReason: value.ReviewReason, SearchIdentity: value.SearchIdentity, SearchStatus: value.SearchStatus, RemoteRequests: value.RemoteRequests, CacheHits: value.CacheHits, RiskReason: value.RiskReason}
		if value.Video != nil {
			item := targetItemFromVideo(*value.Video, platform)
			converted.Item = &item
		}
		if value.Failure != nil {
			failure := *value.Failure
			converted.Failure = &failure
		}
		converted.Candidates = targetResultsFromMatches(value.Candidates, platform)
		result[index] = converted
	}
	return result
}

func targetItemFromVideo(video music2bb.Video, platform music2bb.TargetPlatform) music2bb.TargetItem {
	nativeID := ""
	if video.AID != 0 {
		nativeID = strconv.FormatInt(video.AID, 10)
	}
	return music2bb.TargetItem{Platform: platform, ID: video.BVID, NativeID: nativeID, Title: video.Title, Creator: video.Uploader, Duration: video.Duration, PlayCount: video.PlayCount, FavoriteCount: video.FavoriteCount, DanmakuCount: video.DanmakuCount, ChannelID: video.ChannelID, LikeCount: video.LikeCount, CommentCount: video.CommentCount, Description: video.Description, Tags: append([]string(nil), video.Tags...), IsVerified: video.IsVerified}
}

func videoFromTargetItem(item music2bb.TargetItem) music2bb.Video {
	aid, _ := strconv.ParseInt(item.NativeID, 10, 64)
	return music2bb.Video{Platform: item.Platform, BVID: item.ID, AID: aid, Title: item.Title, Uploader: item.Creator, Duration: item.Duration, PlayCount: item.PlayCount, FavoriteCount: item.FavoriteCount, DanmakuCount: item.DanmakuCount, ChannelID: item.ChannelID, LikeCount: item.LikeCount, CommentCount: item.CommentCount, Description: item.Description, Tags: append([]string(nil), item.Tags...), IsVerified: item.IsVerified}
}

func favoriteFromTargetCollection(collection music2bb.TargetCollection) music2bb.Favorite {
	id, _ := strconv.ParseInt(collection.ID, 10, 64)
	return music2bb.Favorite{ID: id, Title: collection.Title, Count: collection.Count, MediaCount: collection.ItemCount}
}

func legacyTargetObserver(observer music2bb.Observer) music2bb.Observer {
	if observer == nil {
		return nil
	}
	return music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.TargetOutcome != nil {
			outcome := matchResultFromTarget(*event.TargetOutcome)
			event.Outcome = &outcome
			if outcome.HasSelection {
				event.Match = &outcome
			}
		}
		if event.Kind == music2bb.EventTargetItem && event.Operation == "write_collection" {
			event.Kind, event.Operation = music2bb.EventVideo, "add_favorite"
			if event.TargetWriteReceipt != nil {
				favoriteID, _ := strconv.ParseInt(event.TargetWriteReceipt.CollectionID, 10, 64)
				event.WriteReceipt = &music2bb.WriteReceipt{FavoriteID: favoriteID, BVID: event.TargetWriteReceipt.ItemID, Succeeded: event.TargetWriteReceipt.Succeeded, Reason: event.TargetWriteReceipt.Reason}
			}
		}
		observer.Observe(event)
	})
}

func writeReceiptKey(bvid string, succeeded bool) string {
	return fmt.Sprintf("%t\x00%s", succeeded, bvid)
}

func ensureOutcomesResolved(outcomes []music2bb.MatchResult) error {
	for _, outcome := range outcomes {
		selected := outcome.HasSelection && outcome.Video != nil
		skipped := !outcome.HasSelection && outcome.Video == nil && !outcome.NeedsReview &&
			outcome.SearchStatus == music2bb.SearchStatusCompleted && outcome.ReviewReason == music2bb.ReviewNone
		if !selected && !skipped {
			return &music2bb.Error{Category: music2bb.ErrorInvalidInput, Operation: "write", Message: "所有歌曲必须先选择或跳过"}
		}
	}
	return nil
}

func (s *conversionSession) addRemoteRequests(identity music2bb.SearchIdentity, outcomes []music2bb.MatchResult) {
	total, cacheHits := 0, 0
	for _, outcome := range outcomes {
		total += outcome.RemoteRequests
		cacheHits += outcome.CacheHits
	}
	s.telemetryMu.Lock()
	s.telemetry.cacheHits += cacheHits
	if identity == music2bb.SearchIdentitySession {
		s.telemetry.sessionRequests += total
	} else {
		s.telemetry.anonymousRequests += total
	}
	s.telemetryMu.Unlock()
}

func (s *conversionSession) emitVerboseSearchSummary(observer music2bb.Observer, outcomes []music2bb.MatchResult) {
	if !s.options.verbose || observer == nil {
		return
	}
	completed := 0
	for _, outcome := range outcomes {
		if outcome.SearchStatus == music2bb.SearchStatusCompleted {
			completed++
		}
	}
	s.telemetryMu.Lock()
	telemetry := s.telemetry
	s.telemetryMu.Unlock()
	requests := telemetry.anonymousRequests + telemetry.sessionRequests
	message := fmt.Sprintf("搜索汇总: 缓存命中 %d，匿名远程请求 %d，登录远程请求 %d，完成歌曲 %d/%d，预算消耗 %d/%d",
		telemetry.cacheHits, telemetry.anonymousRequests, telemetry.sessionRequests, completed, len(outcomes), requests, telemetry.budgetCapacity)
	s.loginMu.Lock()
	if s.writeBlocked {
		message += fmt.Sprintf("，停止原因 %s", s.haltReason)
	}
	s.loginMu.Unlock()
	observer.Observe(music2bb.ProgressEvent{Kind: music2bb.EventProgress, Operation: "search_summary", Message: message})
}

func normalizedSearchBudget(value int) int {
	if value < 1 {
		return 4
	}
	return value
}

func riskReasonOf(err error) music2bb.RiskControlReason {
	if err == nil {
		return ""
	}
	var batch *music2bb.BatchError
	if errors.As(err, &batch) && batch.HaltReason != "" {
		return batch.HaltReason
	}
	var operation *music2bb.Error
	if errors.As(err, &operation) && operation.RiskReason != "" {
		return operation.RiskReason
	}
	type riskControlled interface{ RiskControlReason() string }
	var risk riskControlled
	if errors.As(err, &risk) {
		return music2bb.RiskControlReason(risk.RiskControlReason())
	}
	return ""
}

func (s *conversionSession) blockWrites(reason music2bb.RiskControlReason) {
	s.loginMu.Lock()
	s.writeBlocked, s.haltReason = true, reason
	s.loginMu.Unlock()
}

func (s *conversionSession) ensureWritesAllowed() error {
	s.loginMu.Lock()
	blocked, reason := s.writeBlocked, s.haltReason
	s.loginMu.Unlock()
	if blocked {
		return &music2bb.Error{Category: music2bb.ErrorNetwork, Operation: "write", Message: fmt.Sprintf("搜索因风控停止（%s）；本次运行禁止写入收藏夹", reason)}
	}
	return nil
}

func (s *conversionSession) ensureSearchAllowed() error {
	s.loginMu.Lock()
	blocked, reason := s.writeBlocked, s.haltReason
	s.loginMu.Unlock()
	if blocked {
		return &music2bb.Error{
			Category:   music2bb.ErrorNetwork,
			Operation:  "search",
			Message:    fmt.Sprintf("搜索因风控停止（%s）；只能离线审核已获取的候选", reason),
			RiskReason: reason,
		}
	}
	return nil
}

func emitSessionWarning(observer music2bb.Observer, operation, message string) {
	if observer != nil {
		observer.Observe(music2bb.ProgressEvent{Kind: music2bb.EventWarning, Operation: operation, Message: message})
	}
}
