package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	music2bb "github.com/bagags/music2bb-go"
)

func TestPlaylistIDIgnoresTrackingAndUsesProviderIdentity(t *testing.T) {
	a := PlaylistID("https://m.kugou.com/share/zlist.html?specialid=42&utm_source=x")
	b := PlaylistID("https://www.kugou.com/anything?specialid=42")
	if a != b {
		t.Fatalf("provider IDs differ: %s %s", a, b)
	}
}

func TestStoreFingerprintInvalidatesOnlyAutomaticOutcomes(t *testing.T) {
	dir := t.TempDir()
	song := music2bb.Song{Name: "Song", Artist: "Artist"}
	video := music2bb.Video{BVID: "BV1"}
	outcome := music2bb.MatchResult{Song: song, Video: &video, HasSelection: true, SearchStatus: music2bb.SearchStatusCompleted}
	first := New(dir, "https://example.com/list")
	first.SetMatchFingerprint(music2bb.TargetBilibili, music2bb.MatchModeStandard, "default", "one")
	if err := first.SaveOutcome(outcome); err != nil {
		t.Fatal(err)
	}
	if err := first.SaveWriteReceipt(music2bb.WriteReceipt{FavoriteID: 7, BVID: "BV1", Succeeded: true}); err != nil {
		t.Fatal(err)
	}
	if err := first.Compact(); err != nil {
		t.Fatal(err)
	}

	second := New(dir, "https://example.com/list")
	second.SetMatchFingerprint(music2bb.TargetBilibili, music2bb.MatchModeClassical, "default", "two")
	restored, err := second.Restore([]music2bb.Song{song}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != 0 {
		t.Fatalf("stale automatic outcome restored: %#v", restored)
	}
	writes, err := second.SuccessfulWrites(7)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := writes["BV1"]; !ok {
		t.Fatal("fingerprint change discarded successful write receipt")
	}
}

func TestStoreFreshPreservesSuccessfulWrites(t *testing.T) {
	dir := t.TempDir()
	store := New(dir, "https://example.com/list")
	store.SetMatchFingerprint(music2bb.TargetBilibili, music2bb.MatchModeStandard, "default", "one")
	if err := store.SaveWriteReceipt(music2bb.WriteReceipt{FavoriteID: 9, BVID: "BV9", Succeeded: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Restore(nil, true); err != nil {
		t.Fatal(err)
	}
	writes, err := store.SuccessfulWrites(9)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := writes["BV9"]; !ok {
		t.Fatal("fresh reset discarded successful write receipt")
	}
}

func TestStoreRemovesExpiredDecisionWhenSavingReplacement(t *testing.T) {
	dir := t.TempDir()
	song := music2bb.Song{Name: "Song"}
	video := music2bb.Video{BVID: "BV1"}
	outcome := music2bb.MatchResult{Song: song, Video: &video, HasSelection: true, SearchStatus: music2bb.SearchStatusCompleted}
	store := New(dir, "https://example.com/list")
	store.now = func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	if err := store.SaveDecision(outcome, false); err != nil {
		t.Fatal(err)
	}
	decisionPath := store.decisionPath(song.StableSourceID())
	store.now = func() time.Time { return time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC) }
	if err := store.SaveOutcome(outcome); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(decisionPath); !os.IsNotExist(err) {
		t.Fatalf("expired decision still exists: %v", err)
	}
}

func TestLegacySnapshotAndJournalMigrateToV2(t *testing.T) {
	root := t.TempDir()
	rawURL := "https://example.com/legacy"
	store := New(root, rawURL)
	song := music2bb.Song{Name: "Song", SourceID: "source:song"}
	video := music2bb.Video{BVID: "BV1", AID: 11}
	now := time.Now().UTC()
	legacy := checkpoint{Version: 1, PlaylistID: store.playlistID, SourceURL: rawURL, Songs: map[string]checkpointSong{}, Writes: map[string]writeReceipt{}}
	if err := writeJSON(store.legacyCheckpointPath, legacy); err != nil {
		t.Fatal(err)
	}
	manualOutcome := music2bb.MatchResult{Song: song, Video: &video, HasSelection: true, SearchStatus: music2bb.SearchStatusCompleted}
	if err := appendJournal(store.legacyJournalPath, "song", checkpointSong{SourceID: song.SourceID, Outcome: manualOutcome, ManualDecision: true, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := appendJournal(store.legacyJournalPath, "write", writeDelta{FavoriteID: 9, BVID: video.BVID, Succeeded: true, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	legacyDecision := decision{Version: 1, SourceID: song.SourceID, Kind: "select", Video: &video, UpdatedAt: now}
	legacyDecisionPath := filepath.Join(store.legacyDecisionsDir, filepath.Base(store.decisionPath(song.SourceID)))
	if err := writeJSON(legacyDecisionPath, legacyDecision); err != nil {
		t.Fatal(err)
	}

	restored, err := store.Restore([]music2bb.Song{song}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := restored[song.SourceID]; got.Video == nil || got.Video.BVID != video.BVID || !got.ManualOverride {
		t.Fatalf("restored = %#v", got)
	}
	writes, err := store.SuccessfulWrites(9)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := writes[video.BVID]; !ok {
		t.Fatalf("writes = %#v", writes)
	}
	for _, legacyPath := range []string{store.legacyCheckpointPath, store.legacyJournalPath, legacyDecisionPath} {
		if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("legacy path remains %s: %v", legacyPath, err)
		}
	}
	payload, err := os.ReadFile(store.checkpointPath)
	if err != nil {
		t.Fatal(err)
	}
	var migrated checkpoint
	if err := decodeJSON(payload, &migrated); err != nil || migrated.Version != 2 || migrated.Target != music2bb.TargetBilibili {
		t.Fatalf("migrated = %#v, %v", migrated, err)
	}
}

func TestLegacyMigrationPreservesReusableAutomaticOutcomeFingerprint(t *testing.T) {
	root := t.TempDir()
	rawURL := "https://example.com/legacy-automatic"
	store := New(root, rawURL)
	song := music2bb.Song{Name: "Automatic", SourceID: "source:automatic"}
	video := music2bb.Video{BVID: "BV-automatic", AID: 11}
	now := time.Now().UTC()
	type legacyFingerprint struct {
		Mode    music2bb.MatchMode      `json:"mode"`
		Profile music2bb.KeywordProfile `json:"profile"`
		SHA256  string                  `json:"sha256"`
	}
	type legacySong struct {
		SourceID  string               `json:"sourceID"`
		Outcome   music2bb.MatchResult `json:"outcome"`
		UpdatedAt time.Time            `json:"updatedAt"`
	}
	type legacyReceipt struct {
		FavoriteID int64                `json:"favoriteID"`
		Succeeded  map[string]time.Time `json:"succeeded"`
	}
	fingerprint := legacyFingerprint{Mode: music2bb.MatchModeStandard, Profile: music2bb.KeywordProfileDefault, SHA256: "unchanged-sha"}
	legacy := struct {
		Version          int                      `json:"version"`
		PlaylistID       string                   `json:"playlistID"`
		SourceURL        string                   `json:"sourceURL"`
		UpdatedAt        time.Time                `json:"updatedAt"`
		MatchFingerprint *legacyFingerprint       `json:"matchFingerprint"`
		Songs            map[string]legacySong    `json:"songs"`
		Writes           map[string]legacyReceipt `json:"writes"`
	}{
		Version: 1, PlaylistID: store.playlistID, SourceURL: rawURL, UpdatedAt: now, MatchFingerprint: &fingerprint,
		Songs:  map[string]legacySong{song.SourceID: {SourceID: song.SourceID, Outcome: music2bb.MatchResult{Song: song, Video: &video, HasSelection: true, SearchStatus: music2bb.SearchStatusCompleted}, UpdatedAt: now}},
		Writes: map[string]legacyReceipt{"9": {FavoriteID: 9, Succeeded: map[string]time.Time{"BV-written": now}}},
	}
	if err := writeJSON(store.legacyCheckpointPath, legacy); err != nil {
		t.Fatal(err)
	}
	store.SetMatchFingerprint(music2bb.TargetBilibili, fingerprint.Mode, fingerprint.Profile, fingerprint.SHA256)
	restored, err := store.Restore([]music2bb.Song{song}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := restored[song.SourceID]; got.Video == nil || got.Video.BVID != video.BVID {
		t.Fatalf("automatic outcome was not restored: %#v", got)
	}
	payload, err := os.ReadFile(store.checkpointPath)
	if err != nil {
		t.Fatal(err)
	}
	var migrated checkpoint
	if err := decodeJSON(payload, &migrated); err != nil {
		t.Fatal(err)
	}
	if migrated.MatchFingerprint == nil || migrated.MatchFingerprint.Target != music2bb.TargetBilibili || migrated.MatchFingerprint.SHA256 != fingerprint.SHA256 {
		t.Fatalf("migrated fingerprint = %#v", migrated.MatchFingerprint)
	}
}

func TestStoreRestoresManualDecisionAndWriteReceipt(t *testing.T) {
	dir := t.TempDir()
	song := music2bb.Song{Name: "Song", Artist: "Artist"}
	video := music2bb.Video{BVID: "BV1", Tags: []string{"tag"}}
	outcome := music2bb.MatchResult{Song: song, Video: &video, HasSelection: true, Matched: true, SearchStatus: music2bb.SearchStatusCompleted}
	store := New(dir, "https://example.com/list")
	if err := store.SaveDecision(outcome, false); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveWriteReceipt(music2bb.WriteReceipt{FavoriteID: 7, BVID: "BV1", Succeeded: true}); err != nil {
		t.Fatal(err)
	}

	reloaded := New(dir, "https://example.com/list")
	restored, err := reloaded.Restore([]music2bb.Song{song}, false)
	if err != nil {
		t.Fatal(err)
	}
	got := restored[song.StableSourceID()]
	if !got.HasSelection || got.Video == nil || got.Video.BVID != "BV1" || !got.ManualOverride {
		t.Fatalf("restored = %#v", got)
	}
	writes, err := reloaded.SuccessfulWrites(7)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := writes["BV1"]; !ok {
		t.Fatal("successful write was not restored")
	}
}
