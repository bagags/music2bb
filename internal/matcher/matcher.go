// Package matcher ranks Bilibili candidates using configurable scoring
// components. Matcher instances own immutable configuration and are safe for
// concurrent use when callers do not share mutable Video values.
package matcher

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	catalogue "github.com/bagags/classical-catalogue-id-parser"
	classicalmeta "github.com/bagags/music2bb-go/internal/classical"
	"github.com/bagags/music2bb-go/internal/config"
	"github.com/bagags/music2bb-go/internal/model"
	"github.com/bagags/music2bb-go/internal/service"
)

const (
	matchThreshold    = 20.0
	popularityMaximum = 70.0
)

// Options contains the per-engine lazy profile source.
type Options struct {
	LoadProfile func(string) (string, error)
}

type weightedLiteral struct {
	literal string
	weight  float64
}

type profileSnapshot struct {
	profile config.KeywordProfile
	boost   []weightedLiteral
	penalty []weightedLiteral
}

// Matcher is either a per-engine resolver or an immutable resolved scorer.
type Matcher struct {
	mode     service.MatchMode
	weights  service.MatchWeights
	profile  *profileSnapshot
	load     func(string) (string, error)
	cacheMu  sync.Mutex
	profiles map[string]*profileSnapshot
}

// New constructs an independent lazy profile resolver.
func New(options Options) *Matcher {
	weights, _ := normalizeWeights(standardWeights())
	loader := options.LoadProfile
	if loader == nil {
		loader = func(name string) (string, error) {
			canonical, err := config.CanonicalKeywordProfileName(name)
			if err != nil {
				return "", err
			}
			if canonical != config.DefaultKeywordProfile {
				return "", fmt.Errorf("keyword profile %q does not exist", canonical)
			}
			return config.EmbeddedDefaultKeywordProfile()
		}
	}
	return &Matcher{
		mode: service.MatchModeStandard, weights: weights, load: loader,
		profiles: make(map[string]*profileSnapshot),
	}
}

// Weights returns a copy of the active weights.
func (m *Matcher) Weights() service.MatchWeights {
	return m.weights
}

// ResolveMatchStrategy creates an immutable scorer for one match/search call.
func (m *Matcher) ResolveMatchStrategy(mode service.MatchMode, profile service.KeywordProfile, custom *service.MatchWeights) (service.MatchStrategy, error) {
	weights := standardWeights()
	switch mode {
	case service.MatchModeStandard:
	case service.MatchModeClassical:
		weights = classicalWeights()
	default:
		return nil, fmt.Errorf("unknown match mode %q", mode)
	}
	snapshot, err := m.resolveProfile(profile)
	if err != nil {
		return nil, err
	}
	if custom != nil {
		weights = *custom
	}
	normalized, err := normalizeWeights(weights)
	if err != nil {
		return nil, err
	}
	return &Matcher{
		mode: mode, weights: normalized, profile: snapshot,
	}, nil
}

// ResolveTargetStrategy exposes the same immutable scorer over neutral target
// items. The legacy video scorer remains as a compatibility wrapper.
func (m *Matcher) ResolveTargetStrategy(mode service.MatchMode, profile service.KeywordProfile, custom *service.MatchWeights) (service.TargetMatchStrategy, error) {
	resolved, err := m.ResolveMatchStrategy(mode, profile, custom)
	if err != nil {
		return nil, err
	}
	return targetMatcher{legacy: resolved}, nil
}

type targetMatcher struct{ legacy service.MatchStrategy }

func (m targetMatcher) QueryPhases(song model.Song) []service.QueryPhase {
	return m.legacy.QueryPhases(song)
}
func (m targetMatcher) Rank(song model.Song, items []service.TargetItem, total int) []service.TargetMatchResult {
	videos := make([]model.Video, len(items))
	byID := make(map[string]service.TargetItem, len(items))
	for index, item := range items {
		byID[item.ID] = item
		aid, _ := strconv.ParseInt(item.NativeID, 10, 64)
		popularity := item.FavoriteCount
		if item.Platform == service.TargetYouTube {
			popularity = item.LikeCount
		}
		videos[index] = model.Video{BVID: item.ID, AID: aid, Title: item.Title, Uploader: item.Creator, Duration: item.Duration, PlayCount: item.PlayCount, FavoriteCount: popularity, DanmakuCount: item.DanmakuCount, Description: item.Description, Tags: append([]string(nil), item.Tags...), IsVerified: item.IsVerified}
	}
	legacy := m.legacy.Rank(song, videos, total)
	result := make([]service.TargetMatchResult, len(legacy))
	for index, value := range legacy {
		converted := service.TargetMatchResult{Song: value.Song, Score: value.Score, TitleScore: value.TitleScore, ArtistScore: value.ArtistScore, PreferenceScore: value.PreferenceScore, PopularityScore: value.PopularityScore, CreatorScore: value.UploaderScore, Matched: value.Matched, ManualOverride: value.ManualOverride, ReviewReason: value.ReviewReason}
		if value.Video != nil {
			item, ok := byID[value.Video.BVID]
			if !ok {
				native := ""
				if value.Video.AID != 0 {
					native = strconv.FormatInt(value.Video.AID, 10)
				}
				item = service.TargetItem{Platform: service.TargetBilibili, ID: value.Video.BVID, NativeID: native, Title: value.Video.Title, Creator: value.Video.Uploader, Duration: value.Video.Duration, PlayCount: value.Video.PlayCount, FavoriteCount: value.Video.FavoriteCount, DanmakuCount: value.Video.DanmakuCount, Description: value.Video.Description, Tags: append([]string(nil), value.Video.Tags...), IsVerified: value.Video.IsVerified}
			}
			converted.Item = &item
		}
		result[index] = converted
	}
	return result
}
func (m targetMatcher) Decide(song model.Song, ranked []service.TargetMatchResult, final bool) service.MatchDecision {
	legacy := make([]model.MatchResult, len(ranked))
	for index, value := range ranked {
		converted := model.MatchResult{Song: value.Song, Score: value.Score, TitleScore: value.TitleScore, ArtistScore: value.ArtistScore, PreferenceScore: value.PreferenceScore, PopularityScore: value.PopularityScore, UploaderScore: value.CreatorScore, Matched: value.Matched, ManualOverride: value.ManualOverride, ReviewReason: value.ReviewReason}
		if value.Item != nil {
			aid, _ := strconv.ParseInt(value.Item.NativeID, 10, 64)
			video := model.Video{BVID: value.Item.ID, AID: aid, Title: value.Item.Title, Uploader: value.Item.Creator, Duration: value.Item.Duration, PlayCount: value.Item.PlayCount, FavoriteCount: value.Item.FavoriteCount, DanmakuCount: value.Item.DanmakuCount, Description: value.Item.Description, Tags: append([]string(nil), value.Item.Tags...), IsVerified: value.Item.IsVerified}
			converted.Video = &video
		}
		legacy[index] = converted
	}
	return m.legacy.Decide(song, legacy, final)
}

// ResolveKeywordProfile validates, compiles, and caches one immutable profile.
func (m *Matcher) ResolveKeywordProfile(profile service.KeywordProfile) (service.KeywordProfileInfo, error) {
	snapshot, err := m.resolveProfile(profile)
	if err != nil {
		return service.KeywordProfileInfo{}, err
	}
	return service.KeywordProfileInfo{Name: service.KeywordProfile(snapshot.profile.Name), SHA256: snapshot.profile.SHA256}, nil
}

func (m *Matcher) resolveProfile(profile service.KeywordProfile) (*profileSnapshot, error) {
	canonical, err := config.CanonicalKeywordProfileName(string(profile))
	if err != nil {
		return nil, err
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if snapshot := m.profiles[canonical]; snapshot != nil {
		return snapshot, nil
	}
	raw, err := m.load(canonical)
	if err != nil {
		return nil, err
	}
	parsed, err := config.ParseKeywordProfile(canonical, raw)
	if err != nil {
		return nil, err
	}
	snapshot := &profileSnapshot{profile: parsed, boost: sortedWeightedLiterals(parsed.Boost), penalty: sortedWeightedLiterals(parsed.Penalty)}
	m.profiles[canonical] = snapshot
	return snapshot, nil
}

func sortedWeightedLiterals(values map[string]float64) []weightedLiteral {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]weightedLiteral, 0, len(keys))
	for _, key := range keys {
		result = append(result, weightedLiteral{literal: key, weight: values[key]})
	}
	return result
}

func standardWeights() service.MatchWeights {
	return service.MatchWeights{Title: 40, Artist: 25, Preference: 20, Popularity: 10, Uploader: 5}
}

func classicalWeights() service.MatchWeights {
	return service.MatchWeights{Title: 55, Artist: 10, Preference: 20, Popularity: 10, Uploader: 5}
}

func normalizeWeights(weights service.MatchWeights) (service.MatchWeights, error) {
	values := []*float64{&weights.Title, &weights.Artist, &weights.Preference, &weights.Popularity, &weights.Uploader}
	var maximum float64
	for _, value := range values {
		if math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0 {
			return service.MatchWeights{}, fmt.Errorf("match weights must be finite and non-negative")
		}
		maximum = math.Max(maximum, *value)
	}
	if maximum == 0 {
		return service.MatchWeights{}, fmt.Errorf("at least one match weight must be positive")
	}
	var sum float64
	for _, value := range values {
		*value /= maximum
		sum += *value
	}
	for _, value := range values {
		*value /= sum
	}
	return weights, nil
}

// ComputeTitleScore calculates song/title similarity on the 0-100 scale.
func (m *Matcher) ComputeTitleScore(song model.Song, video model.Video) float64 {
	if m.mode == service.MatchModeClassical && catalogue.SharedReference(song.Name, video.Title) {
		if classicalmeta.MovementCompatible(song.Name, video.Title) {
			return 100
		}
		// Keep a conflicting movement visible for manual review without allowing
		// the shared work reference to make it automatically selectable.
		return math.Min(similarityScore(song.Name, video.Title), 69)
	}
	return similarityScore(song.Name, video.Title)
}

// ComputeArtistScore returns the strongest match for any individual source
// artist credit or known alias against the candidate title and uploader.
func (m *Matcher) ComputeArtistScore(song model.Song, video model.Video) float64 {
	evidence := video.Title + " " + video.Uploader
	var best float64
	for _, artist := range song.ArtistKeywords() {
		best = math.Max(best, similarityScore(artist, evidence))
	}
	return best
}

// ComputePreferenceScore applies every matching boost and penalty once and
// clamps the resulting preference score to [-100, 100].
func (m *Matcher) ComputePreferenceScore(video model.Video) float64 {
	text := candidateText(video)
	var score float64
	for _, rule := range m.profile.boost {
		if containsLiteral(text, rule.literal) {
			score += rule.weight
		}
	}
	for _, rule := range m.profile.penalty {
		if containsLiteral(text, rule.literal) {
			score -= rule.weight
		}
	}
	for _, rule := range m.profile.profile.RegexRules {
		if !rule.Regexp.MatchString(text) {
			continue
		}
		switch rule.Action {
		case config.RuleBoost:
			score += rule.Weight
		case config.RulePenalty:
			score -= rule.Weight
		}
	}
	return math.Max(-100, math.Min(100, score))
}

// ComputePopularityScore applies logarithmic play/favorite signals and the
// strict greater-than-ten-percent favorite-rate bonus.
func (m *Matcher) ComputePopularityScore(video model.Video) float64 {
	var score float64
	if video.PlayCount > 0 {
		score += math.Min(30, math.Log10(math.Max(float64(video.PlayCount), 1))*5)
	}
	if video.FavoriteCount > 0 {
		score += math.Min(25, math.Log10(math.Max(float64(video.FavoriteCount), 1))*5)
	}
	if video.PlayCount > 0 && video.FavoriteCount > 0 {
		rate := float64(video.FavoriteCount) / float64(video.PlayCount)
		if rate > 0.1 {
			score += math.Min(15, rate*50)
		}
	}
	return normalizeComponent(score, popularityMaximum)
}

// ComputeUPScore uses an exact configured override, otherwise the verification
// fallback of 40 or 0.
func (m *Matcher) ComputeUPScore(video model.Video) float64 {
	if score, ok := m.profile.profile.Uploader[video.Uploader]; ok {
		return score
	}
	if video.IsVerified {
		return 40
	}
	return 0
}

func normalizeComponent(score, maximum float64) float64 {
	return math.Min(math.Max(score, 0), maximum) / maximum * 100
}

// IsBlocked reports whether any blacklist rule matches.
func (m *Matcher) IsBlocked(video model.Video) bool {
	return m.matchesAction(video, config.RuleBlacklist)
}

func (m *Matcher) isAllowed(video model.Video) bool {
	if m.IsBlocked(video) {
		return false
	}
	hasWhitelist := len(m.profile.profile.Whitelist) != 0
	if !hasWhitelist {
		for _, rule := range m.profile.profile.RegexRules {
			if rule.Action == config.RuleWhitelist {
				hasWhitelist = true
				break
			}
		}
	}
	return !hasWhitelist || m.matchesAction(video, config.RuleWhitelist)

}

func (m *Matcher) matchesAction(video model.Video, action config.RuleAction) bool {
	text := candidateText(video)
	literals := m.profile.profile.Blacklist
	if action == config.RuleWhitelist {
		literals = m.profile.profile.Whitelist
	}
	for _, literal := range literals {
		if containsLiteral(text, literal) {
			return true
		}
	}
	for _, rule := range m.profile.profile.RegexRules {
		if rule.Action == action && rule.Regexp.MatchString(text) {
			return true
		}
	}
	return false
}

func candidateText(video model.Video) string {
	return video.Title + " " + video.Description + " " + strings.Join(video.Tags, " ")
}

func containsLiteral(text, literal string) bool {
	literalLength := utf8.RuneCountInString(literal)
	if literalLength == 0 {
		return false
	}
	textRunes := []rune(text)
	for start := 0; start+literalLength <= len(textRunes); start++ {
		if !strings.EqualFold(string(textRunes[start:start+literalLength]), literal) {
			continue
		}
		if literalLength > 1 || isStandaloneRuneAt(textRunes, start) {
			return true
		}
	}
	return false
}

// Match scores unblocked candidates, sorts them stably by descending total,
// and retains at most topK. A candidate is valid when title score is at least
// 20, including the threshold exactly.
func (m *Matcher) Match(song model.Song, videos []model.Video, topK int) []model.MatchResult {
	if topK <= 0 || len(videos) == 0 {
		return []model.MatchResult{}
	}
	results := make([]model.MatchResult, 0, len(videos))
	for index := range videos {
		video := &videos[index]
		if !m.isAllowed(*video) {
			continue
		}
		title := m.ComputeTitleScore(song, *video)
		artist := m.ComputeArtistScore(song, *video)
		preference := m.ComputePreferenceScore(*video)
		popularity := m.ComputePopularityScore(*video)
		up := m.ComputeUPScore(*video)
		total := title*m.weights.Title +
			artist*m.weights.Artist +
			preference*m.weights.Preference +
			popularity*m.weights.Popularity +
			up*m.weights.Uploader
		results = append(results, model.MatchResult{
			Song:            song,
			Video:           video,
			Score:           total,
			TitleScore:      title,
			ArtistScore:     artist,
			PreferenceScore: preference,
			PopularityScore: popularity,
			UploaderScore:   up,
			Matched:         title >= matchThreshold,
		})
	}
	sort.SliceStable(results, func(i, j int) bool {
		return results[i].Score > results[j].Score
	})
	if topK < len(results) {
		results = results[:topK]
	}
	return results
}

// QueryPhases returns mode-aware query expansion order. The service walks
// the flattened queries page-width-first and re-scores after every response.
func (m *Matcher) QueryPhases(song model.Song) []service.QueryPhase {
	title := strings.TrimSpace(song.SearchKeyword())
	full := strings.TrimSpace(song.SearchKeywordFull())
	aliases := make([]string, 0, 3)
	for _, query := range song.AllSearchKeywords() {
		query = strings.TrimSpace(query)
		if query == "" || query == title || strings.EqualFold(query, full) || containsStringFold(aliases, query) {
			continue
		}
		aliases = append(aliases, query)
	}
	ordered := make([]string, 0, 2+len(aliases))
	if m.mode == service.MatchModeClassical {
		ordered = append(ordered, title, full)
	} else {
		ordered = append(ordered, full, title)
	}
	ordered = append(ordered, aliases...)
	phases := make([]service.QueryPhase, 0, len(ordered))
	seen := make([]string, 0, len(ordered))
	for _, query := range ordered {
		query = strings.TrimSpace(query)
		if query == "" || containsStringFold(seen, query) {
			continue
		}
		seen = append(seen, query)
		phases = append(phases, service.QueryPhase{Queries: []string{query}})
	}
	return phases
}

// Rank scores the aggregate candidates collected by the service.
func (m *Matcher) Rank(song model.Song, videos []model.Video, topK int) []model.MatchResult {
	return m.Match(song, videos, topK)
}

// Decide applies profile-specific early-selection and final thresholds.
func (m *Matcher) Decide(_ model.Song, ranked []model.MatchResult, finalPhase bool) service.MatchDecision {
	decision := service.MatchDecision{SelectedIndex: -1, Continue: !finalPhase}
	if m.mode == service.MatchModeStandard && !finalPhase {
		for index, candidate := range ranked {
			if candidate.Matched && candidate.Video != nil && candidate.ArtistScore == 100 {
				decision.SelectedIndex = index
				decision.Continue = false
				return decision
			}
		}
	}
	if m.mode == service.MatchModeClassical && meetsCandidateThreshold(ranked, 45) {
		// Keep gathering candidates during adaptive search, but do not force an
		// exact classical title into review solely because another recording has
		// a close aggregate score. At the final decision point the complete title
		// evidence is authoritative and the remaining components select the best
		// recording.
		if candidateHasMargin(ranked) || (finalPhase && effectiveTitleScore(ranked[0]) >= 100) {
			decision.SelectedIndex = 0
			decision.Continue = false
			return decision
		}
		if !finalPhase {
			decision.ReviewReason = model.ReviewAmbiguous
			return decision
		}
	}
	if !finalPhase {
		if m.mode == service.MatchModeStandard {
			decision.ReviewReason = model.ReviewArtistUnverified
		}
		return decision
	}
	if len(ranked) == 0 || ranked[0].Video == nil {
		decision.ReviewReason = model.ReviewNoCandidates
		return decision
	}
	minimumTotal := 35.0
	if m.mode == service.MatchModeClassical {
		minimumTotal = 45
	}
	if !meetsCandidateThreshold(ranked, minimumTotal) {
		decision.ReviewReason = model.ReviewWeakTitle
		return decision
	}
	if !candidateHasMargin(ranked) {
		decision.ReviewReason = model.ReviewAmbiguous
		return decision
	}
	decision.SelectedIndex = 0
	return decision
}

func meetsCandidateThreshold(ranked []model.MatchResult, minimumTotal float64) bool {
	if len(ranked) == 0 || ranked[0].Video == nil {
		return false
	}
	top := ranked[0]
	if effectiveTitleScore(top) < 70 || top.Score < minimumTotal {
		return false
	}
	return effectiveTitleScore(top) >= 70 && top.Score >= minimumTotal
}

func candidateHasMargin(ranked []model.MatchResult) bool {
	if len(ranked) == 0 {
		return false
	}
	runnerUp := 0.0
	if len(ranked) > 1 {
		runnerUp = ranked[1].Score
	}
	return ranked[0].Score-runnerUp >= 5
}

// FuzzyContains applies a sliding-window 80-percent comparison.
func FuzzyContains(text, target string) bool {
	textRunes := []rune(normalizeEvidence(text))
	targetRunes := []rune(normalizeEvidence(target))
	if len(targetRunes) == 0 {
		return false
	}
	if len(targetRunes) < 2 {
		return strings.Contains(string(textRunes), string(targetRunes))
	}
	window := len(targetRunes)
	for start := 0; start+window <= len(textRunes); start++ {
		matches := 0
		for index := range targetRunes {
			if textRunes[start+index] == targetRunes[index] {
				matches++
			}
		}
		if float64(matches)/float64(len(targetRunes)) >= 0.8 {
			return true
		}
	}
	return false
}

func similarityScore(target, evidence string) float64 {
	target = strings.TrimSpace(target)
	if target == "" {
		return 0
	}
	normalizedTarget := normalizeEvidence(target)
	normalizedEvidence := normalizeEvidence(evidence)
	if normalizedTarget != "" && strings.Contains(normalizedEvidence, normalizedTarget) {
		return 100
	}
	if FuzzyContains(evidence, target) {
		return 80
	}
	targetWords := wordSet(strings.ToLower(target))
	if len(targetWords) == 0 {
		return 0
	}
	evidenceWords := wordSet(strings.ToLower(evidence))
	return float64(overlapCount(targetWords, evidenceWords)) / float64(len(targetWords)) * 100
}

func effectiveTitleScore(result model.MatchResult) float64 {
	return result.TitleScore
}

func wordSet(value string) map[string]struct{} {
	words := make(map[string]struct{})
	var word strings.Builder
	flush := func() {
		if word.Len() > 0 {
			words[word.String()] = struct{}{}
			word.Reset()
		}
	}
	for _, r := range value {
		if isWordRune(r) {
			word.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return words
}

func overlapCount(left, right map[string]struct{}) int {
	count := 0
	for word := range left {
		if _, ok := right[word]; ok {
			count++
		}
	}
	return count
}

func isStandaloneRuneAt(runes []rune, index int) bool {
	leftBoundary := index == 0 || !isWordRune(runes[index-1])
	rightBoundary := index == len(runes)-1 || !isWordRune(runes[index+1])
	return leftBoundary && rightBoundary
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

func containsStringFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(value, target) {
			return true
		}
	}
	return false
}

func normalizeEvidence(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, value)
}

var _ service.MatchStrategy = (*Matcher)(nil)
var _ service.MatchStrategyResolver = (*Matcher)(nil)
