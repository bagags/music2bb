package cli

import (
	"reflect"
	"testing"

	music2bb "github.com/bagags/music2bb-go"
)

func TestAlignClassicalWorkSelectionsChoosesSharedCompleteVideo(t *testing.T) {
	closeVideo := music2bb.Video{BVID: "BV-close", Title: "Mozart Symphony No. 40, K. 550 [complete]", Duration: "27:05"}
	longVideo := music2bb.Video{BVID: "BV-long", Title: "Mozart Symphony No. 40, K. 550 - Full Symphony", Duration: "43:00"}
	singleVideo := music2bb.Video{BVID: "BV-first", Title: "Mozart Symphony No. 40, K. 550 - 1. Molto allegro", Duration: "08:00"}
	songs := []music2bb.Song{
		{Name: "Symphony No. 40, K. 550: I. Molto allegro", Duration: "08:00"},
		{Name: "Symphony No. 40, K. 550: II. Andante", Duration: "08:00"},
		{Name: "Symphony No. 40, K. 550: III. Menuetto", Duration: "05:00"},
		{Name: "Symphony No. 40, K. 550: IV. Allegro assai", Duration: "06:00"},
	}
	outcomes := make([]music2bb.MatchResult, len(songs))
	for index, song := range songs {
		close := alignmentCandidate(song, closeVideo, 57, 70)
		long := alignmentCandidate(song, longVideo, 60, 80)
		single := alignmentCandidate(song, singleVideo, 65, 90)
		selected := single
		candidates := []music2bb.MatchResult{single}
		if index == 0 || index == 3 {
			candidates = append(candidates, close)
		}
		if index == 3 {
			selected = long
			candidates = append(candidates, long)
		}
		outcomes[index] = alignmentOutcome(song, selected, candidates)
	}

	changed := alignClassicalWorkSelections(outcomes, music2bb.MatchModeClassical, music2bb.KeywordProfileDefault)
	if !reflect.DeepEqual(changed, []int{0, 1, 2, 3}) {
		t.Fatalf("changed indexes = %#v", changed)
	}
	for index, outcome := range outcomes {
		if outcome.Video == nil || outcome.Video.BVID != "BV-close" || outcome.NeedsReview || outcome.ManualOverride {
			t.Fatalf("outcome %d = %#v", index, outcome)
		}
	}
}

func TestAlignClassicalWorkSelectionsPreservesManualMember(t *testing.T) {
	video := music2bb.Video{BVID: "BV-complete", Title: "Mozart Symphony No. 35, K. 385 [complete]", Duration: "20:00"}
	manualVideo := music2bb.Video{BVID: "BV-manual", Title: "Chosen manually"}
	songs := []music2bb.Song{
		{Name: "Symphony No. 35, K. 385: I. Allegro"},
		{Name: "Symphony No. 35, K. 385: II. Andante"},
		{Name: "Symphony No. 35, K. 385: III. Menuetto"},
	}
	outcomes := make([]music2bb.MatchResult, len(songs))
	for index, song := range songs {
		candidate := alignmentCandidate(song, video, 55, 60)
		outcomes[index] = alignmentOutcome(song, candidate, []music2bb.MatchResult{candidate})
	}
	outcomes[1].Video = &manualVideo
	outcomes[1].ManualOverride = true

	alignClassicalWorkSelections(outcomes, music2bb.MatchModeClassical, music2bb.KeywordProfileDefault)
	if outcomes[1].Video.BVID != "BV-manual" || !outcomes[1].ManualOverride {
		t.Fatalf("manual outcome was overwritten: %#v", outcomes[1])
	}
}

func TestAlignClassicalWorkSelectionsPreservesExistingAgreement(t *testing.T) {
	currentVideo := music2bb.Video{BVID: "BV-current", Title: "Mozart Symphony No. 39, K. 543 [complete]", Duration: "28:00"}
	alternativeVideo := music2bb.Video{BVID: "BV-alternative", Title: "Mozart Symphony No. 39, K. 543 [complete]", Duration: "27:00"}
	songs := []music2bb.Song{
		{Name: "Symphony No. 39, K. 543: I. Allegro", Duration: "14:00"},
		{Name: "Symphony No. 39, K. 543: II. Andante", Duration: "13:00"},
	}
	outcomes := make([]music2bb.MatchResult, len(songs))
	for index, song := range songs {
		current := alignmentCandidate(song, currentVideo, 55, 40)
		alternative := alignmentCandidate(song, alternativeVideo, 70, 80)
		outcomes[index] = alignmentOutcome(song, current, []music2bb.MatchResult{alternative, current})
	}
	if changed := alignClassicalWorkSelections(outcomes, music2bb.MatchModeClassical, music2bb.KeywordProfileDefault); len(changed) != 0 {
		t.Fatalf("already aligned work changed indexes %#v", changed)
	}
	for _, outcome := range outcomes {
		if outcome.Video.BVID != "BV-current" {
			t.Fatalf("existing agreement was replaced: %#v", outcome.Video)
		}
	}
}

func alignmentCandidate(song music2bb.Song, video music2bb.Video, score, popularity float64) music2bb.MatchResult {
	copy := video
	return music2bb.MatchResult{
		Song: song, Video: &copy, Score: score, TitleScore: 100,
		PopularityScore: popularity, Matched: true,
	}
}

func alignmentOutcome(song music2bb.Song, selected music2bb.MatchResult, candidates []music2bb.MatchResult) music2bb.MatchResult {
	selected.Song = song
	selected.HasSelection = true
	selected.NeedsReview = false
	selected.SearchStatus = music2bb.SearchStatusCompleted
	selected.Candidates = candidates
	return selected
}
