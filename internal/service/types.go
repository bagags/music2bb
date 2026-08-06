package service

import (
	"context"
	"time"

	"github.com/bagags/music2bb-go/internal/model"
)

type Account struct {
	ID   int64
	Name string
}

type LoginOptions struct {
	UseStoredCookies bool
	AllowQR          bool
	Timeout          time.Duration
}

type ParseOptions struct {
	BrowserPolicy BrowserPolicy
}

type PlaylistResult struct {
	Songs         []model.Song
	ExpectedTotal int
}

type BrowserPolicy string

const (
	BrowserAuto   BrowserPolicy = "auto"
	BrowserNever  BrowserPolicy = "never"
	BrowserAlways BrowserPolicy = "always"
)

type MatchOptions struct {
	SearchPages       int
	TopK              int
	Workers           int
	Mode              MatchMode
	Profile           KeywordProfile
	Weights           *MatchWeights
	SearchIdentity    SearchIdentity
	SearchBudget      int
	SearchCachePolicy SearchCachePolicy
}

type MatchMode string

const (
	MatchModeStandard  MatchMode = "standard"
	MatchModeClassical MatchMode = "classical"
)

type KeywordProfile string

const KeywordProfileDefault KeywordProfile = "default"

type KeywordProfileInfo struct {
	Name   KeywordProfile
	SHA256 string
}

type MatchWeights struct {
	Title      float64
	Artist     float64
	Preference float64
	Popularity float64
	Uploader   float64
}

type CandidateSearchOptions struct {
	Limit             int
	Mode              MatchMode
	Profile           KeywordProfile
	Weights           *MatchWeights
	SearchIdentity    SearchIdentity
	SearchCachePolicy SearchCachePolicy
}

type SearchIdentity string

const (
	SearchIdentityAnonymous SearchIdentity = "anonymous"
	SearchIdentitySession   SearchIdentity = "session"
)

type SearchCachePolicy string

const (
	SearchCacheDefault SearchCachePolicy = ""
	SearchCacheBypass  SearchCachePolicy = "bypass"
	SearchCacheRefresh SearchCachePolicy = "refresh"
)

type SearchStatus string

const (
	SearchStatusCompleted       SearchStatus = "completed"
	SearchStatusRiskControl     SearchStatus = "risk_control"
	SearchStatusNotSearched     SearchStatus = "not_searched"
	SearchStatusBudgetExhausted SearchStatus = "budget_exhausted"
	SearchStatusFailed          SearchStatus = "failed"
)

type RiskControlReason string

const (
	RiskControlVoucher  RiskControlReason = "voucher"
	RiskControlHTTP412  RiskControlReason = "http_412"
	RiskControlCode412  RiskControlReason = "code_-412"
	RiskControlCode1200 RiskControlReason = "code_-1200"
)

func (o MatchOptions) normalized() MatchOptions {
	if o.SearchPages < 1 {
		o.SearchPages = 3
	}
	if o.TopK < 1 {
		o.TopK = 5
	}
	if o.Workers < 1 {
		o.Workers = 2
	}
	if o.SearchBudget < 1 {
		o.SearchBudget = 4
	}
	if o.SearchIdentity == "" {
		o.SearchIdentity = SearchIdentityAnonymous
	}
	return o
}

type MatchOutcome struct {
	Song           model.Song
	Selected       model.MatchResult
	HasSelection   bool
	Candidates     []model.MatchResult
	Failure        *ItemFailure
	ManualOverride bool
	NeedsReview    bool
	ReviewReason   model.ReviewReason
	SearchIdentity SearchIdentity
	SearchStatus   SearchStatus
	RemoteRequests int
	CacheHits      int
	RiskReason     RiskControlReason
}

type QueryPhase struct {
	Queries []string
}

type MatchDecision struct {
	// SelectedIndex is -1 when no candidate is selected.
	SelectedIndex int
	Continue      bool
	ReviewReason  model.ReviewReason
}

type CreateFavoriteRequest struct {
	Title   string
	Intro   string
	Private bool
}

type AddFailure struct {
	BVID   string
	Reason string
}

type AddResult struct {
	FavoriteID int64
	Succeeded  []string
	Failed     []AddFailure
}

// WriteReceipt reports the durable result of one favorite-write attempt.
type WriteReceipt struct {
	FavoriteID int64
	BVID       string
	Succeeded  bool
	Reason     string
}

type LoginUpdate struct {
	QRPayload string
	Status    string
}

type PlaylistClient interface {
	ParsePlaylist(ctx context.Context, rawURL string, policy BrowserPolicy, onBrowserFallback func()) (PlaylistResult, error)
}

type MatchClient interface {
	SearchVideos(ctx context.Context, request SearchRequest) ([]model.Video, error)
	VideoDetail(ctx context.Context, bvid string) (model.Video, error)
}

type SearchResponse struct {
	Videos        []model.Video
	CacheHit      bool
	RemoteRequest bool
}

type MatchClientWithSearchMetadata interface {
	SearchVideosWithMetadata(context.Context, SearchRequest) (SearchResponse, error)
}

type AnonymousIdentityResetter interface {
	ResetAnonymousIdentity(context.Context) error
}

type SearchRequest struct {
	Keyword     string
	Page        int
	PageSize    int
	Identity    SearchIdentity
	CachePolicy SearchCachePolicy
	CacheOnly   bool
}

type AccountClient interface {
	Login(ctx context.Context, opts LoginOptions, update func(LoginUpdate)) (Account, error)
	Logout(context.Context) error
	ListFavorites(ctx context.Context) ([]model.Favorite, error)
	CreateFavorite(ctx context.Context, request CreateFavoriteRequest) (model.Favorite, error)
	AddToFavorite(ctx context.Context, favoriteID int64, videos []model.Video) (AddResult, error)
}

// AccountClientWithWriteReceipts is implemented by account clients that can
// report each favorite write as soon as the remote request completes.
type AccountClientWithWriteReceipts interface {
	AddToFavoriteWithReceipts(ctx context.Context, favoriteID int64, videos []model.Video, receipt func(WriteReceipt)) (AddResult, error)
}

type MatchStrategy interface {
	QueryPhases(model.Song) []QueryPhase
	Rank(model.Song, []model.Video, int) []model.MatchResult
	Decide(model.Song, []model.MatchResult, bool) MatchDecision
}

// MatchStrategyResolver creates an immutable scorer for one public operation.
// Strategies that only support the standard defaults may omit this interface.
type MatchStrategyResolver interface {
	ResolveMatchStrategy(MatchMode, KeywordProfile, *MatchWeights) (MatchStrategy, error)
}

type KeywordProfileResolver interface {
	ResolveKeywordProfile(KeywordProfile) (KeywordProfileInfo, error)
}
