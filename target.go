package music2bb

import (
	"context"
	"fmt"
	"strings"

	"github.com/bagags/music2bb-go/internal/service"
)

// Target is a handle to one immutable built-in conversion target.
type Target struct {
	engine   *Engine
	platform TargetPlatform
}

// Target resolves a built-in conversion target. Target identifiers are
// lowercase ASCII names and are not a public adapter-registration mechanism.
func (e *Engine) Target(platform TargetPlatform) (*Target, error) {
	raw := string(platform)
	value := TargetPlatform(strings.TrimSpace(raw))
	if raw != string(value) || !validTargetPlatform(value) {
		return nil, &Error{Category: ErrorInvalidInput, Operation: "target", Message: fmt.Sprintf("unknown target platform %q", platform), Platform: value}
	}
	if e == nil || e.service == nil || !e.service.HasTarget(service.TargetPlatform(value)) {
		return nil, &Error{Category: ErrorInvalidInput, Operation: "target", Message: fmt.Sprintf("unknown target platform %q", platform), Platform: value}
	}
	return &Target{engine: e, platform: value}, nil
}

func validTargetPlatform(platform TargetPlatform) bool {
	value := string(platform)
	if value == "" || value != strings.ToLower(value) {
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

// Platform returns the resolved target identifier.
func (t *Target) Platform() TargetPlatform { return t.platform }

// Capabilities reports the operations and search identities supported by the target.
func (t *Target) Capabilities() TargetCapabilities {
	value := t.engine.service.TargetCapabilities(service.TargetPlatform(t.platform))
	result := TargetCapabilities{Search: value.Search, Strategy: value.Strategy, Login: value.Login, Collections: value.Collections, Write: value.Write}
	for _, identity := range value.Identities {
		result.Identities = append(result.Identities, SearchIdentity(identity))
	}
	return result
}

func (t *Target) Login(ctx context.Context, observer Observer) (TargetAccount, error) {
	return t.LoginWithOptions(ctx, t.engine.loginDefaults, observer)
}

func (t *Target) LoginWithOptions(ctx context.Context, options LoginOptions, observer Observer) (TargetAccount, error) {
	return t.LoginWithTargetOptions(ctx, TargetLoginOptions{UseStoredCredentials: options.UseStoredCookies, Interactive: options.AllowQR, Timeout: options.Timeout}, observer)
}

// LoginWithTargetOptions authenticates using target-neutral credential semantics.
func (t *Target) LoginWithTargetOptions(ctx context.Context, options TargetLoginOptions, observer Observer) (TargetAccount, error) {
	account, err := t.engine.service.TargetLogin(ctx, service.TargetPlatform(t.platform), service.LoginOptions{
		UseStoredCredentials: options.UseStoredCredentials, Interactive: options.Interactive, Timeout: options.Timeout,
	}, genericObserverAdapter(observer))
	return TargetAccount{Platform: t.platform, ID: account.ID, Name: account.Name}, wrapError(err)
}

func (t *Target) Logout(ctx context.Context) error {
	return wrapError(t.engine.service.TargetLogout(ctx, service.TargetPlatform(t.platform)))
}

// ResetIdentity resets the target's anonymous search identity.
func (t *Target) ResetIdentity(ctx context.Context) error {
	return wrapError(t.engine.service.TargetResetIdentity(ctx, service.TargetPlatform(t.platform)))
}

// ResetAnonymousIdentity is the explicit compatibility spelling for targets
// whose search protocol distinguishes anonymous and authenticated identities.
func (t *Target) ResetAnonymousIdentity(ctx context.Context) error { return t.ResetIdentity(ctx) }

func (t *Target) Match(ctx context.Context, songs []Song, options MatchOptions, observer Observer) ([]TargetMatchResult, error) {
	results, err := t.engine.service.TargetMatch(ctx, service.TargetPlatform(t.platform), songsToInternal(songs), matchOptionsToInternal(options), genericObserverAdapter(observer))
	return targetOutcomesFromInternal(results), wrapError(err)
}

func (t *Target) SearchCandidates(ctx context.Context, song Song, query string, limit int) ([]TargetMatchResult, error) {
	return t.SearchCandidatesWithOptions(ctx, song, query, CandidateSearchOptions{Limit: limit})
}

func (t *Target) SearchCandidatesWithOptions(ctx context.Context, song Song, query string, options CandidateSearchOptions) ([]TargetMatchResult, error) {
	results, err := t.engine.service.TargetSearchCandidates(ctx, service.TargetPlatform(t.platform), songToInternal(song), query, candidateOptionsToInternal(options))
	return targetCandidatesFromInternal(results), wrapError(err)
}

func (t *Target) ItemDetail(ctx context.Context, itemID string) (TargetItem, error) {
	item, err := t.engine.service.TargetItemDetail(ctx, service.TargetPlatform(t.platform), itemID)
	return targetItemFromInternal(item), wrapError(err)
}

func (t *Target) ListCollections(ctx context.Context) ([]TargetCollection, error) {
	collections, err := t.engine.service.TargetListCollections(ctx, service.TargetPlatform(t.platform))
	return targetCollectionsFromInternal(collections), wrapError(err)
}

func (t *Target) CreateCollection(ctx context.Context, request CreateCollectionRequest) (TargetCollection, error) {
	collection, err := t.engine.service.TargetCreateCollection(ctx, service.TargetPlatform(t.platform), service.CreateCollectionRequest{
		Title: request.Title, Intro: request.Intro, Private: request.Private, Privacy: service.CollectionPrivacy(request.Privacy),
	})
	return targetCollectionFromInternal(collection), wrapError(err)
}

func (t *Target) AddToCollection(ctx context.Context, collectionID string, matches []TargetMatchResult, observer Observer) (TargetWriteResult, error) {
	outcomes := make([]service.TargetMatchOutcome, len(matches))
	for index := range matches {
		outcomes[index] = targetOutcomeToInternal(matches[index])
	}
	result, err := t.engine.service.TargetAddToCollection(ctx, service.TargetPlatform(t.platform), collectionID, outcomes, genericObserverAdapter(observer))
	return targetWriteResultFromInternal(result), wrapError(err)
}

func matchOptionsToInternal(options MatchOptions) service.MatchOptions {
	return service.MatchOptions{
		SearchPages: options.SearchPages, TopK: options.TopK, Workers: options.Workers,
		Mode: service.MatchMode(options.Mode), Profile: service.KeywordProfile(options.Profile), Weights: matchWeightsToInternal(options.Weights),
		SearchIdentity: service.SearchIdentity(options.SearchIdentity), SearchBudget: options.SearchBudget, SearchCachePolicy: service.SearchCachePolicy(options.SearchCachePolicy),
	}
}

func candidateOptionsToInternal(options CandidateSearchOptions) service.CandidateSearchOptions {
	return service.CandidateSearchOptions{
		Limit: options.Limit, Mode: service.MatchMode(options.Mode), Profile: service.KeywordProfile(options.Profile), Weights: matchWeightsToInternal(options.Weights),
		SearchIdentity: service.SearchIdentity(options.SearchIdentity), SearchCachePolicy: service.SearchCachePolicy(options.SearchCachePolicy),
	}
}
