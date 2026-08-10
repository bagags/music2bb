package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/bagags/music2bb-go/internal/model"
)

func validateTargetRegistration(r TargetRegistration) error {
	if !validTargetPlatform(r.Platform) {
		return &OperationError{Category: ErrorInvalidInput, Operation: "new", Platform: r.Platform, Message: fmt.Sprintf("invalid target platform %q", r.Platform)}
	}
	if (r.Search == nil) != (r.Strategy == nil) {
		return &OperationError{Category: ErrorInvalidInput, Operation: "new", Platform: r.Platform, Message: "target search and strategy must be registered together"}
	}
	if r.Auth == nil && r.Search == nil && r.Collections == nil && r.Writer == nil {
		return &OperationError{Category: ErrorInvalidInput, Operation: "new", Platform: r.Platform, Message: "at least one target capability is required"}
	}
	return nil
}

func validTargetPlatform(platform TargetPlatform) bool {
	value := string(platform)
	if value == "" || value != strings.TrimSpace(value) || value != strings.ToLower(value) {
		return false
	}
	for index, char := range value {
		if (char >= 'a' && char <= 'z') || (index > 0 && char >= '0' && char <= '9') || (index > 0 && (char == '-' || char == '_')) {
			continue
		}
		return false
	}
	return true
}

func (e *Engine) HasTarget(platform TargetPlatform) bool {
	if e == nil {
		return false
	}
	_, ok := e.targets[platform]
	return ok
}

func (e *Engine) TargetCapabilities(platform TargetPlatform) TargetCapabilities {
	target, ok := e.targets[platform]
	if !ok {
		return TargetCapabilities{}
	}
	return TargetCapabilities{
		Search: target.Search != nil, Strategy: target.Strategy != nil, Login: target.Auth != nil,
		Collections: target.Collections != nil, Write: target.Writer != nil,
		Identities: append([]SearchIdentity(nil), target.Identities...),
	}
}

func unsupported(platform TargetPlatform, operation string) error {
	return &OperationError{Category: ErrorUnsupported, Operation: operation, Platform: platform, Message: fmt.Sprintf("target %q does not support this operation", platform)}
}

func (e *Engine) target(platform TargetPlatform, operation string) (TargetRegistration, error) {
	registration, ok := e.targets[platform]
	if !ok || strings.TrimSpace(string(platform)) == "" {
		return TargetRegistration{}, &OperationError{Category: ErrorInvalidInput, Operation: operation, Platform: platform, Message: fmt.Sprintf("unknown target platform %q", platform)}
	}
	return registration, nil
}

func (e *Engine) TargetLogin(ctx context.Context, platform TargetPlatform, opts LoginOptions, observer Observer) (TargetAccount, error) {
	target, err := e.target(platform, "login")
	if err != nil {
		return TargetAccount{}, err
	}
	if target.Auth == nil {
		return TargetAccount{}, unsupported(platform, "login")
	}
	updates := serial(observer, e.now)
	account, err := target.Auth.Login(ctx, opts, func(update LoginUpdate) {
		kind := EventProgress
		if update.QRPayload != "" {
			kind = EventQR
		}
		updates.emit(ProgressEvent{Kind: kind, Platform: platform, Operation: "login", Message: update.Status, QRPayload: update.QRPayload, AuthorizationURL: update.AuthorizationURL})
	})
	if err != nil {
		return TargetAccount{}, targetError(platform, classifyContext("login", ErrorAuthentication, err))
	}
	account.Platform = platform
	return account, nil
}

func (e *Engine) TargetLogout(ctx context.Context, platform TargetPlatform) error {
	target, err := e.target(platform, "logout")
	if err != nil {
		return err
	}
	if target.Auth == nil {
		return unsupported(platform, "logout")
	}
	return targetError(platform, classifyContext("logout", ErrorInternal, target.Auth.Logout(ctx)))
}

func (e *Engine) TargetResetIdentity(ctx context.Context, platform TargetPlatform) error {
	target, err := e.target(platform, "reset identity")
	if err != nil {
		return err
	}
	resetter, ok := target.Search.(TargetIdentityResetter)
	if !ok {
		return unsupported(platform, "reset identity")
	}
	return targetError(platform, classifyContext("reset identity", ErrorInternal, resetter.ResetIdentity(ctx)))
}

func (e *Engine) resolveTargetStrategy(target TargetRegistration, operation string, opts MatchOptions) (TargetMatchStrategy, error) {
	mode, profile := opts.Mode, opts.Profile
	if mode == "" {
		mode = MatchModeStandard
	}
	if mode != MatchModeStandard && mode != MatchModeClassical {
		return nil, &OperationError{Category: ErrorInvalidInput, Operation: operation, Platform: target.Platform, Message: fmt.Sprintf("unknown match mode %q", mode)}
	}
	if profile == "" {
		profile = KeywordProfileDefault
	}
	strategy, err := target.Strategy.ResolveTargetStrategy(mode, profile, opts.Weights)
	if err != nil {
		return nil, &OperationError{Category: ErrorInvalidInput, Operation: operation, Platform: target.Platform, Err: err}
	}
	return strategy, nil
}

func validateTargetSearchOptions(target TargetRegistration, operation string, identity SearchIdentity, policy SearchCachePolicy) error {
	allowed := target.Identities
	if len(allowed) == 0 {
		allowed = []SearchIdentity{SearchIdentityAnonymous, SearchIdentitySession}
	}
	valid := false
	for _, candidate := range allowed {
		valid = valid || identity == candidate
	}
	if !valid {
		return &OperationError{Category: ErrorInvalidInput, Operation: operation, Platform: target.Platform, Message: fmt.Sprintf("unsupported search identity %q", identity)}
	}
	if policy != SearchCacheDefault && policy != SearchCacheBypass && policy != SearchCacheRefresh {
		return &OperationError{Category: ErrorInvalidInput, Operation: operation, Platform: target.Platform, Message: fmt.Sprintf("unknown search cache policy %q", policy)}
	}
	return nil
}

func (e *Engine) TargetMatch(ctx context.Context, platform TargetPlatform, songs []model.Song, opts MatchOptions, observer Observer) ([]TargetMatchOutcome, error) {
	target, err := e.target(platform, "match")
	if err != nil {
		return nil, err
	}
	if target.Search == nil || target.Strategy == nil {
		return nil, unsupported(platform, "match")
	}
	if len(songs) == 0 {
		return nil, &OperationError{Category: ErrorInvalidInput, Operation: "match", Platform: platform, Message: "songs are required"}
	}
	strategy, err := e.resolveTargetStrategy(target, "match", opts)
	if err != nil {
		return nil, err
	}
	opts = opts.normalized()
	if opts.SearchIdentity == SearchIdentityAnonymous && len(target.Identities) == 1 {
		opts.SearchIdentity = target.Identities[0]
	}
	if err := validateTargetSearchOptions(target, "match", opts.SearchIdentity, opts.SearchCachePolicy); err != nil {
		return nil, err
	}
	if opts.Workers > len(songs) {
		opts.Workers = len(songs)
	}
	matchCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	outcomes := make([]TargetMatchOutcome, len(songs))
	for index, song := range songs {
		outcomes[index] = TargetMatchOutcome{Song: song, NeedsReview: true, ReviewReason: model.ReviewNotSearched, SearchIdentity: opts.SearchIdentity, SearchStatus: SearchStatusNotSearched}
	}
	updates := serial(observer, e.now)
	jobs := make(chan int)
	var workers sync.WaitGroup
	var progress sync.Mutex
	completed := 0
	for worker := 0; worker < opts.Workers; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				outcome, fatal := e.targetMatchSong(matchCtx, target, strategy, songs[index], opts)
				if outcome.Failure != nil {
					outcome.Failure.Index = index
				}
				outcomes[index] = outcome
				if fatal != nil {
					cancel(fatal)
				}
				progress.Lock()
				completed++
				event := ProgressEvent{Kind: EventSong, Platform: platform, Operation: "match", Current: completed, Total: len(songs), Song: &outcomes[index].Song, TargetOutcome: &outcomes[index]}
				if outcome.HasSelection {
					event.Item = outcome.Selected.Item
				}
				updates.emit(event)
				progress.Unlock()
			}
		}()
	}
	for index := range songs {
		select {
		case jobs <- index:
		case <-matchCtx.Done():
			break
		}
		if matchCtx.Err() != nil {
			break
		}
	}
	close(jobs)
	workers.Wait()
	if ctx.Err() != nil {
		return outcomes, &OperationError{Category: ErrorCancelled, Operation: "match", Platform: platform, Err: ctx.Err()}
	}
	cause := context.Cause(matchCtx)
	if reason := riskControlReason(cause); reason != "" {
		return outcomes, &BatchError{Category: ErrorNetwork, Platform: platform, HaltReason: reason, SearchIdentity: opts.SearchIdentity}
	}
	if cause != nil && !errors.Is(cause, context.Canceled) && !errors.Is(cause, context.DeadlineExceeded) {
		return outcomes, targetError(platform, cause)
	}
	var failures []ItemFailure
	for _, outcome := range outcomes {
		if outcome.Failure != nil {
			failures = append(failures, *outcome.Failure)
		}
	}
	if len(failures) != 0 {
		return outcomes, &BatchError{Category: ErrorNetwork, Platform: platform, Failures: failures}
	}
	return outcomes, nil
}

func (e *Engine) targetMatchSong(ctx context.Context, target TargetRegistration, strategy TargetMatchStrategy, song model.Song, opts MatchOptions) (TargetMatchOutcome, error) {
	outcome := TargetMatchOutcome{Song: song, NeedsReview: true, ReviewReason: model.ReviewNotSearched, SearchIdentity: opts.SearchIdentity, SearchStatus: SearchStatusNotSearched}
	queries := flattenQueries(strategy.QueryPhases(song))
	items := make([]TargetItem, 0)
	seen := make(map[string]struct{})
	cursors := make(map[string]string, len(queries))
	exhausted := make(map[string]bool, len(queries))
	var lastErr error
	budgetLimited := false
	for page := 0; page < opts.SearchPages; page++ {
		for _, query := range queries {
			if exhausted[query] {
				continue
			}
			cacheOnly := outcome.RemoteRequests >= opts.SearchBudget
			if cacheOnly && opts.SearchCachePolicy != SearchCacheDefault {
				budgetLimited = true
				break
			}
			response, err := target.Search.Search(ctx, SearchRequest{Keyword: query, Cursor: cursors[query], PageSize: 20, Identity: opts.SearchIdentity, CachePolicy: opts.SearchCachePolicy, CacheOnly: cacheOnly})
			if isSearchCacheMiss(err) {
				budgetLimited = true
				continue
			}
			if response.CacheHit {
				outcome.CacheHits++
			} else if response.RemoteRequest {
				outcome.RemoteRequests++
			}
			if err != nil {
				lastErr = err
				if reason := riskControlReason(err); reason != "" {
					outcome.Candidates = retainTargetCandidates(rankTarget(strategy, target.Platform, song, items), opts.TopK)
					outcome.SearchStatus, outcome.ReviewReason, outcome.RiskReason = SearchStatusRiskControl, model.ReviewRiskControl, reason
					return outcome, err
				}
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) && !errors.Is(cause, context.DeadlineExceeded) {
						outcome.Candidates = retainTargetCandidates(rankTarget(strategy, target.Platform, song, items), opts.TopK)
						return outcome, nil
					}
					outcome.Failure = &ItemFailure{Operation: "search", Item: song.Name, Reason: err.Error()}
					outcome.ReviewReason, outcome.SearchStatus = model.ReviewSearchFailed, SearchStatusFailed
					return outcome, nil
				}
				if isBatchFatal(err) {
					outcome.Failure = &ItemFailure{Operation: "search", Item: song.Name, Reason: err.Error()}
					outcome.ReviewReason, outcome.SearchStatus = model.ReviewSearchFailed, SearchStatusFailed
					return outcome, err
				}
				continue
			}
			if response.NextCursor == "" {
				exhausted[query] = true
			} else {
				cursors[query] = response.NextCursor
			}
			for _, item := range response.Items {
				item.Platform = target.Platform
				key := string(target.Platform) + "\x00" + item.ID
				if item.ID == "" {
					key = string(target.Platform) + "\x00" + item.Title + "\x00" + item.Creator
				}
				if _, ok := seen[key]; ok {
					continue
				}
				seen[key] = struct{}{}
				items = append(items, cloneTargetItem(item))
			}
			ranked := rankTarget(strategy, target.Platform, song, items)
			decision := strategy.Decide(song, ranked, false)
			outcome.Candidates = retainTargetCandidates(ranked, opts.TopK)
			if selectTargetOutcome(&outcome, ranked, decision) {
				return outcome, nil
			}
			outcome.ReviewReason = decision.ReviewReason
		}
	}
	ranked := rankTarget(strategy, target.Platform, song, items)
	decision := strategy.Decide(song, ranked, true)
	outcome.Candidates = retainTargetCandidates(ranked, opts.TopK)
	if selectTargetOutcome(&outcome, ranked, decision) {
		return outcome, nil
	}
	outcome.ReviewReason = decision.ReviewReason
	switch {
	case lastErr != nil && len(outcome.Candidates) == 0:
		outcome.Failure = &ItemFailure{Operation: "search", Item: song.Name, Reason: lastErr.Error()}
		outcome.ReviewReason, outcome.SearchStatus = model.ReviewSearchFailed, SearchStatusFailed
	case budgetLimited:
		outcome.SearchStatus = SearchStatusBudgetExhausted
		if outcome.ReviewReason == model.ReviewNone {
			outcome.ReviewReason = model.ReviewBudgetExhausted
		}
	default:
		outcome.SearchStatus = SearchStatusCompleted
		if len(outcome.Candidates) == 0 && outcome.ReviewReason == model.ReviewNone {
			outcome.ReviewReason = model.ReviewNoCandidates
		}
	}
	outcome.NeedsReview = true
	return outcome, nil
}

func selectTargetOutcome(outcome *TargetMatchOutcome, ranked []TargetMatchResult, decision MatchDecision) bool {
	if decision.SelectedIndex < 0 || decision.SelectedIndex >= len(ranked) {
		return false
	}
	outcome.Selected = cloneTargetMatchResult(ranked[decision.SelectedIndex])
	outcome.HasSelection = outcome.Selected.Item != nil
	outcome.NeedsReview = !outcome.HasSelection
	outcome.ReviewReason, outcome.SearchStatus = model.ReviewNone, SearchStatusCompleted
	return true
}

func (e *Engine) TargetSearchCandidates(ctx context.Context, platform TargetPlatform, song model.Song, query string, options CandidateSearchOptions) ([]TargetMatchResult, error) {
	target, err := e.target(platform, "search")
	if err != nil {
		return nil, err
	}
	if target.Search == nil || target.Strategy == nil {
		return nil, unsupported(platform, "search")
	}
	if strings.TrimSpace(query) == "" {
		return nil, &OperationError{Category: ErrorInvalidInput, Operation: "search", Platform: platform, Message: "query is required"}
	}
	if options.Limit < 1 {
		options.Limit = 10
	}
	if options.SearchIdentity == "" {
		options.SearchIdentity = SearchIdentityAnonymous
		if len(target.Identities) == 1 {
			options.SearchIdentity = target.Identities[0]
		}
	}
	if err := validateTargetSearchOptions(target, "search", options.SearchIdentity, options.SearchCachePolicy); err != nil {
		return nil, err
	}
	strategy, err := e.resolveTargetStrategy(target, "search", MatchOptions{Mode: options.Mode, Profile: options.Profile, Weights: options.Weights})
	if err != nil {
		return nil, err
	}
	response, err := target.Search.Search(ctx, SearchRequest{Keyword: query, PageSize: options.Limit, Identity: options.SearchIdentity, CachePolicy: options.SearchCachePolicy})
	if err != nil {
		return nil, targetError(platform, classifyContext("search", ErrorNetwork, err))
	}
	for index := range response.Items {
		response.Items[index].Platform = platform
	}
	return rankTarget(strategy, platform, song, response.Items), nil
}

func (e *Engine) TargetItemDetail(ctx context.Context, platform TargetPlatform, itemID string) (TargetItem, error) {
	target, err := e.target(platform, "item detail")
	if err != nil {
		return TargetItem{}, err
	}
	if target.Search == nil {
		return TargetItem{}, unsupported(platform, "item detail")
	}
	if strings.TrimSpace(itemID) == "" {
		return TargetItem{}, &OperationError{Category: ErrorInvalidInput, Operation: "item detail", Platform: platform, Message: "item ID is required"}
	}
	item, err := target.Search.ItemDetail(ctx, itemID)
	item.Platform = platform
	return cloneTargetItem(item), targetError(platform, classifyContext("item detail", ErrorNetwork, err))
}

func (e *Engine) TargetListCollections(ctx context.Context, platform TargetPlatform) ([]TargetCollection, error) {
	target, err := e.target(platform, "list collections")
	if err != nil {
		return nil, err
	}
	if target.Collections == nil {
		return nil, unsupported(platform, "list collections")
	}
	values, err := target.Collections.ListCollections(ctx)
	if err != nil {
		return nil, targetError(platform, classifyContext("list collections", ErrorAuthentication, err))
	}
	result := make([]TargetCollection, len(values))
	for index := range values {
		result[index] = values[index]
		result[index].Platform = platform
	}
	return result, nil
}

func (e *Engine) TargetCreateCollection(ctx context.Context, platform TargetPlatform, request CreateCollectionRequest) (TargetCollection, error) {
	target, err := e.target(platform, "create collection")
	if err != nil {
		return TargetCollection{}, err
	}
	if target.Collections == nil {
		return TargetCollection{}, unsupported(platform, "create collection")
	}
	if strings.TrimSpace(request.Title) == "" {
		return TargetCollection{}, &OperationError{Category: ErrorInvalidInput, Operation: "create collection", Platform: platform, Message: "title is required"}
	}
	if request.Privacy == "" {
		if request.Private {
			request.Privacy = CollectionPrivacyPrivate
		} else {
			request.Privacy = CollectionPrivacyPublic
		}
	}
	if request.Privacy != CollectionPrivacyPrivate && request.Privacy != CollectionPrivacyPublic && request.Privacy != CollectionPrivacyUnlisted {
		return TargetCollection{}, &OperationError{Category: ErrorInvalidInput, Operation: "create collection", Platform: platform, Message: fmt.Sprintf("unknown collection privacy %q", request.Privacy)}
	}
	value, err := target.Collections.CreateCollection(ctx, request)
	value.Platform = platform
	return value, targetError(platform, classifyContext("create collection", ErrorWriteFailed, err))
}

func (e *Engine) TargetAddToCollection(ctx context.Context, platform TargetPlatform, collectionID string, outcomes []TargetMatchOutcome, observer Observer) (TargetWriteResult, error) {
	target, err := e.target(platform, "write collection")
	if err != nil {
		return TargetWriteResult{}, err
	}
	if target.Writer == nil {
		return TargetWriteResult{}, unsupported(platform, "write collection")
	}
	if strings.TrimSpace(collectionID) == "" {
		return TargetWriteResult{}, &OperationError{Category: ErrorInvalidInput, Operation: "write collection", Platform: platform, Message: "collection ID is required"}
	}
	items := make([]TargetItem, 0, len(outcomes))
	for _, outcome := range outcomes {
		if outcome.HasSelection && outcome.Selected.Item != nil {
			item := cloneTargetItem(*outcome.Selected.Item)
			if item.Platform != "" && item.Platform != platform {
				return TargetWriteResult{}, &OperationError{Category: ErrorInvalidInput, Operation: "write collection", Platform: platform, Message: fmt.Sprintf("item %q belongs to target %q", item.ID, item.Platform)}
			}
			if strings.TrimSpace(item.ID) == "" {
				return TargetWriteResult{}, &OperationError{Category: ErrorInvalidInput, Operation: "write collection", Platform: platform, Message: "selected item ID is required"}
			}
			item.Platform = platform
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return TargetWriteResult{Platform: platform, CollectionID: collectionID}, &OperationError{Category: ErrorNoMatches, Operation: "write collection", Platform: platform, Message: "no selected items"}
	}
	updates := serial(observer, e.now)
	completed := 0
	var receiptMu sync.Mutex
	receipts := make(map[string]struct{})
	emitReceipt := func(receipt TargetWriteReceipt) {
		receiptMu.Lock()
		if receipt.Status == "" {
			if receipt.Succeeded {
				receipt.Status = TargetWriteWritten
			} else {
				receipt.Status = TargetWriteFailed
			}
		}
		receipt.Succeeded = receipt.Status == TargetWriteWritten || receipt.Status == TargetWriteSkipped
		key := fmt.Sprintf("%s\x00%s", receipt.Status, receipt.ItemID)
		if _, exists := receipts[key]; exists {
			receiptMu.Unlock()
			return
		}
		receipts[key] = struct{}{}
		completed++
		current := completed
		receiptMu.Unlock()
		receipt.Platform, receipt.CollectionID = platform, collectionID
		item := findTargetItem(items, receipt.ItemID)
		collection := TargetCollection{Platform: platform, ID: collectionID}
		updates.emit(ProgressEvent{Kind: EventTargetItem, Platform: platform, Operation: "write_collection", Message: receipt.ItemID, Current: current, Total: len(items), Item: item, Collection: &collection, TargetWriteReceipt: &receipt})
	}
	result, writeErr := target.Writer.AddToCollection(ctx, collectionID, items, func(receipt TargetWriteReceipt) {
		emitReceipt(receipt)
	})
	for _, itemID := range result.Succeeded {
		emitReceipt(TargetWriteReceipt{ItemID: itemID, Succeeded: true, Status: TargetWriteWritten})
	}
	for _, itemID := range result.Skipped {
		emitReceipt(TargetWriteReceipt{ItemID: itemID, Succeeded: true, Status: TargetWriteSkipped})
	}
	for _, failure := range result.Failed {
		emitReceipt(TargetWriteReceipt{ItemID: failure.ItemID, Status: TargetWriteFailed, Reason: failure.Reason})
	}
	result.Platform, result.CollectionID = platform, collectionID
	result.Succeeded = append([]string(nil), result.Succeeded...)
	result.Skipped = append([]string(nil), result.Skipped...)
	result.Failed = append([]TargetWriteFailure(nil), result.Failed...)
	if writeErr != nil {
		category := ErrorPartialWrite
		if len(result.Succeeded)+len(result.Skipped) == 0 {
			category = ErrorWriteFailed
		}
		return result, targetError(platform, classifyContext("write collection", category, writeErr))
	}
	if len(result.Failed) != 0 {
		category := ErrorPartialWrite
		if len(result.Succeeded)+len(result.Skipped) == 0 {
			category = ErrorWriteFailed
		}
		return result, &OperationError{Category: category, Operation: "write collection", Platform: platform, Message: fmt.Sprintf("%d item(s) failed", len(result.Failed))}
	}
	return result, nil
}

func targetError(platform TargetPlatform, err error) error {
	if err == nil {
		return nil
	}
	var operation *OperationError
	if errors.As(err, &operation) {
		clone := *operation
		clone.Platform = platform
		return &clone
	}
	var batch *BatchError
	if errors.As(err, &batch) {
		clone := *batch
		clone.Platform = platform
		return &clone
	}
	return &OperationError{Category: ErrorInternal, Platform: platform, Err: err}
}

func cloneTargetItem(item TargetItem) TargetItem {
	item.Tags = append([]string(nil), item.Tags...)
	return item
}
func cloneTargetItems(items []TargetItem) []TargetItem {
	result := make([]TargetItem, len(items))
	for i := range items {
		result[i] = cloneTargetItem(items[i])
	}
	return result
}
func cloneTargetMatchResult(value TargetMatchResult) TargetMatchResult {
	if value.Item != nil {
		item := cloneTargetItem(*value.Item)
		value.Item = &item
	}
	return value
}
func cloneTargetMatchResults(values []TargetMatchResult) []TargetMatchResult {
	result := make([]TargetMatchResult, len(values))
	for i := range values {
		result[i] = cloneTargetMatchResult(values[i])
	}
	return result
}

func rankTarget(strategy TargetMatchStrategy, platform TargetPlatform, song model.Song, items []TargetItem) []TargetMatchResult {
	values := cloneTargetMatchResults(strategy.Rank(song, cloneTargetItems(items), len(items)))
	for index := range values {
		values[index].Song = song
		if values[index].Item != nil {
			values[index].Item.Platform = platform
		}
	}
	return values
}
func retainTargetCandidates(values []TargetMatchResult, limit int) []TargetMatchResult {
	if limit < len(values) {
		values = values[:limit]
	}
	return cloneTargetMatchResults(values)
}
func findTargetItem(items []TargetItem, id string) *TargetItem {
	for _, item := range items {
		if item.ID == id {
			clone := cloneTargetItem(item)
			return &clone
		}
	}
	return nil
}

type legacyTarget struct {
	match          MatchClient
	account        AccountClient
	strategy       MatchStrategy
	targetStrategy TargetStrategyResolver
}

func legacyTargetRegistration(match MatchClient, account AccountClient, strategy MatchStrategy) TargetRegistration {
	adapter := &legacyTarget{match: match, account: account, strategy: strategy}
	return TargetRegistration{Platform: TargetBilibili, Auth: adapter, Search: adapter, Collections: adapter, Writer: adapter, Strategy: adapter, Identities: []SearchIdentity{SearchIdentityAnonymous, SearchIdentitySession}}
}

// BilibiliTargetRegistration adapts the internal Bilibili compatibility
// interfaces into an explicit built-in target registration.
func BilibiliTargetRegistration(match MatchClient, account AccountClient, strategy MatchStrategy) TargetRegistration {
	return legacyTargetRegistration(match, account, strategy)
}

// BilibiliTargetRegistrationWithStrategy uses a target-neutral strategy
// resolver while retaining the legacy strategy for compatibility methods.
func BilibiliTargetRegistrationWithStrategy(match MatchClient, account AccountClient, strategy MatchStrategy, targetStrategy TargetStrategyResolver) TargetRegistration {
	registration := legacyTargetRegistration(match, account, strategy)
	adapter := registration.Auth.(*legacyTarget)
	adapter.targetStrategy = targetStrategy
	return registration
}

func (a *legacyTarget) Login(ctx context.Context, opts LoginOptions, update func(LoginUpdate)) (TargetAccount, error) {
	if !opts.UseStoredCookies && opts.UseStoredCredentials {
		opts.UseStoredCookies = true
	}
	if !opts.AllowQR && opts.Interactive {
		opts.AllowQR = true
	}
	value, err := a.account.Login(ctx, opts, update)
	return TargetAccount{Platform: TargetBilibili, ID: strconv.FormatInt(value.ID, 10), Name: value.Name}, err
}
func (a *legacyTarget) Logout(ctx context.Context) error { return a.account.Logout(ctx) }
func (a *legacyTarget) ResetIdentity(ctx context.Context) error {
	resetter, ok := a.match.(AnonymousIdentityResetter)
	if !ok {
		return errors.New("match client does not support anonymous identity reset")
	}
	return resetter.ResetAnonymousIdentity(ctx)
}
func (a *legacyTarget) Search(ctx context.Context, request SearchRequest) (TargetSearchResponse, error) {
	page := 1
	if request.Cursor != "" {
		parsed, err := strconv.Atoi(request.Cursor)
		if err != nil || parsed < 1 {
			return TargetSearchResponse{}, errors.New("invalid Bilibili search cursor")
		}
		page = parsed
	}
	request.Page = page
	response, err := searchLegacy(ctx, a.match, request)
	result := TargetSearchResponse{CacheHit: response.CacheHit, RemoteRequest: response.RemoteRequest, NextCursor: strconv.Itoa(page + 1)}
	for _, video := range response.Videos {
		result.Items = append(result.Items, targetItemFromVideo(video))
	}
	return result, err
}
func (a *legacyTarget) ItemDetail(ctx context.Context, id string) (TargetItem, error) {
	value, err := a.match.VideoDetail(ctx, id)
	return targetItemFromVideo(value), err
}
func (a *legacyTarget) ListCollections(ctx context.Context) ([]TargetCollection, error) {
	values, err := a.account.ListFavorites(ctx)
	result := make([]TargetCollection, len(values))
	for i, value := range values {
		result[i] = TargetCollection{Platform: TargetBilibili, ID: strconv.FormatInt(value.ID, 10), Title: value.Title, Count: value.Count, ItemCount: value.MediaCount}
	}
	return result, err
}
func (a *legacyTarget) CreateCollection(ctx context.Context, request CreateCollectionRequest) (TargetCollection, error) {
	if request.Privacy == CollectionPrivacyUnlisted {
		return TargetCollection{}, unsupported(TargetBilibili, "create unlisted collection")
	}
	private := request.Private
	if request.Privacy != "" {
		private = request.Privacy == CollectionPrivacyPrivate
	}
	value, err := a.account.CreateFavorite(ctx, CreateFavoriteRequest{Title: request.Title, Intro: request.Intro, Private: private})
	privacy := CollectionPrivacyPublic
	if private {
		privacy = CollectionPrivacyPrivate
	}
	return TargetCollection{Platform: TargetBilibili, ID: strconv.FormatInt(value.ID, 10), Title: value.Title, Count: value.Count, ItemCount: value.MediaCount, Privacy: privacy}, err
}
func (a *legacyTarget) AddToCollection(ctx context.Context, id string, items []TargetItem, receipt func(TargetWriteReceipt)) (TargetWriteResult, error) {
	favoriteID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || favoriteID <= 0 {
		return TargetWriteResult{}, errors.New("collection ID must be a positive integer")
	}
	videos := make([]model.Video, len(items))
	for i := range items {
		videos[i] = videoFromTargetItem(items[i])
	}
	var value AddResult
	if reporting, ok := a.account.(AccountClientWithWriteReceipts); ok {
		value, err = reporting.AddToFavoriteWithReceipts(ctx, favoriteID, videos, func(r WriteReceipt) {
			if receipt != nil {
				status := TargetWriteFailed
				if r.Succeeded {
					status = TargetWriteWritten
				}
				receipt(TargetWriteReceipt{Platform: TargetBilibili, CollectionID: id, ItemID: r.BVID, Succeeded: r.Succeeded, Status: status, Reason: r.Reason})
			}
		})
	} else {
		value, err = a.account.AddToFavorite(ctx, favoriteID, videos)
		if receipt != nil {
			for _, itemID := range value.Succeeded {
				receipt(TargetWriteReceipt{Platform: TargetBilibili, CollectionID: id, ItemID: itemID, Succeeded: true, Status: TargetWriteWritten})
			}
			for _, failure := range value.Failed {
				receipt(TargetWriteReceipt{Platform: TargetBilibili, CollectionID: id, ItemID: failure.BVID, Status: TargetWriteFailed, Reason: failure.Reason})
			}
		}
	}
	result := TargetWriteResult{Platform: TargetBilibili, CollectionID: id, Succeeded: append([]string(nil), value.Succeeded...)}
	for _, failure := range value.Failed {
		result.Failed = append(result.Failed, TargetWriteFailure{ItemID: failure.BVID, Reason: failure.Reason})
	}
	return result, err
}
func (a *legacyTarget) ResolveTargetStrategy(mode MatchMode, profile KeywordProfile, weights *MatchWeights) (TargetMatchStrategy, error) {
	if a.targetStrategy != nil {
		return a.targetStrategy.ResolveTargetStrategy(mode, profile, weights)
	}
	strategy := a.strategy
	if resolver, ok := strategy.(MatchStrategyResolver); ok {
		resolved, err := resolver.ResolveMatchStrategy(mode, profile, weights)
		if err != nil {
			return nil, err
		}
		strategy = resolved
	} else if mode != MatchModeStandard || profile != KeywordProfileDefault || weights != nil {
		return nil, errors.New("match strategy does not support modes, profiles, or custom weights")
	}
	return legacyTargetStrategy{strategy: strategy}, nil
}
func (a *legacyTarget) ResolveKeywordProfile(profile KeywordProfile) (KeywordProfileInfo, error) {
	if a.targetStrategy != nil {
		return a.targetStrategy.ResolveKeywordProfile(profile)
	}
	if resolver, ok := a.strategy.(KeywordProfileResolver); ok {
		return resolver.ResolveKeywordProfile(profile)
	}
	if profile == KeywordProfileDefault {
		return KeywordProfileInfo{Name: profile}, nil
	}
	return KeywordProfileInfo{}, errors.New("match strategy does not support keyword profiles")
}

type legacyTargetStrategy struct{ strategy MatchStrategy }

func (a legacyTargetStrategy) QueryPhases(song model.Song) []QueryPhase {
	return a.strategy.QueryPhases(song)
}
func (a legacyTargetStrategy) Rank(song model.Song, items []TargetItem, total int) []TargetMatchResult {
	videos := make([]model.Video, len(items))
	for i := range items {
		videos[i] = videoFromTargetItem(items[i])
	}
	values := a.strategy.Rank(song, videos, total)
	result := make([]TargetMatchResult, len(values))
	for i := range values {
		result[i] = targetMatchFromVideo(values[i])
	}
	return result
}
func (a legacyTargetStrategy) Decide(song model.Song, values []TargetMatchResult, final bool) MatchDecision {
	legacy := make([]model.MatchResult, len(values))
	for i := range values {
		legacy[i] = videoMatchFromTarget(values[i])
	}
	return a.strategy.Decide(song, legacy, final)
}

func searchLegacy(ctx context.Context, client MatchClient, request SearchRequest) (SearchResponse, error) {
	if withMetadata, ok := client.(MatchClientWithSearchMetadata); ok {
		return withMetadata.SearchVideosWithMetadata(ctx, request)
	}
	if request.CacheOnly {
		return SearchResponse{}, searchCacheMissError{}
	}
	videos, err := client.SearchVideos(ctx, request)
	return SearchResponse{Videos: videos, RemoteRequest: true}, err
}
func targetItemFromVideo(v model.Video) TargetItem {
	return TargetItem{Platform: TargetBilibili, ID: v.BVID, NativeID: optionalInt64(v.AID), Title: v.Title, Creator: v.Uploader, Duration: v.Duration, PlayCount: v.PlayCount, FavoriteCount: v.FavoriteCount, DanmakuCount: v.DanmakuCount, Description: v.Description, Tags: append([]string(nil), v.Tags...), IsVerified: v.IsVerified}
}
func videoFromTargetItem(v TargetItem) model.Video {
	aid, _ := strconv.ParseInt(v.NativeID, 10, 64)
	return model.Video{BVID: v.ID, AID: aid, Title: v.Title, Uploader: v.Creator, Duration: v.Duration, PlayCount: v.PlayCount, FavoriteCount: v.FavoriteCount, DanmakuCount: v.DanmakuCount, Description: v.Description, Tags: append([]string(nil), v.Tags...), IsVerified: v.IsVerified}
}
func optionalInt64(value int64) string {
	if value == 0 {
		return ""
	}
	return strconv.FormatInt(value, 10)
}
func targetMatchFromVideo(v model.MatchResult) TargetMatchResult {
	result := TargetMatchResult{Song: v.Song, Score: v.Score, TitleScore: v.TitleScore, ArtistScore: v.ArtistScore, PreferenceScore: v.PreferenceScore, PopularityScore: v.PopularityScore, CreatorScore: v.UploaderScore, Matched: v.Matched, ManualOverride: v.ManualOverride, ReviewReason: v.ReviewReason}
	if v.Video != nil {
		item := targetItemFromVideo(*v.Video)
		result.Item = &item
	}
	return result
}
func videoMatchFromTarget(v TargetMatchResult) model.MatchResult {
	result := model.MatchResult{Song: v.Song, Score: v.Score, TitleScore: v.TitleScore, ArtistScore: v.ArtistScore, PreferenceScore: v.PreferenceScore, PopularityScore: v.PopularityScore, UploaderScore: v.CreatorScore, Matched: v.Matched, ManualOverride: v.ManualOverride, ReviewReason: v.ReviewReason}
	if v.Item != nil {
		item := videoFromTargetItem(*v.Item)
		result.Video = &item
	}
	return result
}
