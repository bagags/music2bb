package matcher

import (
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bagags/music2bb-go/internal/model"
	"github.com/bagags/music2bb-go/internal/service"
)

const emptyProfile = "version = 1\nwhitelist = []\nblacklist = []\nregex = []\n"

func testMatcher(t *testing.T, raw string, mode service.MatchMode, weights *service.MatchWeights) *Matcher {
	t.Helper()
	base := New(Options{LoadProfile: func(string) (string, error) { return raw, nil }})
	strategy, err := base.ResolveMatchStrategy(mode, service.KeywordProfileDefault, weights)
	if err != nil {
		t.Fatal(err)
	}
	return strategy.(*Matcher)
}

func TestModeWeightsAndValidation(t *testing.T) {
	t.Parallel()
	standard := testMatcher(t, emptyProfile, service.MatchModeStandard, nil).Weights()
	classical := testMatcher(t, emptyProfile, service.MatchModeClassical, nil).Weights()
	if standard != (service.MatchWeights{Title: .4, Artist: .25, Preference: .2, Popularity: .1, Uploader: .05}) {
		t.Fatalf("standard = %#v", standard)
	}
	if classical != (service.MatchWeights{Title: .55, Artist: .1, Preference: .2, Popularity: .1, Uploader: .05}) {
		t.Fatalf("classical = %#v", classical)
	}
	custom := service.MatchWeights{Title: 2, Preference: 2}
	if got := testMatcher(t, emptyProfile, service.MatchModeStandard, &custom).Weights(); got.Title != .5 || got.Preference != .5 {
		t.Fatalf("custom = %#v", got)
	}
	for _, weights := range []service.MatchWeights{{}, {Title: -1}, {Title: math.NaN()}, {Title: math.Inf(1)}} {
		base := New(Options{})
		if _, err := base.ResolveMatchStrategy(service.MatchModeStandard, service.KeywordProfileDefault, &weights); err == nil {
			t.Fatalf("accepted %#v", weights)
		}
	}
	if _, err := New(Options{}).ResolveMatchStrategy(service.MatchMode("romantic"), service.KeywordProfileDefault, nil); err == nil {
		t.Fatal("accepted unknown mode")
	}
}

func TestLiteralRegexGateAndBlacklistPriority(t *testing.T) {
	t.Parallel()
	raw := `
version = 1
whitelist = ["Music", "音"]
blacklist = ["cover", "翻"]
[[regex]]
pattern = '(?i)official\s+audio'
action = "whitelist"
[[regex]]
pattern = '合集|排行榜'
action = "blacklist"
`
	m := testMatcher(t, raw, service.MatchModeStandard, nil)
	song := model.Song{Name: "Song"}
	videos := []model.Video{
		{BVID: "allowed-literal", Title: "Song MUSIC"},
		{BVID: "allowed-single", Title: "Song 音 track"},
		{BVID: "single-no-boundary", Title: "Song 音乐"},
		{BVID: "allowed-regex", Description: "OFFICIAL audio"},
		{BVID: "black-wins", Title: "Song Music cover"},
		{BVID: "black-regex", Title: "Song Music 合集"},
		{BVID: "single-black", Tags: []string{"翻"}},
		{BVID: "single-black-no-boundary", Title: "Song Music 翻唱"},
	}
	results := m.Match(song, videos, len(videos))
	got := make(map[string]bool)
	for _, result := range results {
		got[result.Video.BVID] = true
	}
	for _, want := range []string{"allowed-literal", "allowed-single", "allowed-regex", "single-black-no-boundary"} {
		if !got[want] {
			t.Errorf("missing %s: %#v", want, got)
		}
	}
	for _, rejected := range []string{"single-no-boundary", "black-wins", "black-regex", "single-black"} {
		if got[rejected] {
			t.Errorf("accepted %s", rejected)
		}
	}
}

func TestContainsLiteralUsesUnicodeCaseFolding(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		text    string
		literal string
		want    bool
	}{
		{name: "final sigma", text: "track ς version", literal: "Σ", want: true},
		{name: "multi rune", text: "track ος version", literal: "ΟΣ", want: true},
		{name: "single rune left boundary", text: "aς version", literal: "Σ", want: false},
		{name: "single rune right boundary", text: "track ςa", literal: "Σ", want: false},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := containsLiteral(test.text, test.literal); got != test.want {
				t.Fatalf("containsLiteral(%q, %q) = %v, want %v", test.text, test.literal, got, test.want)
			}
		})
	}
}

func TestUnicodeCaseFoldingAppliesToAllLiteralActions(t *testing.T) {
	t.Parallel()
	raw := `
version = 1
whitelist = ["Σ"]
blacklist = ["S"]
regex = []
[boost]
"Σ" = 30
[penalty]
"K" = 10
`
	m := testMatcher(t, raw, service.MatchModeStandard, nil)
	allowed := model.Video{Title: "Song ς K"}
	if m.IsBlocked(allowed) {
		t.Fatal("case-folded blacklist matched inside a word")
	}
	if results := m.Match(model.Song{Name: "Song"}, []model.Video{allowed}, 1); len(results) != 1 {
		t.Fatal("case-folded whitelist did not admit the candidate")
	}
	if got := m.ComputePreferenceScore(allowed); got != 20 {
		t.Fatalf("case-folded boost and penalty score = %v, want 20", got)
	}
	if !m.IsBlocked(model.Video{Title: "Song ſ"}) {
		t.Fatal("case-folded blacklist did not reject the candidate")
	}
}

func TestEmptyWhitelistDisablesGate(t *testing.T) {
	t.Parallel()
	m := testMatcher(t, emptyProfile, service.MatchModeStandard, nil)
	if results := m.Match(model.Song{Name: "Song"}, []model.Video{{BVID: "x", Title: "Song"}}, 1); len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
}

func TestPreferenceNetScoreAndClamp(t *testing.T) {
	t.Parallel()
	raw := `
version = 1
whitelist = []
blacklist = []
[boost]
same = 30
official = 80
[penalty]
same = 10
live = 80
[[regex]]
pattern = '(?i)audio'
action = "boost"
weight = 25
[[regex]]
pattern = 'LIVE'
action = "penalty"
weight = 25
`
	m := testMatcher(t, raw, service.MatchModeStandard, nil)
	if got := m.ComputePreferenceScore(model.Video{Title: "same official audio audio"}); got != 100 {
		t.Fatalf("positive preference = %v", got)
	}
	if got := m.ComputePreferenceScore(model.Video{Title: "same live LIVE"}); got != -85 {
		t.Fatalf("net preference = %v", got)
	}
	if got := m.ComputePreferenceScore(model.Video{Title: "live", Description: "LIVE"}); got != -100 {
		t.Fatalf("negative clamp = %v", got)
	}
}

func TestUploaderOverrideAndVerifiedFallback(t *testing.T) {
	t.Parallel()
	raw := "version=1\nwhitelist=[]\nblacklist=[]\nregex=[]\n[uploader]\nExact=60\nVerifiedExact=25\n"
	m := testMatcher(t, raw, service.MatchModeStandard, nil)
	for _, test := range []struct {
		video model.Video
		want  float64
	}{
		{model.Video{Uploader: "Exact"}, 60},
		{model.Video{Uploader: "Exact", IsVerified: true}, 60},
		{model.Video{Uploader: "VerifiedExact", IsVerified: true}, 25},
		{model.Video{Uploader: "exact", IsVerified: true}, 40},
		{model.Video{Uploader: "Other", IsVerified: true}, 40},
		{model.Video{Uploader: "Other"}, 0},
	} {
		if got := m.ComputeUPScore(test.video); got != test.want {
			t.Errorf("ComputeUPScore(%#v) = %v, want %v", test.video, got, test.want)
		}
	}
}

func TestProfileCacheConcurrentIsolationAndFailureRetry(t *testing.T) {
	t.Parallel()
	var loads atomic.Int32
	var mu sync.Mutex
	raw := emptyProfile
	base := New(Options{LoadProfile: func(name string) (string, error) {
		loads.Add(1)
		mu.Lock()
		defer mu.Unlock()
		if name == "missing" {
			return "", errors.New("missing")
		}
		return raw, nil
	}})
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := base.ResolveMatchStrategy(service.MatchModeStandard, "default", nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if loads.Load() != 1 {
		t.Fatalf("successful profile loaded %d times", loads.Load())
	}
	mu.Lock()
	raw = "version=1\nwhitelist=[]\nblacklist=['new']\nregex=[]\n"
	mu.Unlock()
	strategy, err := base.ResolveMatchStrategy(service.MatchModeClassical, "default", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strategy.(*Matcher).IsBlocked(model.Video{Title: "new"}) {
		t.Fatal("cached snapshot changed after source mutation")
	}
	for range 2 {
		if _, err := base.ResolveMatchStrategy(service.MatchModeStandard, "missing", nil); err == nil {
			t.Fatal("missing profile succeeded")
		}
	}
	if loads.Load() != 3 {
		t.Fatalf("failures were cached, loads = %d", loads.Load())
	}

	other := New(Options{LoadProfile: func(string) (string, error) {
		return "version=1\nwhitelist=[]\nblacklist=['new']\nregex=[]\n", nil
	}})
	otherStrategy, err := other.ResolveMatchStrategy(service.MatchModeStandard, "default", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !otherStrategy.(*Matcher).IsBlocked(model.Video{Title: "new"}) {
		t.Fatal("engines did not isolate profile snapshots")
	}
}

func TestConcurrentModesAndProfilesDoNotLeak(t *testing.T) {
	t.Parallel()
	profiles := map[string]string{
		"allow-a": "version=1\nwhitelist=['alpha']\nblacklist=[]\nregex=[]\n",
		"allow-b": "version=1\nwhitelist=['beta']\nblacklist=[]\nregex=[]\n",
	}
	base := New(Options{LoadProfile: func(name string) (string, error) { return profiles[name], nil }})
	videos := []model.Video{{BVID: "a", Title: "alpha"}, {BVID: "b", Title: "beta"}}
	var group sync.WaitGroup
	for index := range 40 {
		index := index
		group.Add(1)
		go func() {
			defer group.Done()
			profile, want := service.KeywordProfile("allow-a"), "a"
			mode := service.MatchModeStandard
			if index%2 == 1 {
				profile, want, mode = "allow-b", "b", service.MatchModeClassical
			}
			strategy, err := base.ResolveMatchStrategy(mode, profile, nil)
			if err != nil {
				t.Error(err)
				return
			}
			results := strategy.(*Matcher).Match(model.Song{Name: want}, append([]model.Video(nil), videos...), 2)
			if len(results) != 1 || results[0].Video.BVID != want {
				t.Errorf("mode=%s profile=%s results=%#v", mode, profile, results)
			}
		}()
	}
	group.Wait()
}

func TestQueryOrderAndClassicalCatalogueScoring(t *testing.T) {
	t.Parallel()
	song := model.Song{Name: "Cello Suite BWV 1007: Prelude", Artist: "Bach"}
	standard := testMatcher(t, emptyProfile, service.MatchModeStandard, nil)
	classical := testMatcher(t, emptyProfile, service.MatchModeClassical, nil)
	if got := standard.QueryPhases(song); len(got) < 2 || got[0].Queries[0] != song.SearchKeywordFull() {
		t.Fatalf("standard queries = %#v", got)
	}
	if got := classical.QueryPhases(song); len(got) < 2 || got[0].Queries[0] != song.SearchKeyword() {
		t.Fatalf("classical queries = %#v", got)
	}
	video := model.Video{Title: "J.S. Bach BWV 1007 Prelude"}
	if standard.ComputeTitleScore(song, video) == 100 {
		t.Fatal("standard unexpectedly used catalogue equality")
	}
	if classical.ComputeTitleScore(song, video) != 100 {
		t.Fatal("classical did not use shared catalogue identity")
	}
}

func TestDecisionThresholdsRemainModeSpecific(t *testing.T) {
	t.Parallel()
	video := &model.Video{BVID: "top"}
	standard := testMatcher(t, emptyProfile, service.MatchModeStandard, nil)
	classical := testMatcher(t, emptyProfile, service.MatchModeClassical, nil)
	if got := standard.Decide(model.Song{}, []model.MatchResult{{Video: video, Matched: true, TitleScore: 70, ArtistScore: 100, Score: 35}}, false); got.SelectedIndex != 0 {
		t.Fatalf("standard early decision = %#v", got)
	}
	if got := classical.Decide(model.Song{}, []model.MatchResult{{Video: video, Matched: true, TitleScore: 100, Score: 44.9}}, true); got.SelectedIndex != -1 {
		t.Fatalf("classical accepted below 45: %#v", got)
	}
	if got := classical.Decide(model.Song{}, []model.MatchResult{{Video: video, Matched: true, TitleScore: 100, Score: 45}}, true); got.SelectedIndex != 0 {
		t.Fatalf("classical threshold decision = %#v", got)
	}
}
