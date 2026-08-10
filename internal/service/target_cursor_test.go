package service

import (
	"context"
	"testing"

	"github.com/bagags/music2bb-go/internal/model"
)

type cursorTarget struct {
	fakeTarget
	cursors []string
}

func (t *cursorTarget) ResolveTargetStrategy(MatchMode, KeywordProfile, *MatchWeights) (TargetMatchStrategy, error) {
	return t, nil
}

func (t *cursorTarget) Search(_ context.Context, request SearchRequest) (TargetSearchResponse, error) {
	t.cursors = append(t.cursors, request.Cursor)
	next := map[string]string{"": "token-2", "token-2": "token-3"}[request.Cursor]
	return TargetSearchResponse{Items: []TargetItem{{ID: "item-" + request.Cursor, Title: "candidate"}}, NextCursor: next, RemoteRequest: true}, nil
}
func (t *cursorTarget) Decide(_ model.Song, ranked []TargetMatchResult, final bool) MatchDecision {
	if !final {
		return MatchDecision{SelectedIndex: -1, Continue: true, ReviewReason: model.ReviewAmbiguous}
	}
	if len(ranked) == 0 {
		return MatchDecision{SelectedIndex: -1, ReviewReason: model.ReviewNoCandidates}
	}
	return MatchDecision{SelectedIndex: 0}
}

func TestTargetMatchPassesOpaqueCursorsWithoutInterpretingThem(t *testing.T) {
	target := &cursorTarget{fakeTarget: fakeTarget{platform: TargetYouTube}}
	engine, err := New(Dependencies{Playlist: fakePlaylist{}, Targets: []TargetRegistration{{Platform: TargetYouTube, Search: target, Strategy: target, Identities: []SearchIdentity{SearchIdentityPublic}}}})
	if err != nil {
		t.Fatal(err)
	}
	outcomes, err := engine.TargetMatch(context.Background(), TargetYouTube, []model.Song{{Name: "song"}}, MatchOptions{Workers: 1, SearchPages: 5, SearchBudget: 5}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"", "token-2", "token-3"}
	if len(target.cursors) != len(want) {
		t.Fatalf("cursors = %#v", target.cursors)
	}
	for index := range want {
		if target.cursors[index] != want[index] {
			t.Fatalf("cursors = %#v", target.cursors)
		}
	}
	if outcomes[0].SearchIdentity != SearchIdentityPublic || outcomes[0].RemoteRequests != 3 || !outcomes[0].HasSelection {
		t.Fatalf("outcome = %#v", outcomes[0])
	}
}

func TestPartialTargetReportsCapabilitiesAndUnsupportedOperations(t *testing.T) {
	target := &fakeTarget{platform: TargetYouTube, items: []TargetItem{{ID: "id"}}}
	engine, err := New(Dependencies{Playlist: fakePlaylist{}, Targets: []TargetRegistration{{Platform: TargetYouTube, Search: target, Strategy: target, Identities: []SearchIdentity{SearchIdentityPublic}}}})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := engine.TargetCapabilities(TargetYouTube)
	if !capabilities.Search || !capabilities.Strategy || capabilities.Login || capabilities.Collections || capabilities.Write || len(capabilities.Identities) != 1 {
		t.Fatalf("capabilities = %#v", capabilities)
	}
	if _, err := engine.TargetLogin(context.Background(), TargetYouTube, LoginOptions{}, nil); CategoryOf(err) != ErrorUnsupported {
		t.Fatalf("login error = %v", err)
	}
	if _, err := engine.TargetListCollections(context.Background(), TargetYouTube); CategoryOf(err) != ErrorUnsupported {
		t.Fatalf("collections error = %v", err)
	}
}
