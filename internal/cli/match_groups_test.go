package cli

import (
	"reflect"
	"testing"

	music2bb "github.com/bagags/music2bb-go"
)

func TestBuildMatchReviewUnitsGroupsExactClassicalVideosInPlaylistOrder(t *testing.T) {
	shared := music2bb.Video{BVID: "BV-shared", Title: "Complete work"}
	other := music2bb.Video{BVID: "BV-other", Title: "Other"}
	outcomes := []music2bb.MatchResult{
		classicalGroupOutcome("movement one", shared, 100, 55),
		classicalGroupOutcome("other", other, 100, 55),
		classicalGroupOutcome("movement two", shared, 100, 60),
	}

	units := buildMatchReviewUnits(outcomes, music2bb.MatchProfileClassical)
	if len(units) != 2 || !reflect.DeepEqual(units[0].Members, []int{0, 2}) || !reflect.DeepEqual(units[1].Members, []int{1}) {
		t.Fatalf("review units = %#v", units)
	}
}

func TestBuildMatchReviewUnitsKeepsUnsafeAndManualResultsSeparate(t *testing.T) {
	shared := music2bb.Video{BVID: "BV-shared", Title: "Complete work"}
	tests := []struct {
		name     string
		profile  music2bb.MatchProfile
		mutate   func(*music2bb.MatchResult)
		wantUnit int
	}{
		{name: "standard profile", profile: music2bb.MatchProfileStandard, wantUnit: 2},
		{name: "non exact title", profile: music2bb.MatchProfileClassical, mutate: func(outcome *music2bb.MatchResult) { outcome.TitleScore = 99 }, wantUnit: 2},
		{name: "weak total", profile: music2bb.MatchProfileClassical, mutate: func(outcome *music2bb.MatchResult) { outcome.Score = 44.9 }, wantUnit: 2},
		{name: "manual override", profile: music2bb.MatchProfileClassical, mutate: func(outcome *music2bb.MatchResult) { outcome.ManualOverride = true }, wantUnit: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcomes := []music2bb.MatchResult{
				classicalGroupOutcome("one", shared, 100, 55),
				classicalGroupOutcome("two", shared, 100, 55),
			}
			if tt.mutate != nil {
				tt.mutate(&outcomes[1])
			}
			units := buildMatchReviewUnits(outcomes, tt.profile)
			if len(units) != tt.wantUnit {
				t.Fatalf("review units = %#v", units)
			}
		})
	}
}

func TestSelectedOutcomeCountsSeparatesTracksAndVideos(t *testing.T) {
	shared := music2bb.Video{BVID: "BV-shared"}
	other := music2bb.Video{BVID: "BV-other"}
	outcomes := []music2bb.MatchResult{
		{HasSelection: true, Video: &shared},
		{HasSelection: true, Video: &shared},
		{HasSelection: true, Video: &other},
		{},
	}
	if tracks, videos := selectedOutcomeCounts(outcomes); tracks != 3 || videos != 2 {
		t.Fatalf("counts = %d tracks, %d videos", tracks, videos)
	}
}

func classicalGroupOutcome(name string, video music2bb.Video, titleScore, score float64) music2bb.MatchResult {
	selected := video
	candidateVideo := video
	candidate := music2bb.MatchResult{Video: &candidateVideo, TitleScore: titleScore, KeywordScore: titleScore, Score: score}
	return music2bb.MatchResult{
		Song: music2bb.Song{Name: name}, Video: &selected, HasSelection: true, Matched: true,
		TitleScore: titleScore, KeywordScore: titleScore, Score: score,
		SearchStatus: music2bb.SearchStatusCompleted, Candidates: []music2bb.MatchResult{candidate},
	}
}
