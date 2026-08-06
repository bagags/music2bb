package cli

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	catalogue "github.com/bagags/classical-catalogue-id-parser"
	music2bb "github.com/bagags/music2bb-go"
)

var alignmentMovementCuePattern = regexp.MustCompile(`(?i)(?:^|[:;,/\(\[\-–—])\s*(?:[ivxlcdm]+|[1-9][0-9]?)\s*[\.、:\)\]]|\b(?:movement|movt|mvt)\.?\s*(?:[ivxlcdm]+|[1-9][0-9]?)\b|第\s*(?:[一二三四五六七八九十百]+|[1-9][0-9]?)\s*乐章`)

var alignmentCompleteMarkers = []string{
	"complete", "complete recording", "full symphony", "full recording", "entire",
	"完整版", "全曲", "全乐章", "完整演奏",
}

type workConsensusCandidate struct {
	representative music2bb.MatchResult
	byMember       map[int]music2bb.MatchResult
	scoreSum       float64
	popularitySum  float64
	selectedCount  int
	durationFit    float64
	durationKnown  bool
}

func (c *workConsensusCandidate) support() int { return len(c.byMember) }

// alignClassicalWorkSelections replaces independent per-movement choices with
// one well-supported whole-work video. It never overrides manual decisions.
// Returned indexes identify outcomes whose persisted value must be refreshed.
func alignClassicalWorkSelections(outcomes []music2bb.MatchResult, profile music2bb.MatchProfile) []int {
	if profile != music2bb.MatchProfileClassical || len(outcomes) < 2 {
		return nil
	}
	groups := make(map[string][]int)
	for index, outcome := range outcomes {
		if outcome.ManualOverride || outcome.Failure != nil || len(outcome.Candidates) == 0 {
			continue
		}
		key, ok := classicalWorkKey(outcome.Song.Name)
		if !ok {
			continue
		}
		groups[key] = append(groups[key], index)
	}

	changed := make([]int, 0)
	for workKey, members := range groups {
		if len(members) < 2 {
			continue
		}
		if workSelectionsAlreadyAligned(outcomes, members) {
			continue
		}
		candidate, ok := chooseWorkConsensus(outcomes, workKey, members)
		if !ok {
			continue
		}
		for _, member := range members {
			selected := candidate.representative
			if local, ok := candidate.byMember[member]; ok {
				selected = local
			}
			outcome := outcomes[member]
			if outcome.HasSelection && outcome.Video != nil && outcome.Video.BVID == selected.Video.BVID && !outcome.NeedsReview {
				continue
			}
			outcomes[member] = alignedOutcome(outcome, selected)
			changed = append(changed, member)
		}
	}
	sort.Ints(changed)
	return changed
}

func workSelectionsAlreadyAligned(outcomes []music2bb.MatchResult, members []int) bool {
	bvid := ""
	for _, member := range members {
		outcome := outcomes[member]
		if !outcome.HasSelection || outcome.Video == nil || outcome.NeedsReview || strings.TrimSpace(outcome.Video.BVID) == "" {
			return false
		}
		if bvid == "" {
			bvid = outcome.Video.BVID
			continue
		}
		if outcome.Video.BVID != bvid {
			return false
		}
	}
	return bvid != ""
}

func chooseWorkConsensus(outcomes []music2bb.MatchResult, workKey string, members []int) (*workConsensusCandidate, bool) {
	totalDuration, durationKnown := workDuration(outcomes, members)
	candidates := make(map[string]*workConsensusCandidate)
	for _, member := range members {
		outcome := outcomes[member]
		memberCandidates := append([]music2bb.MatchResult(nil), outcome.Candidates...)
		if outcome.HasSelection && outcome.Video != nil {
			memberCandidates = append(memberCandidates, outcome)
		}
		seen := make(map[string]struct{}, len(memberCandidates))
		for _, candidate := range memberCandidates {
			if !eligibleWholeWorkCandidate(candidate, workKey, totalDuration, durationKnown) {
				continue
			}
			bvid := candidate.Video.BVID
			if _, ok := seen[bvid]; ok {
				continue
			}
			seen[bvid] = struct{}{}
			entry := candidates[bvid]
			if entry == nil {
				entry = &workConsensusCandidate{representative: candidate, byMember: make(map[int]music2bb.MatchResult)}
				if durationKnown {
					if videoDuration, ok := durationSeconds(candidate.Video.Duration); ok {
						entry.durationKnown = true
						entry.durationFit = durationCloseness(totalDuration, videoDuration)
					}
				}
				candidates[bvid] = entry
			}
			entry.byMember[member] = candidate
			entry.scoreSum += candidate.Score
			entry.popularitySum += candidate.PopularityScore
			if outcome.HasSelection && outcome.Video != nil && outcome.Video.BVID == bvid {
				entry.selectedCount++
			}
		}
	}

	requiredSupport := 2
	var best *workConsensusCandidate
	for _, candidate := range candidates {
		if candidate.support() < requiredSupport {
			continue
		}
		if best == nil || betterWorkConsensus(candidate, best) {
			best = candidate
		}
	}
	return best, best != nil
}

func eligibleWholeWorkCandidate(candidate music2bb.MatchResult, workKey string, totalDuration int, durationKnown bool) bool {
	if candidate.Video == nil || strings.TrimSpace(candidate.Video.BVID) == "" || candidate.TitleScore < 100 || candidate.Score < classicalAutomaticTotal {
		return false
	}
	candidateKey, ok := classicalWorkKey(candidate.Video.Title)
	if !ok || candidateKey != workKey || !wholeWorkCandidateTitle(candidate.Video.Title) {
		return false
	}
	if !durationKnown {
		return true
	}
	videoDuration, ok := durationSeconds(candidate.Video.Duration)
	if !ok {
		return true
	}
	ratio := float64(videoDuration) / float64(totalDuration)
	return ratio >= 0.60 && ratio <= 1.75
}

func classicalWorkKey(text string) (string, bool) {
	references := catalogue.Parse(text)
	if len(references) == 0 {
		return "", false
	}
	keys := make([]string, 0, len(references))
	seen := make(map[string]struct{}, len(references))
	for _, reference := range references {
		key := reference.Symbol + "\x00" + reference.Marker + "\x00" + reference.Identifier
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return strings.Join(keys, "\x01"), true
}

func wholeWorkCandidateTitle(title string) bool {
	lower := strings.ToLower(title)
	for _, marker := range alignmentCompleteMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	matches := catalogue.ParseMatches(title)
	if len(matches) == 0 {
		return false
	}
	movementCues := alignmentMovementCuePattern.FindAllStringIndex(title[matches[0].End:], -1)
	return len(movementCues) != 1
}

func betterWorkConsensus(left, right *workConsensusCandidate) bool {
	if left.support() != right.support() {
		return left.support() > right.support()
	}
	if left.durationKnown != right.durationKnown {
		return left.durationKnown
	}
	if left.durationKnown && math.Abs(left.durationFit-right.durationFit) > 1e-9 {
		return left.durationFit > right.durationFit
	}
	leftAverage := left.scoreSum / float64(left.support())
	rightAverage := right.scoreSum / float64(right.support())
	if math.Abs(leftAverage-rightAverage) > 1e-9 {
		return leftAverage > rightAverage
	}
	if left.selectedCount != right.selectedCount {
		return left.selectedCount > right.selectedCount
	}
	leftPopularity := left.popularitySum / float64(left.support())
	rightPopularity := right.popularitySum / float64(right.support())
	if math.Abs(leftPopularity-rightPopularity) > 1e-9 {
		return leftPopularity > rightPopularity
	}
	return left.representative.Video.BVID < right.representative.Video.BVID
}

func alignedOutcome(outcome, selected music2bb.MatchResult) music2bb.MatchResult {
	video := *selected.Video
	video.Tags = append([]string(nil), selected.Video.Tags...)
	outcome.Video = &video
	outcome.Score = selected.Score
	outcome.TitleScore = selected.TitleScore
	outcome.KeywordScore = selected.TitleScore
	outcome.ArtistScore = selected.ArtistScore
	outcome.QualityScore = selected.QualityScore
	outcome.OfficialScore = selected.OfficialScore
	outcome.PopularityScore = selected.PopularityScore
	outcome.UploaderScore = selected.UploaderScore
	outcome.Matched = true
	outcome.HasSelection = true
	outcome.ManualOverride = false
	outcome.NeedsReview = false
	outcome.ReviewReason = music2bb.ReviewNone
	outcome.SearchStatus = music2bb.SearchStatusCompleted
	outcome.RiskReason = ""
	outcome.Candidates = ensureSelectedCandidate(outcome.Candidates, selected, outcome.Song)
	return outcome
}

func ensureSelectedCandidate(candidates []music2bb.MatchResult, selected music2bb.MatchResult, song music2bb.Song) []music2bb.MatchResult {
	for _, candidate := range candidates {
		if candidate.Video != nil && candidate.Video.BVID == selected.Video.BVID {
			return candidates
		}
	}
	selected.Song = song
	selected.Candidates = nil
	selected.HasSelection = false
	selected.NeedsReview = false
	selected.ManualOverride = false
	if len(candidates) == 0 {
		return []music2bb.MatchResult{selected}
	}
	result := make([]music2bb.MatchResult, 0, len(candidates))
	result = append(result, selected)
	result = append(result, candidates[:len(candidates)-1]...)
	return result
}

func workDuration(outcomes []music2bb.MatchResult, members []int) (int, bool) {
	total := 0
	for _, member := range members {
		duration, ok := durationSeconds(outcomes[member].Song.Duration)
		if !ok {
			return 0, false
		}
		total += duration
	}
	return total, total > 0
}

func durationSeconds(value string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	total := 0
	for _, part := range parts {
		number, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || number < 0 || number >= 60 {
			return 0, false
		}
		total = total*60 + number
	}
	return total, total > 0
}

func durationCloseness(source, candidate int) float64 {
	if source <= 0 || candidate <= 0 {
		return 0
	}
	return math.Max(0, 1-math.Abs(float64(candidate-source))/float64(source))
}
