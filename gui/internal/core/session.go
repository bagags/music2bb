package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	music2bb "github.com/bagags/music2bb-go"
	"github.com/bagags/music2bb-go/m2bb-gui/internal/state"
)

// Session owns one conversion and mirrors the CLI's identity, recovery, and
// idempotent-write policy while keeping presentation out of the backend.
type Session struct {
	backend Backend
	rawURL  string
	options Options
	store   *state.Store

	loginMu      sync.Mutex
	account      music2bb.Account
	loggedIn     bool
	refreshOnce  sync.Once
	refreshErr   error
	writeBlocked bool
	haltReason   music2bb.RiskControlReason
}

func NewSession(backend Backend, rawURL string, options Options) (*Session, error) {
	if backend == nil {
		return nil, errors.New("backend is nil")
	}
	if err := options.Validate(); err != nil {
		return nil, err
	}
	if options.Target == "" {
		options.Target = music2bb.TargetBilibili
	}
	configDir, _ := backend.PersistentStatePaths()
	store := state.NewForTarget(configDir, options.Target, rawURL)
	if resolver, ok := backend.(interface {
		ResolveKeywordProfile(music2bb.KeywordProfile) (music2bb.KeywordProfile, string, error)
	}); ok {
		name, digest, err := resolver.ResolveKeywordProfile(options.KeywordProfile)
		if err != nil {
			return nil, err
		}
		options.KeywordProfile = name
		store.SetMatchFingerprint(options.Target, options.Mode, name, digest)
	}
	return &Session{backend: backend, rawURL: strings.TrimSpace(rawURL), options: options, store: store}, nil
}

func (s *Session) Login(ctx context.Context, observer music2bb.Observer) (music2bb.Account, error) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loggedIn {
		return s.account, nil
	}
	var account music2bb.Account
	var err error
	if target := s.targetHandle(); target != nil {
		generic, loginErr := target.LoginWithOptions(ctx, LoginOptions(s.options.AllowQR), legacyTargetObserver(observer))
		account, err = music2bb.Account{Name: generic.Name}, loginErr
		account.ID, _ = strconv.ParseInt(generic.ID, 10, 64)
	} else {
		account, err = s.backend.LoginWithOptions(ctx, LoginOptions(s.options.AllowQR), observer)
	}
	if err == nil {
		s.account, s.loggedIn = account, true
	}
	return account, err
}

func (s *Session) Parse(ctx context.Context, observer music2bb.Observer) ([]music2bb.Song, error) {
	if s.rawURL == "" {
		return nil, &music2bb.Error{Category: music2bb.ErrorInvalidInput, Operation: "parse playlist", Message: "请输入歌单链接"}
	}
	incomplete := false
	tracking := music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.Kind == music2bb.EventWarning && event.Operation == "parse_playlist" && event.Total > 0 && event.Current < event.Total {
			incomplete = true
		}
		if observer != nil {
			observer.Observe(event)
		}
	})
	songs, err := s.backend.ParsePlaylistWithOptions(ctx, s.rawURL, music2bb.ParseOptions{BrowserPolicy: s.options.BrowserPolicy}, tracking)
	if (err == nil && !incomplete) || s.options.BrowserPolicy == music2bb.BrowserNever || s.backend.Browser() == nil {
		return withStableIDs(songs), err
	}
	status, statusErr := s.backend.Browser().Status(ctx)
	if statusErr != nil || status.Installed {
		return withStableIDs(songs), err
	}
	emit(observer, music2bb.ProgressEvent{Kind: music2bb.EventWarning, Operation: "parse_playlist", Message: "Chromium 尚未就绪，正在安装校验版后重试。"})
	if _, installErr := s.backend.Browser().Install(ctx, true); installErr != nil {
		emit(observer, music2bb.ProgressEvent{Kind: music2bb.EventWarning, Operation: "parse_playlist", Message: fmt.Sprintf("Chromium 安装失败：%v", installErr)})
		return withStableIDs(songs), err
	}
	retrySongs, retryErr := s.backend.ParsePlaylistWithOptions(ctx, s.rawURL, music2bb.ParseOptions{BrowserPolicy: music2bb.BrowserAlways}, observer)
	if err != nil || retryErr == nil {
		return withStableIDs(retrySongs), retryErr
	}
	return withStableIDs(songs), err
}

func (s *Session) Match(ctx context.Context, songs []music2bb.Song, observer music2bb.Observer) ([]music2bb.MatchResult, error) {
	if err := s.prepareSearch(ctx); err != nil {
		return nil, err
	}
	songs = withStableIDs(songs)
	restored, err := s.store.Restore(songs, s.options.Fresh)
	if err != nil {
		return nil, fmt.Errorf("restore conversion state: %w", err)
	}
	outcomes := make([]music2bb.MatchResult, len(songs))
	var pending []music2bb.Song
	var indexes []int
	completed := 0
	for i, song := range songs {
		if out, ok := restored[song.SourceID]; ok {
			outcomes[i] = out
			completed++
			emitOutcome(observer, out, completed, len(songs))
			continue
		}
		outcomes[i] = music2bb.MatchResult{Song: song, NeedsReview: true, ReviewReason: music2bb.ReviewNotSearched, SearchStatus: music2bb.SearchStatusNotSearched}
		pending, indexes = append(pending, song), append(indexes, i)
	}
	if len(pending) == 0 {
		return outcomes, nil
	}
	if s.options.Manual {
		for position, index := range indexes {
			outcomes[index].ReviewReason = music2bb.ReviewNotSearched
			emitOutcome(observer, outcomes[index], completed+position+1, len(songs))
		}
		return outcomes, nil
	}

	var persistenceMu sync.Mutex
	var persistenceErr error
	persisted := make(map[string]struct{}, len(pending))
	recordPersistenceError := func(operation string, err error) {
		if err == nil {
			return
		}
		persistenceMu.Lock()
		if persistenceErr == nil {
			persistenceErr = fmt.Errorf("%s: %w", operation, err)
		}
		persistenceMu.Unlock()
	}
	tracking := music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.Kind == music2bb.EventSong && event.Operation == "match" {
			event.Current += completed
			event.Total = len(songs)
			if event.Outcome != nil {
				if saveErr := s.store.SaveOutcome(*event.Outcome); saveErr != nil {
					recordPersistenceError("save conversion checkpoint", saveErr)
				} else {
					persistenceMu.Lock()
					persisted[event.Outcome.Song.StableSourceID()] = struct{}{}
					persistenceMu.Unlock()
				}
			}
		}
		if observer != nil {
			observer.Observe(event)
		}
	})
	matched, matchErr := s.matchPending(ctx, pending, tracking)
	for position, index := range indexes {
		if position < len(matched) {
			outcomes[index] = matched[position]
		}
		sourceID := outcomes[index].Song.StableSourceID()
		persistenceMu.Lock()
		_, alreadyPersisted := persisted[sourceID]
		persistenceMu.Unlock()
		if !alreadyPersisted {
			recordPersistenceError("save conversion checkpoint", s.store.SaveOutcome(outcomes[index]))
		}
	}
	recordPersistenceError("compact conversion checkpoint", s.store.Compact())
	persistenceMu.Lock()
	defer persistenceMu.Unlock()
	return outcomes, errors.Join(matchErr, persistenceErr)
}

func (s *Session) matchPending(ctx context.Context, songs []music2bb.Song, observer music2bb.Observer) ([]music2bb.MatchResult, error) {
	identity := music2bb.SearchIdentityAnonymous
	if s.options.Identity == string(music2bb.SearchIdentitySession) {
		if _, err := s.Login(ctx, observer); err != nil {
			return nil, err
		}
		identity = music2bb.SearchIdentitySession
	}
	base := music2bb.MatchOptions{
		SearchPages: s.options.SearchPages, TopK: s.options.TopK, Workers: s.options.Workers,
		Mode: s.options.Mode, Profile: s.options.KeywordProfile, Weights: s.options.CustomWeights, SearchIdentity: identity,
		SearchBudget: s.options.SearchBudget, SearchCachePolicy: s.cachePolicy(),
	}
	outcomes, err := s.matchBackend(ctx, songs, base, observer)
	reason := riskReason(err)
	if reason == "" || identity == music2bb.SearchIdentitySession || s.options.Identity != "auto" {
		if reason != "" {
			s.blockWrites(reason)
		}
		return outcomes, err
	}
	if _, loginErr := s.Login(ctx, observer); loginErr != nil {
		s.blockWrites(reason)
		return outcomes, loginErr
	}
	emit(observer, music2bb.ProgressEvent{Kind: music2bb.EventWarning, Operation: "search_identity", Message: "匿名搜索触发风控，已切换登录态继续未完成歌曲。"})
	var fallbackErr error
	for i := range outcomes {
		if outcomes[i].SearchStatus != music2bb.SearchStatusRiskControl && outcomes[i].SearchStatus != music2bb.SearchStatusNotSearched {
			continue
		}
		remaining := s.options.SearchBudget - outcomes[i].RemoteRequests
		if remaining <= 0 {
			outcomes[i].SearchStatus, outcomes[i].ReviewReason, outcomes[i].RiskReason = music2bb.SearchStatusBudgetExhausted, music2bb.ReviewBudgetExhausted, ""
			continue
		}
		one := base
		one.Workers, one.SearchBudget, one.SearchIdentity = 1, remaining, music2bb.SearchIdentitySession
		result, oneErr := s.matchBackend(ctx, []music2bb.Song{songs[i]}, one, observer)
		if len(result) == 1 {
			result[0].RemoteRequests += outcomes[i].RemoteRequests
			result[0].CacheHits += outcomes[i].CacheHits
			outcomes[i] = result[0]
		}
		if risk := riskReason(oneErr); risk != "" {
			s.blockWrites(risk)
			return outcomes, oneErr
		}
		if oneErr != nil && fallbackErr == nil {
			fallbackErr = oneErr
		}
	}
	return outcomes, fallbackErr
}

func (s *Session) Search(ctx context.Context, song music2bb.Song, query string) ([]music2bb.MatchResult, error) {
	identity := music2bb.SearchIdentityAnonymous
	if s.options.Identity == string(music2bb.SearchIdentitySession) {
		if _, err := s.Login(ctx, nil); err != nil {
			return nil, err
		}
		identity = music2bb.SearchIdentitySession
	}
	options := music2bb.CandidateSearchOptions{Limit: 10, Mode: s.options.Mode, Profile: s.options.KeywordProfile, Weights: s.options.CustomWeights, SearchIdentity: identity, SearchCachePolicy: s.cachePolicy()}
	results, err := s.searchBackend(ctx, song, strings.TrimSpace(query), options)
	reason := riskReason(err)
	if reason == "" || s.options.Identity != "auto" || identity == music2bb.SearchIdentitySession {
		if reason != "" {
			s.blockWrites(reason)
		}
		return results, err
	}
	if _, loginErr := s.Login(ctx, nil); loginErr != nil {
		s.blockWrites(reason)
		return results, loginErr
	}
	options.SearchIdentity = music2bb.SearchIdentitySession
	results, err = s.searchBackend(ctx, song, strings.TrimSpace(query), options)
	if reason = riskReason(err); reason != "" {
		s.blockWrites(reason)
	}
	return results, err
}

func (s *Session) VideoDetail(ctx context.Context, bvid string) (music2bb.Video, error) {
	if target := s.targetHandle(); target != nil {
		item, err := target.ItemDetail(ctx, strings.TrimSpace(bvid))
		return videoFromTargetItem(item), err
	}
	return s.backend.VideoDetail(ctx, strings.TrimSpace(bvid))
}

func (s *Session) RecordDecision(outcome music2bb.MatchResult, skipped bool) error {
	return s.store.SaveDecision(outcome, skipped)
}
func (s *Session) ClearDecision(song music2bb.Song) error { return s.store.RemoveDecision(song) }

func (s *Session) ListFavorites(ctx context.Context, observer music2bb.Observer) ([]music2bb.Favorite, error) {
	if _, err := s.Login(ctx, observer); err != nil {
		return nil, err
	}
	if target := s.targetHandle(); target != nil {
		collections, err := target.ListCollections(ctx)
		result := make([]music2bb.Favorite, len(collections))
		for i := range collections {
			result[i] = favoriteFromCollection(collections[i])
		}
		return result, err
	}
	return s.backend.ListFavorites(ctx)
}

func (s *Session) CreateFavorite(ctx context.Context, request music2bb.CreateFavoriteRequest, observer music2bb.Observer) (music2bb.Favorite, error) {
	if _, err := s.Login(ctx, observer); err != nil {
		return music2bb.Favorite{}, err
	}
	if target := s.targetHandle(); target != nil {
		collection, err := target.CreateCollection(ctx, music2bb.CreateCollectionRequest{Title: request.Title, Intro: request.Intro, Private: request.Private})
		return favoriteFromCollection(collection), err
	}
	return s.backend.CreateFavorite(ctx, request)
}

func (s *Session) Write(ctx context.Context, favoriteID int64, outcomes []music2bb.MatchResult, observer music2bb.Observer) (music2bb.AddResult, error) {
	if s.writeBlocked {
		return music2bb.AddResult{FavoriteID: favoriteID}, &music2bb.Error{Category: music2bb.ErrorWriteFailed, Operation: "add favorite", Message: "搜索已因平台风控停止，本次转换禁止写入", RiskReason: s.haltReason}
	}
	for _, outcome := range outcomes {
		skipped := !outcome.HasSelection && outcome.Video == nil && !outcome.NeedsReview && outcome.SearchStatus == music2bb.SearchStatusCompleted
		if !outcome.HasSelection && !skipped {
			return music2bb.AddResult{FavoriteID: favoriteID}, &music2bb.Error{Category: music2bb.ErrorInvalidInput, Operation: "add favorite", Message: "仍有歌曲尚未选择或跳过"}
		}
	}
	if _, err := s.Login(ctx, observer); err != nil {
		return music2bb.AddResult{FavoriteID: favoriteID}, err
	}
	already, err := s.store.SuccessfulWrites(favoriteID)
	if err != nil {
		return music2bb.AddResult{FavoriteID: favoriteID}, err
	}
	result := music2bb.AddResult{FavoriteID: favoriteID}
	pending := make([]music2bb.MatchResult, 0, len(outcomes))
	for _, outcome := range outcomes {
		if !outcome.HasSelection || outcome.Video == nil {
			continue
		}
		if _, ok := already[outcome.Video.BVID]; ok {
			result.Skipped = append(result.Skipped, outcome.Video.BVID)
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
	saveReceipt := func(item music2bb.WriteReceipt) {
		key := fmt.Sprintf("%t\x00%s", item.Succeeded, item.BVID)
		persistenceMu.Lock()
		if _, ok := receiptSeen[key]; ok {
			persistenceMu.Unlock()
			return
		}
		receiptSeen[key] = struct{}{}
		persistenceMu.Unlock()
		if saveErr := s.store.SaveWriteReceipt(item); saveErr != nil {
			persistenceMu.Lock()
			if persistenceErr == nil {
				persistenceErr = fmt.Errorf("save write receipt: %w", saveErr)
			}
			persistenceMu.Unlock()
		}
	}
	tracking := music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.WriteReceipt != nil {
			saveReceipt(*event.WriteReceipt)
		}
		if observer != nil {
			observer.Observe(event)
		}
	})
	written, writeErr := s.writeBackend(ctx, favoriteID, pending, tracking)
	result.Succeeded = append(result.Succeeded, written.Succeeded...)
	result.Failed = append(result.Failed, written.Failed...)
	result.Skipped = append(result.Skipped, written.Skipped...)
	for _, bvid := range written.Succeeded {
		saveReceipt(music2bb.WriteReceipt{FavoriteID: favoriteID, BVID: bvid, Succeeded: true})
	}
	for _, failure := range written.Failed {
		saveReceipt(music2bb.WriteReceipt{FavoriteID: favoriteID, BVID: failure.BVID, Reason: failure.Reason})
	}
	if compactErr := s.store.Compact(); compactErr != nil {
		persistenceMu.Lock()
		if persistenceErr == nil {
			persistenceErr = fmt.Errorf("compact write receipts: %w", compactErr)
		}
		persistenceMu.Unlock()
	}
	persistenceMu.Lock()
	defer persistenceMu.Unlock()
	return result, errors.Join(writeErr, persistenceErr)
}

func (s *Session) targetHandle() *music2bb.Target {
	provider, ok := s.backend.(interface {
		Target(music2bb.TargetPlatform) (*music2bb.Target, error)
	})
	if !ok {
		return nil
	}
	target, err := provider.Target(s.options.Target)
	if err != nil {
		return nil
	}
	return target
}

func (s *Session) matchBackend(ctx context.Context, songs []music2bb.Song, options music2bb.MatchOptions, observer music2bb.Observer) ([]music2bb.MatchResult, error) {
	if target := s.targetHandle(); target != nil {
		values, err := target.Match(ctx, songs, options, legacyTargetObserver(observer))
		return matchesFromTarget(values), err
	}
	return s.backend.Match(ctx, songs, options, observer)
}

func (s *Session) searchBackend(ctx context.Context, song music2bb.Song, query string, options music2bb.CandidateSearchOptions) ([]music2bb.MatchResult, error) {
	if target := s.targetHandle(); target != nil {
		values, err := target.SearchCandidatesWithOptions(ctx, song, query, options)
		return matchesFromTarget(values), err
	}
	return s.backend.SearchCandidatesWithOptions(ctx, song, query, options)
}

func (s *Session) writeBackend(ctx context.Context, favoriteID int64, values []music2bb.MatchResult, observer music2bb.Observer) (music2bb.AddResult, error) {
	if target := s.targetHandle(); target != nil {
		written, err := target.AddToCollection(ctx, strconv.FormatInt(favoriteID, 10), targetsFromMatches(values, s.options.Target), legacyTargetObserver(observer))
		result := music2bb.AddResult{FavoriteID: favoriteID, Succeeded: append([]string(nil), written.Succeeded...), Skipped: append([]string(nil), written.Skipped...)}
		for _, failure := range written.Failed {
			result.Failed = append(result.Failed, music2bb.AddFailure{BVID: failure.ItemID, Reason: failure.Reason})
		}
		return result, err
	}
	return s.backend.AddToFavorite(ctx, favoriteID, values, observer)
}

func matchesFromTarget(values []music2bb.TargetMatchResult) []music2bb.MatchResult {
	result := make([]music2bb.MatchResult, len(values))
	for i := range values {
		result[i] = matchFromTarget(values[i])
	}
	return result
}
func matchFromTarget(value music2bb.TargetMatchResult) music2bb.MatchResult {
	result := music2bb.MatchResult{Song: value.Song, Score: value.Score, TitleScore: value.TitleScore, ArtistScore: value.ArtistScore, PreferenceScore: value.PreferenceScore, PopularityScore: value.PopularityScore, UploaderScore: value.CreatorScore, Matched: value.Matched, HasSelection: value.HasSelection, ManualOverride: value.ManualOverride, NeedsReview: value.NeedsReview, ReviewReason: value.ReviewReason, SearchIdentity: value.SearchIdentity, SearchStatus: value.SearchStatus, RemoteRequests: value.RemoteRequests, CacheHits: value.CacheHits, RiskReason: value.RiskReason}
	if value.Item != nil {
		video := videoFromTargetItem(*value.Item)
		result.Video = &video
	}
	if value.Failure != nil {
		failure := *value.Failure
		result.Failure = &failure
	}
	result.Candidates = matchesFromTarget(value.Candidates)
	return result
}
func targetsFromMatches(values []music2bb.MatchResult, platform music2bb.TargetPlatform) []music2bb.TargetMatchResult {
	result := make([]music2bb.TargetMatchResult, len(values))
	for i, value := range values {
		converted := music2bb.TargetMatchResult{Song: value.Song, Score: value.Score, TitleScore: value.TitleScore, ArtistScore: value.ArtistScore, PreferenceScore: value.PreferenceScore, PopularityScore: value.PopularityScore, CreatorScore: value.UploaderScore, Matched: value.Matched, HasSelection: value.HasSelection, ManualOverride: value.ManualOverride, NeedsReview: value.NeedsReview, ReviewReason: value.ReviewReason, SearchIdentity: value.SearchIdentity, SearchStatus: value.SearchStatus, RemoteRequests: value.RemoteRequests, CacheHits: value.CacheHits, RiskReason: value.RiskReason}
		if value.Video != nil {
			item := targetItemFromVideo(*value.Video, platform)
			converted.Item = &item
		}
		converted.Candidates = targetsFromMatches(value.Candidates, platform)
		result[i] = converted
	}
	return result
}
func targetItemFromVideo(video music2bb.Video, platform music2bb.TargetPlatform) music2bb.TargetItem {
	native := ""
	if video.AID != 0 {
		native = strconv.FormatInt(video.AID, 10)
	}
	return music2bb.TargetItem{Platform: platform, ID: video.BVID, NativeID: native, Title: video.Title, Creator: video.Uploader, Duration: video.Duration, PlayCount: video.PlayCount, FavoriteCount: video.FavoriteCount, DanmakuCount: video.DanmakuCount, ChannelID: video.ChannelID, LikeCount: video.LikeCount, CommentCount: video.CommentCount, Description: video.Description, Tags: append([]string(nil), video.Tags...), IsVerified: video.IsVerified}
}
func videoFromTargetItem(item music2bb.TargetItem) music2bb.Video {
	aid, _ := strconv.ParseInt(item.NativeID, 10, 64)
	return music2bb.Video{Platform: item.Platform, BVID: item.ID, AID: aid, Title: item.Title, Uploader: item.Creator, Duration: item.Duration, PlayCount: item.PlayCount, FavoriteCount: item.FavoriteCount, DanmakuCount: item.DanmakuCount, ChannelID: item.ChannelID, LikeCount: item.LikeCount, CommentCount: item.CommentCount, Description: item.Description, Tags: append([]string(nil), item.Tags...), IsVerified: item.IsVerified}
}
func favoriteFromCollection(value music2bb.TargetCollection) music2bb.Favorite {
	id, _ := strconv.ParseInt(value.ID, 10, 64)
	return music2bb.Favorite{ID: id, Title: value.Title, Count: value.Count, MediaCount: value.ItemCount}
}
func legacyTargetObserver(observer music2bb.Observer) music2bb.Observer {
	if observer == nil {
		return nil
	}
	return music2bb.ObserverFunc(func(event music2bb.ProgressEvent) {
		if event.TargetOutcome != nil {
			outcome := matchFromTarget(*event.TargetOutcome)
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

func (s *Session) prepareSearch(ctx context.Context) error {
	s.refreshOnce.Do(func() {
		if s.options.RefreshSearch {
			s.refreshErr = s.backend.ResetAnonymousIdentity(ctx)
		}
	})
	return s.refreshErr
}

func (s *Session) cachePolicy() music2bb.SearchCachePolicy {
	if s.options.RefreshSearch {
		return music2bb.SearchCacheRefresh
	}
	return music2bb.SearchCacheDefault
}

func (s *Session) blockWrites(reason music2bb.RiskControlReason) {
	s.writeBlocked, s.haltReason = true, reason
}

func withStableIDs(songs []music2bb.Song) []music2bb.Song {
	result := append([]music2bb.Song(nil), songs...)
	for i := range result {
		result[i].SourceID = result[i].StableSourceID()
	}
	return result
}

func emit(observer music2bb.Observer, event music2bb.ProgressEvent) {
	if observer != nil {
		observer.Observe(event)
	}
}
func emitOutcome(observer music2bb.Observer, outcome music2bb.MatchResult, current, total int) {
	event := music2bb.ProgressEvent{Kind: music2bb.EventSong, Operation: "match", Current: current, Total: total, Song: &outcome.Song, Outcome: &outcome}
	if outcome.HasSelection {
		event.Match = &outcome
	}
	emit(observer, event)
}

func riskReason(err error) music2bb.RiskControlReason {
	var operation *music2bb.Error
	if errors.As(err, &operation) {
		return operation.RiskReason
	}
	var batch *music2bb.BatchError
	if errors.As(err, &batch) {
		return batch.HaltReason
	}
	return ""
}
