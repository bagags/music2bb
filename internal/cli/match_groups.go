package cli

import (
	"strings"

	music2bb "github.com/bagags/music2bb-go"
)

const classicalAutomaticTotal = 45.0

// matchReviewUnit is a presentation-only projection. Outcomes remain
// independently addressable and persistable by source song.
type matchReviewUnit struct {
	Members []int
	BVID    string
}

func (u matchReviewUnit) grouped() bool { return len(u.Members) > 1 }

func buildMatchReviewUnits(outcomes []music2bb.MatchResult, mode music2bb.MatchMode, _ music2bb.KeywordProfile) []matchReviewUnit {
	if len(outcomes) == 0 {
		return nil
	}
	if mode != music2bb.MatchModeClassical {
		return singletonReviewUnits(len(outcomes))
	}

	eligible := make(map[string][]int)
	for index, outcome := range outcomes {
		if !eligibleClassicalGroupMember(outcome) {
			continue
		}
		eligible[outcome.Video.BVID] = append(eligible[outcome.Video.BVID], index)
	}
	groupedByIndex := make(map[int][]int)
	for _, members := range eligible {
		if len(members) < 2 {
			continue
		}
		groupedByIndex[members[0]] = members
	}

	units := make([]matchReviewUnit, 0, len(outcomes))
	consumed := make(map[int]struct{})
	for index := range outcomes {
		if _, ok := consumed[index]; ok {
			continue
		}
		members, grouped := groupedByIndex[index]
		if !grouped {
			units = append(units, matchReviewUnit{Members: []int{index}})
			continue
		}
		for _, member := range members {
			consumed[member] = struct{}{}
		}
		units = append(units, matchReviewUnit{
			Members: append([]int(nil), members...),
			BVID:    outcomes[index].Video.BVID,
		})
	}
	return units
}

func singletonReviewUnits(count int) []matchReviewUnit {
	units := make([]matchReviewUnit, count)
	for index := range units {
		units[index].Members = []int{index}
	}
	return units
}

func eligibleClassicalGroupMember(outcome music2bb.MatchResult) bool {
	return outcome.HasSelection && outcome.Video != nil && !outcome.NeedsReview && !outcome.ManualOverride &&
		strings.TrimSpace(outcome.Video.BVID) != "" && outcome.TitleScore >= 100 && outcome.Score >= classicalAutomaticTotal
}

func selectedOutcomeCounts(outcomes []music2bb.MatchResult) (tracks, uniqueVideos int) {
	seen := make(map[string]struct{}, len(outcomes))
	for _, outcome := range outcomes {
		if !outcome.HasSelection || outcome.Video == nil {
			continue
		}
		tracks++
		bvid := strings.TrimSpace(outcome.Video.BVID)
		if bvid == "" {
			continue
		}
		if _, ok := seen[bvid]; ok {
			continue
		}
		seen[bvid] = struct{}{}
		uniqueVideos++
	}
	return tracks, uniqueVideos
}

func outcomeReviewText(outcome music2bb.MatchResult) string {
	reason := reviewReasonText(outcome.ReviewReason)
	if outcome.SearchStatus == music2bb.SearchStatusBudgetExhausted && outcome.ReviewReason != music2bb.ReviewBudgetExhausted {
		return reason + "；搜索预算已用尽"
	}
	return reason
}
