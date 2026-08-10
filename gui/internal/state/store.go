package state

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	music2bb "github.com/bagags/music2bb-go"
	"github.com/bagags/music2bb-go/statecontract"
)

const (
	version     = statecontract.Version
	decisionTTL = 7 * 24 * time.Hour
)

type checkpoint struct {
	Version          int                       `json:"version"`
	Target           music2bb.TargetPlatform   `json:"target"`
	PlaylistID       string                    `json:"playlistID"`
	SourceURL        string                    `json:"sourceURL"`
	UpdatedAt        time.Time                 `json:"updatedAt"`
	Songs            map[string]checkpointSong `json:"songs"`
	Writes           map[string]writeReceipt   `json:"writes,omitempty"`
	MatchFingerprint *matchFingerprint         `json:"matchFingerprint,omitempty"`
}

type matchFingerprint struct {
	Target  music2bb.TargetPlatform `json:"target"`
	Mode    music2bb.MatchMode      `json:"mode"`
	Profile music2bb.KeywordProfile `json:"profile"`
	SHA256  string                  `json:"sha256"`
}

type checkpointSong struct {
	Platform       music2bb.TargetPlatform `json:"-"`
	SourceID       string                  `json:"sourceID"`
	Outcome        music2bb.MatchResult    `json:"-"`
	ManualDecision bool                    `json:"manualDecision,omitempty"`
	UpdatedAt      time.Time               `json:"updatedAt"`
}

type checkpointSongWire struct {
	SourceID       string                      `json:"sourceID"`
	TargetOutcome  *music2bb.TargetMatchResult `json:"targetOutcome,omitempty"`
	LegacyOutcome  *music2bb.MatchResult       `json:"outcome,omitempty"`
	ManualDecision bool                        `json:"manualDecision,omitempty"`
	UpdatedAt      time.Time                   `json:"updatedAt"`
}

func (s checkpointSong) MarshalJSON() ([]byte, error) {
	platform := s.Platform
	if platform == "" {
		platform = music2bb.TargetBilibili
	}
	converted := stateTargetFromMatch(s.Outcome, platform)
	return json.Marshal(checkpointSongWire{SourceID: s.SourceID, TargetOutcome: &converted, ManualDecision: s.ManualDecision, UpdatedAt: s.UpdatedAt})
}

func (s *checkpointSong) UnmarshalJSON(payload []byte) error {
	var wire checkpointSongWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return err
	}
	s.SourceID, s.ManualDecision, s.UpdatedAt = wire.SourceID, wire.ManualDecision, wire.UpdatedAt
	if wire.TargetOutcome != nil {
		s.Outcome = stateMatchFromTarget(*wire.TargetOutcome)
	} else if wire.LegacyOutcome != nil {
		s.Outcome = *wire.LegacyOutcome
	} else {
		return errors.New("checkpoint song outcome is missing")
	}
	return nil
}

type writeReceipt struct {
	FavoriteID int64                    `json:"-"`
	Succeeded  map[string]time.Time     `json:"succeeded"`
	Failed     map[string]failedReceipt `json:"failed,omitempty"`
}

type writeReceiptWire struct {
	CollectionID string                   `json:"collectionID"`
	FavoriteID   int64                    `json:"favoriteID,omitempty"`
	Succeeded    map[string]time.Time     `json:"succeeded"`
	Failed       map[string]failedReceipt `json:"failed,omitempty"`
}

func (r writeReceipt) MarshalJSON() ([]byte, error) {
	return json.Marshal(writeReceiptWire{CollectionID: fmt.Sprint(r.FavoriteID), Succeeded: r.Succeeded, Failed: r.Failed})
}
func (r *writeReceipt) UnmarshalJSON(payload []byte) error {
	var wire writeReceiptWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return err
	}
	id := wire.FavoriteID
	if wire.CollectionID != "" {
		parsed, err := strconv.ParseInt(wire.CollectionID, 10, 64)
		if err != nil {
			return err
		}
		id = parsed
	}
	r.FavoriteID, r.Succeeded, r.Failed = id, wire.Succeeded, wire.Failed
	return nil
}

type failedReceipt struct {
	Reason    string    `json:"reason"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type writeDelta struct {
	Target     music2bb.TargetPlatform `json:"-"`
	FavoriteID int64                   `json:"-"`
	BVID       string                  `json:"-"`
	Succeeded  bool                    `json:"succeeded"`
	Reason     string                  `json:"reason,omitempty"`
	UpdatedAt  time.Time               `json:"updatedAt"`
}

type writeDeltaWire struct {
	Target       music2bb.TargetPlatform `json:"target"`
	CollectionID string                  `json:"collectionID"`
	ItemID       string                  `json:"itemID"`
	FavoriteID   int64                   `json:"favoriteID,omitempty"`
	BVID         string                  `json:"bvid,omitempty"`
	Succeeded    bool                    `json:"succeeded"`
	Reason       string                  `json:"reason,omitempty"`
	UpdatedAt    time.Time               `json:"updatedAt"`
}

func (d writeDelta) MarshalJSON() ([]byte, error) {
	return json.Marshal(writeDeltaWire{Target: d.Target, CollectionID: fmt.Sprint(d.FavoriteID), ItemID: d.BVID, Succeeded: d.Succeeded, Reason: d.Reason, UpdatedAt: d.UpdatedAt})
}
func (d *writeDelta) UnmarshalJSON(payload []byte) error {
	var wire writeDeltaWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return err
	}
	id := wire.FavoriteID
	if wire.CollectionID != "" {
		parsed, err := strconv.ParseInt(wire.CollectionID, 10, 64)
		if err != nil {
			return err
		}
		id = parsed
	}
	itemID := wire.ItemID
	if itemID == "" {
		itemID = wire.BVID
	}
	d.Target, d.FavoriteID, d.BVID, d.Succeeded, d.Reason, d.UpdatedAt = wire.Target, id, itemID, wire.Succeeded, wire.Reason, wire.UpdatedAt
	return nil
}

type decision struct {
	Version   int                     `json:"version"`
	Target    music2bb.TargetPlatform `json:"target"`
	SourceID  string                  `json:"sourceID"`
	Kind      string                  `json:"kind"`
	Video     *music2bb.Video         `json:"-"`
	UpdatedAt time.Time               `json:"updatedAt"`
}

type decisionWire struct {
	Version     int                     `json:"version"`
	Target      music2bb.TargetPlatform `json:"target"`
	SourceID    string                  `json:"sourceID"`
	Kind        string                  `json:"kind"`
	Item        *music2bb.TargetItem    `json:"item,omitempty"`
	LegacyVideo *music2bb.Video         `json:"video,omitempty"`
	UpdatedAt   time.Time               `json:"updatedAt"`
}

func (d decision) MarshalJSON() ([]byte, error) {
	wire := decisionWire{Version: d.Version, Target: d.Target, SourceID: d.SourceID, Kind: d.Kind, UpdatedAt: d.UpdatedAt}
	if d.Video != nil {
		platform := d.Target
		if platform == "" {
			platform = music2bb.TargetBilibili
		}
		item := stateTargetFromMatch(music2bb.MatchResult{Video: d.Video, HasSelection: true}, platform).Item
		wire.Item = item
	}
	return json.Marshal(wire)
}

func (d *decision) UnmarshalJSON(payload []byte) error {
	var wire decisionWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return err
	}
	d.Version, d.Target, d.SourceID, d.Kind, d.UpdatedAt = wire.Version, wire.Target, wire.SourceID, wire.Kind, wire.UpdatedAt
	if wire.Item != nil {
		match := stateMatchFromTarget(music2bb.TargetMatchResult{Item: wire.Item, HasSelection: true})
		d.Video = match.Video
	} else {
		d.Video = wire.LegacyVideo
	}
	return nil
}

// Store reads and writes the shared target-scoped v2 checkpoint contract and
// migrates legacy desktop snapshots and journals on first access.
type Store struct {
	mu                   sync.Mutex
	now                  func() time.Time
	rawURL               string
	configDir            string
	target               music2bb.TargetPlatform
	playlistID           string
	checkpointPath       string
	journalPath          string
	decisionsDir         string
	legacyCheckpointPath string
	legacyJournalPath    string
	legacyDecisionsDir   string
	fingerprint          matchFingerprint
	doc                  checkpoint
	loaded               bool
	loadErr              error
}

func New(configDir, rawURL string) *Store {
	return NewForTarget(configDir, music2bb.TargetBilibili, rawURL)
}

func NewForTarget(configDir string, target music2bb.TargetPlatform, rawURL string) *Store {
	if strings.TrimSpace(configDir) == "" {
		return nil
	}
	id := PlaylistID(rawURL)
	return &Store{
		now: time.Now, configDir: configDir, rawURL: rawURL, playlistID: id, target: target,
		checkpointPath:       statecontract.CheckpointPath(configDir, string(target), id),
		journalPath:          statecontract.JournalPath(configDir, string(target), id),
		decisionsDir:         statecontract.DecisionsDir(configDir, string(target)),
		legacyCheckpointPath: statecontract.LegacyCheckpointPath(configDir, id),
		legacyJournalPath:    statecontract.LegacyJournalPath(configDir, id),
		legacyDecisionsDir:   statecontract.LegacyDecisionsDir(configDir),
	}
}

func (s *Store) SetMatchFingerprint(target music2bb.TargetPlatform, mode music2bb.MatchMode, profile music2bb.KeywordProfile, digest string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fingerprint = matchFingerprint{Target: target, Mode: mode, Profile: profile, SHA256: digest}
}

func (s *Store) Restore(songs []music2bb.Song, fresh bool) (map[string]music2bb.MatchResult, error) {
	result := make(map[string]music2bb.MatchResult)
	if s == nil {
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	if err := s.applyFingerprint(); err != nil {
		return nil, err
	}
	for _, song := range songs {
		song.SourceID = song.StableSourceID()
		manual, ok, err := s.loadDecision(song.SourceID)
		if err != nil {
			return nil, err
		}
		if ok {
			if !fresh && s.now().Sub(manual.UpdatedAt) < decisionTTL {
				result[song.SourceID] = outcomeFromDecision(song, manual)
			}
			continue
		}
		if fresh {
			continue
		}
		entry, ok := s.doc.Songs[song.SourceID]
		if ok && !entry.ManualDecision && entry.Outcome.SearchStatus == music2bb.SearchStatusCompleted {
			out := cloneOutcome(entry.Outcome)
			out.Song = song
			for i := range out.Candidates {
				out.Candidates[i].Song = song
			}
			result[song.SourceID] = out
		}
	}
	if fresh {
		writes := s.doc.Writes
		s.doc = newCheckpoint(s.target, s.playlistID, s.rawURL)
		s.doc.Writes = writes
		if err := s.compactLocked(); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *Store) SaveOutcome(outcome music2bb.MatchResult) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	if err := s.applyFingerprint(); err != nil {
		return err
	}
	outcome = cloneOutcome(outcome)
	outcome.Song.SourceID = outcome.Song.StableSourceID()
	if manual, ok, err := s.loadDecision(outcome.Song.SourceID); err != nil {
		return err
	} else if ok && s.now().Sub(manual.UpdatedAt) >= decisionTTL {
		if err := os.Remove(s.decisionPath(outcome.Song.SourceID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove expired manual decision: %w", err)
		}
	}
	now := s.now().UTC()
	entry := checkpointSong{Platform: s.target, SourceID: outcome.Song.SourceID, Outcome: outcome, UpdatedAt: now}
	s.doc.Songs[outcome.Song.SourceID] = entry
	s.doc.UpdatedAt = now
	return appendJournal(s.journalPath, "song", entry)
}

func (s *Store) SaveDecision(outcome music2bb.MatchResult, skipped bool) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	sourceID := outcome.Song.StableSourceID()
	now := s.now().UTC()
	manual := decision{Version: version, Target: s.target, SourceID: sourceID, Kind: "skip", UpdatedAt: now}
	if !skipped {
		if !outcome.HasSelection || outcome.Video == nil {
			return errors.New("manual selection has no video")
		}
		video := cloneVideo(*outcome.Video)
		manual.Kind, manual.Video = "select", &video
	}
	if err := writeJSON(s.decisionPath(sourceID), manual); err != nil {
		return err
	}
	outcome = cloneOutcome(outcome)
	outcome.Song.SourceID = sourceID
	outcome.ManualOverride = !skipped
	outcome.NeedsReview = false
	outcome.ReviewReason = music2bb.ReviewNone
	outcome.SearchStatus = music2bb.SearchStatusCompleted
	if skipped {
		outcome.Video, outcome.HasSelection, outcome.Matched = nil, false, false
	}
	entry := checkpointSong{Platform: s.target, SourceID: sourceID, Outcome: outcome, ManualDecision: true, UpdatedAt: now}
	s.doc.Songs[sourceID] = entry
	s.doc.UpdatedAt = now
	return appendJournal(s.journalPath, "song", entry)
}

func (s *Store) RemoveDecision(song music2bb.Song) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	sourceID := song.StableSourceID()
	if err := os.Remove(s.decisionPath(sourceID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	delete(s.doc.Songs, sourceID)
	s.doc.UpdatedAt = s.now().UTC()
	return appendJournal(s.journalPath, "delete_song", sourceID)
}

func (s *Store) SuccessfulWrites(favoriteID int64) (map[string]struct{}, error) {
	result := make(map[string]struct{})
	if s == nil {
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	receipt, ok := s.doc.Writes[fmt.Sprint(favoriteID)]
	if !ok || receipt.FavoriteID != favoriteID {
		return result, nil
	}
	for bvid := range receipt.Succeeded {
		result[bvid] = struct{}{}
	}
	return result, nil
}

func (s *Store) SaveWriteReceipt(item music2bb.WriteReceipt) error {
	if s == nil || item.FavoriteID <= 0 || strings.TrimSpace(item.BVID) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	key := fmt.Sprint(item.FavoriteID)
	receipt := s.doc.Writes[key]
	if receipt.FavoriteID == 0 {
		receipt = writeReceipt{FavoriteID: item.FavoriteID, Succeeded: make(map[string]time.Time), Failed: make(map[string]failedReceipt)}
	}
	if receipt.Succeeded == nil {
		receipt.Succeeded = make(map[string]time.Time)
	}
	if receipt.Failed == nil {
		receipt.Failed = make(map[string]failedReceipt)
	}
	now := s.now().UTC()
	delta := writeDelta{Target: s.target, FavoriteID: item.FavoriteID, BVID: strings.TrimSpace(item.BVID), Succeeded: item.Succeeded, Reason: item.Reason, UpdatedAt: now}
	applyWriteDelta(&receipt, delta)
	s.doc.Writes[key] = receipt
	s.doc.UpdatedAt = now
	return appendJournal(s.journalPath, "write", delta)
}

func (s *Store) load() error {
	if s.loaded {
		return s.loadErr
	}
	s.loaded = true
	if err := s.migrateAllLegacy(); err != nil {
		s.loadErr = err
		return err
	}
	payload, err := os.ReadFile(s.checkpointPath)
	if errors.Is(err, fs.ErrNotExist) {
		s.doc = newCheckpoint(s.target, s.playlistID, s.rawURL)
	} else if err != nil {
		s.loadErr = err
		return err
	} else {
		var doc checkpoint
		if err := decodeJSON(payload, &doc); err != nil || doc.Version != version || doc.Target != s.target || doc.PlaylistID != s.playlistID || doc.Songs == nil {
			if err == nil {
				err = errors.New("schema or playlist identity mismatch")
			}
			s.loadErr = fmt.Errorf("conversion checkpoint %s is corrupt; original file preserved: %w", s.checkpointPath, err)
			return s.loadErr
		}
		s.doc = doc
		for key, entry := range s.doc.Songs {
			entry.Platform = s.target
			s.doc.Songs[key] = entry
		}
	}
	if s.doc.MatchFingerprint != nil && s.doc.MatchFingerprint.Target != s.target {
		s.loadErr = fmt.Errorf("conversion checkpoint %s is corrupt; original file preserved: match fingerprint target mismatch", s.checkpointPath)
		return s.loadErr
	}
	if s.doc.Writes == nil {
		s.doc.Writes = make(map[string]writeReceipt)
	}
	if err := replayJournal(s.journalPath, s.applyJournalEntry); err != nil {
		s.loadErr = fmt.Errorf("conversion journal %s is corrupt; original file preserved: %w", s.journalPath, err)
		return s.loadErr
	}
	return nil
}

func (s *Store) applyFingerprint() error {
	if s.fingerprint.SHA256 == "" {
		return nil
	}
	if s.doc.MatchFingerprint != nil && *s.doc.MatchFingerprint == s.fingerprint {
		return nil
	}
	for sourceID, entry := range s.doc.Songs {
		if !entry.ManualDecision {
			delete(s.doc.Songs, sourceID)
		}
	}
	fingerprint := s.fingerprint
	s.doc.MatchFingerprint = &fingerprint
	s.doc.UpdatedAt = s.now().UTC()
	return s.compactLocked()
}

func (s *Store) migrateAllLegacy() error {
	if s.target != music2bb.TargetBilibili {
		return nil
	}
	legacyDir := filepath.Join(s.configDir, "conversions", "v1")
	entries, err := os.ReadDir(legacyDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	ids := map[string]struct{}{s.playlistID: {}}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := filepath.Ext(entry.Name())
		if ext == ".json" || ext == ".journal" {
			ids[strings.TrimSuffix(entry.Name(), ext)] = struct{}{}
		}
	}
	for id := range ids {
		candidate := &Store{now: s.now, configDir: s.configDir, rawURL: s.rawURL, target: music2bb.TargetBilibili, playlistID: id,
			checkpointPath: filepath.Join(s.configDir, "conversions", "v2", string(music2bb.TargetBilibili), id+".json"), journalPath: filepath.Join(s.configDir, "conversions", "v2", string(music2bb.TargetBilibili), id+".journal"), decisionsDir: filepath.Join(s.configDir, "decisions", "v2", string(music2bb.TargetBilibili)),
			legacyCheckpointPath: filepath.Join(legacyDir, id+".json"), legacyJournalPath: filepath.Join(legacyDir, id+".journal"), legacyDecisionsDir: filepath.Join(s.configDir, "decisions", "v1")}
		candidate.fingerprint = s.fingerprint
		candidate.fingerprint.Target = music2bb.TargetBilibili
		if id != s.playlistID {
			if payload, readErr := os.ReadFile(candidate.legacyCheckpointPath); readErr == nil {
				var identity struct {
					SourceURL string `json:"sourceURL"`
				}
				if decodeErr := decodeJSON(payload, &identity); decodeErr == nil {
					candidate.rawURL = identity.SourceURL
				}
			}
		}
		if err := candidate.migrateLegacy(); err != nil {
			return err
		}
	}
	return s.migrateLegacyDecisions()
}

func (s *Store) migrateLegacy() error {
	if s.target != music2bb.TargetBilibili {
		return nil
	}
	checkpointPayload, checkpointErr := os.ReadFile(s.legacyCheckpointPath)
	_, journalErr := os.Stat(s.legacyJournalPath)
	journalExists := journalErr == nil
	if journalErr != nil && !errors.Is(journalErr, fs.ErrNotExist) {
		return fmt.Errorf("inspect legacy journal %s while migrating to %s: %w", s.legacyJournalPath, s.checkpointPath, journalErr)
	}
	if checkpointErr == nil || journalExists {
		legacy := checkpoint{Version: 1, PlaylistID: s.playlistID, SourceURL: s.rawURL, Songs: make(map[string]checkpointSong), Writes: make(map[string]writeReceipt)}
		if checkpointErr == nil {
			if err := decodeJSON(checkpointPayload, &legacy); err != nil || legacy.Version != 1 || legacy.PlaylistID != s.playlistID || legacy.Songs == nil {
				if err == nil {
					err = errors.New("schema or playlist identity mismatch")
				}
				return fmt.Errorf("legacy checkpoint %s is corrupt; source and destination %s preserved: %w", s.legacyCheckpointPath, s.checkpointPath, err)
			}
		} else if !errors.Is(checkpointErr, fs.ErrNotExist) {
			return fmt.Errorf("read legacy checkpoint %s while migrating to %s: %w", s.legacyCheckpointPath, s.checkpointPath, checkpointErr)
		}
		if legacy.Writes == nil {
			legacy.Writes = make(map[string]writeReceipt)
		}
		if journalExists {
			previous := s.doc
			s.doc = legacy
			err := replayJournal(s.legacyJournalPath, s.applyJournalEntry)
			legacy, s.doc = s.doc, previous
			if err != nil {
				return fmt.Errorf("legacy journal %s is corrupt; source and destination %s preserved: %w", s.legacyJournalPath, s.checkpointPath, err)
			}
		}
		destination := newCheckpoint(s.target, s.playlistID, s.rawURL)
		if payload, err := os.ReadFile(s.checkpointPath); err == nil {
			if err := decodeJSON(payload, &destination); err != nil || destination.Version != version || destination.Target != s.target || destination.PlaylistID != s.playlistID || destination.Songs == nil {
				if err == nil {
					err = errors.New("schema or target identity mismatch")
				}
				return fmt.Errorf("destination checkpoint %s conflicts with legacy source %s; both preserved: %w", s.checkpointPath, s.legacyCheckpointPath, err)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		mergeCheckpoint(&destination, legacy)
		if err := writeJSON(s.checkpointPath, destination); err != nil {
			return fmt.Errorf("migrate legacy checkpoint %s to %s: %w", s.legacyCheckpointPath, s.checkpointPath, err)
		}
		payload, err := os.ReadFile(s.checkpointPath)
		if err != nil {
			return err
		}
		var verify checkpoint
		if err := decodeJSON(payload, &verify); err != nil || verify.Version != version || verify.Target != s.target || verify.PlaylistID != s.playlistID || verify.Songs == nil || verify.Writes == nil {
			if err == nil {
				err = errors.New("schema or target identity mismatch")
			}
			return fmt.Errorf("verify migrated checkpoint %s from %s; both preserved: %w", s.checkpointPath, s.legacyCheckpointPath, err)
		}
		if err := s.migrateLegacyDecisions(); err != nil {
			return err
		}
		if checkpointErr == nil {
			if err := os.Remove(s.legacyCheckpointPath); err != nil {
				return err
			}
		}
		if journalExists {
			if err := os.Remove(s.legacyJournalPath); err != nil {
				return err
			}
		}
		return nil
	}
	return s.migrateLegacyDecisions()
}

func mergeCheckpoint(destination *checkpoint, legacy checkpoint) {
	if destination.MatchFingerprint == nil && legacy.MatchFingerprint != nil {
		fingerprint := *legacy.MatchFingerprint
		fingerprint.Target = music2bb.TargetBilibili
		destination.MatchFingerprint = &fingerprint
	}
	if destination.Songs == nil {
		destination.Songs = make(map[string]checkpointSong)
	}
	for id, entry := range legacy.Songs {
		if legacy.MatchFingerprint == nil && !entry.ManualDecision {
			continue
		}
		current, ok := destination.Songs[id]
		if !ok || entry.UpdatedAt.After(current.UpdatedAt) {
			destination.Songs[id] = entry
		}
	}
	if destination.Writes == nil {
		destination.Writes = make(map[string]writeReceipt)
	}
	for key, incoming := range legacy.Writes {
		current := destination.Writes[key]
		if current.FavoriteID == 0 {
			current = writeReceipt{FavoriteID: incoming.FavoriteID, Succeeded: make(map[string]time.Time), Failed: make(map[string]failedReceipt)}
		}
		if current.Succeeded == nil {
			current.Succeeded = make(map[string]time.Time)
		}
		if current.Failed == nil {
			current.Failed = make(map[string]failedReceipt)
		}
		for id, at := range incoming.Succeeded {
			failed, failedOK := current.Failed[id]
			succeeded, successOK := current.Succeeded[id]
			if (!successOK || at.After(succeeded)) && (!failedOK || !failed.UpdatedAt.After(at)) {
				current.Succeeded[id] = at
				delete(current.Failed, id)
			}
		}
		for id, failure := range incoming.Failed {
			succeeded, successOK := current.Succeeded[id]
			existing, failedOK := current.Failed[id]
			if successOK && !failure.UpdatedAt.After(succeeded) {
				continue
			}
			if !failedOK || failure.UpdatedAt.After(existing.UpdatedAt) {
				current.Failed[id] = failure
				delete(current.Succeeded, id)
			}
		}
		destination.Writes[key] = current
	}
}

func (s *Store) migrateLegacyDecisions() error {
	entries, err := os.ReadDir(s.legacyDecisionsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		source, destination := filepath.Join(s.legacyDecisionsDir, entry.Name()), filepath.Join(s.decisionsDir, entry.Name())
		payload, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		var legacy decision
		if err := decodeJSON(payload, &legacy); err != nil || legacy.Version != 1 || legacy.SourceID == "" || (legacy.Kind != "select" && legacy.Kind != "skip") || (legacy.Kind == "select" && legacy.Video == nil) || legacy.UpdatedAt.IsZero() {
			if err == nil {
				err = errors.New("schema or source identity mismatch")
			}
			return fmt.Errorf("legacy manual decision %s is corrupt; source and destination %s preserved: %w", source, destination, err)
		}
		legacy.Version, legacy.Target = version, s.target
		selected := legacy
		if payload, err := os.ReadFile(destination); err == nil {
			var current decision
			if err := decodeJSON(payload, &current); err != nil || current.Version != version || current.Target != s.target || current.SourceID != legacy.SourceID {
				if err == nil {
					err = errors.New("schema mismatch")
				}
				return fmt.Errorf("destination decision %s conflicts with %s; both preserved: %w", destination, source, err)
			}
			if !legacy.UpdatedAt.After(current.UpdatedAt) {
				selected = current
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := writeJSON(destination, selected); err != nil {
			return err
		}
		verifyPayload, err := os.ReadFile(destination)
		if err != nil {
			return err
		}
		var verify decision
		if err := decodeJSON(verifyPayload, &verify); err != nil || verify.Version != version || verify.Target != s.target || verify.SourceID != legacy.SourceID {
			if err == nil {
				err = errors.New("identity verification failed")
			}
			return fmt.Errorf("verify migrated decision %s from %s; both preserved: %w", destination, source, err)
		}
		if err := os.Remove(source); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyJournalEntry(kind string, data json.RawMessage) error {
	switch kind {
	case "song":
		var entry checkpointSong
		if err := json.Unmarshal(data, &entry); err != nil {
			return err
		}
		if entry.SourceID == "" || entry.UpdatedAt.IsZero() {
			return errors.New("invalid song entry")
		}
		entry.Platform = s.target
		s.doc.Songs[entry.SourceID] = entry
		s.doc.UpdatedAt = entry.UpdatedAt
	case "delete_song":
		var sourceID string
		if err := json.Unmarshal(data, &sourceID); err != nil {
			return err
		}
		if sourceID == "" {
			return errors.New("invalid deleted song")
		}
		delete(s.doc.Songs, sourceID)
	case "write":
		var delta writeDelta
		if err := json.Unmarshal(data, &delta); err != nil {
			return err
		}
		if (delta.Target != "" && delta.Target != s.target) || delta.FavoriteID <= 0 || strings.TrimSpace(delta.BVID) == "" || delta.UpdatedAt.IsZero() {
			return errors.New("invalid write receipt")
		}
		key := fmt.Sprint(delta.FavoriteID)
		receipt := s.doc.Writes[key]
		if receipt.FavoriteID == 0 {
			receipt = writeReceipt{FavoriteID: delta.FavoriteID, Succeeded: make(map[string]time.Time), Failed: make(map[string]failedReceipt)}
		}
		applyWriteDelta(&receipt, delta)
		s.doc.Writes[key] = receipt
		s.doc.UpdatedAt = delta.UpdatedAt
	default:
		return fmt.Errorf("unknown journal entry %q", kind)
	}
	return nil
}

func applyWriteDelta(receipt *writeReceipt, delta writeDelta) {
	if receipt.Succeeded == nil {
		receipt.Succeeded = make(map[string]time.Time)
	}
	if receipt.Failed == nil {
		receipt.Failed = make(map[string]failedReceipt)
	}
	if delta.Succeeded {
		receipt.Succeeded[delta.BVID] = delta.UpdatedAt
		delete(receipt.Failed, delta.BVID)
	} else {
		receipt.Failed[delta.BVID] = failedReceipt{Reason: delta.Reason, UpdatedAt: delta.UpdatedAt}
	}
}

// Compact commits the current journal state to the target-scoped v2 snapshot.
func (s *Store) Compact() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	return s.compactLocked()
}

func (s *Store) compactLocked() error {
	if err := writeJSON(s.checkpointPath, s.doc); err != nil {
		return err
	}
	return clearJournal(s.journalPath)
}

const maxJournalEntryBytes = 16 << 20

type journalEntry struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data,omitempty"`
}

func appendJournal(filename, kind string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxJournalEntryBytes {
		return fmt.Errorf("journal entry exceeds %d bytes", maxJournalEntryBytes)
	}
	payload, err := json.Marshal(journalEntry{Kind: kind, Data: data})
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(payload); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func replayJournal(filename string, apply func(string, json.RawMessage) error) error {
	file, err := os.Open(filename)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	for line := 1; ; line++ {
		payload, readErr := reader.ReadBytes('\n')
		if errors.Is(readErr, io.EOF) && len(bytes.TrimSpace(payload)) == 0 {
			return nil
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		if len(payload) > maxJournalEntryBytes {
			return fmt.Errorf("journal line %d exceeds %d bytes", line, maxJournalEntryBytes)
		}
		var entry journalEntry
		if err := json.Unmarshal(payload, &entry); err != nil || entry.Kind == "" {
			if err == nil {
				err = errors.New("entry kind is empty")
			}
			return fmt.Errorf("decode journal line %d: %w", line, err)
		}
		if err := apply(entry.Kind, entry.Data); err != nil {
			return fmt.Errorf("apply journal line %d: %w", line, err)
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
}

func clearJournal(filename string) error {
	if err := os.Remove(filename); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Store) loadDecision(sourceID string) (decision, bool, error) {
	payload, err := os.ReadFile(s.decisionPath(sourceID))
	if errors.Is(err, fs.ErrNotExist) {
		return decision{}, false, nil
	}
	if err != nil {
		return decision{}, false, err
	}
	var value decision
	if err := decodeJSON(payload, &value); err != nil || value.Version != version || value.Target != s.target || value.SourceID != sourceID || (value.Kind != "select" && value.Kind != "skip") || (value.Kind == "select" && value.Video == nil) || value.UpdatedAt.IsZero() {
		if err == nil {
			err = errors.New("schema or source identity mismatch")
		}
		return decision{}, false, fmt.Errorf("manual decision %s is corrupt; original file preserved: %w", s.decisionPath(sourceID), err)
	}
	return value, true, nil
}

func (s *Store) decisionPath(sourceID string) string {
	digest := sha256.Sum256([]byte(sourceID))
	return filepath.Join(s.decisionsDir, hex.EncodeToString(digest[:])+".json")
}

func newCheckpoint(target music2bb.TargetPlatform, id, rawURL string) checkpoint {
	return checkpoint{Version: version, Target: target, PlaylistID: id, SourceURL: rawURL, Songs: make(map[string]checkpointSong), Writes: make(map[string]writeReceipt)}
}

func outcomeFromDecision(song music2bb.Song, value decision) music2bb.MatchResult {
	out := music2bb.MatchResult{Song: song, SearchStatus: music2bb.SearchStatusCompleted}
	if value.Kind == "skip" {
		return out
	}
	video := cloneVideo(*value.Video)
	out.Video, out.Score, out.Matched, out.HasSelection, out.ManualOverride = &video, 999, true, true, true
	candidate := out
	out.Candidates = []music2bb.MatchResult{candidate}
	return out
}

func cloneVideo(video music2bb.Video) music2bb.Video {
	video.Tags = append([]string(nil), video.Tags...)
	return video
}

func cloneOutcome(out music2bb.MatchResult) music2bb.MatchResult {
	if out.Video != nil {
		video := cloneVideo(*out.Video)
		out.Video = &video
	}
	if out.Failure != nil {
		failure := *out.Failure
		out.Failure = &failure
	}
	out.Candidates = append([]music2bb.MatchResult(nil), out.Candidates...)
	for i := range out.Candidates {
		out.Candidates[i].Candidates = nil
		if out.Candidates[i].Video != nil {
			video := cloneVideo(*out.Candidates[i].Video)
			out.Candidates[i].Video = &video
		}
	}
	return out
}

func stateTargetFromMatch(value music2bb.MatchResult, platform music2bb.TargetPlatform) music2bb.TargetMatchResult {
	result := music2bb.TargetMatchResult{Song: value.Song, Score: value.Score, TitleScore: value.TitleScore, ArtistScore: value.ArtistScore, PreferenceScore: value.PreferenceScore, PopularityScore: value.PopularityScore, CreatorScore: value.UploaderScore, Matched: value.Matched, HasSelection: value.HasSelection, ManualOverride: value.ManualOverride, NeedsReview: value.NeedsReview, ReviewReason: value.ReviewReason, SearchIdentity: value.SearchIdentity, SearchStatus: value.SearchStatus, RemoteRequests: value.RemoteRequests, CacheHits: value.CacheHits, RiskReason: value.RiskReason}
	if value.Video != nil {
		native := ""
		if value.Video.AID != 0 {
			native = fmt.Sprint(value.Video.AID)
		}
		item := music2bb.TargetItem{Platform: platform, ID: value.Video.BVID, NativeID: native, Title: value.Video.Title, Creator: value.Video.Uploader, Duration: value.Video.Duration, PlayCount: value.Video.PlayCount, FavoriteCount: value.Video.FavoriteCount, DanmakuCount: value.Video.DanmakuCount, Description: value.Video.Description, Tags: append([]string(nil), value.Video.Tags...), IsVerified: value.Video.IsVerified}
		result.Item = &item
	}
	if value.Failure != nil {
		failure := *value.Failure
		result.Failure = &failure
	}
	result.Candidates = make([]music2bb.TargetMatchResult, len(value.Candidates))
	for index := range value.Candidates {
		result.Candidates[index] = stateTargetFromMatch(value.Candidates[index], platform)
	}
	return result
}

func stateMatchFromTarget(value music2bb.TargetMatchResult) music2bb.MatchResult {
	result := music2bb.MatchResult{Song: value.Song, Score: value.Score, TitleScore: value.TitleScore, ArtistScore: value.ArtistScore, PreferenceScore: value.PreferenceScore, PopularityScore: value.PopularityScore, UploaderScore: value.CreatorScore, Matched: value.Matched, HasSelection: value.HasSelection, ManualOverride: value.ManualOverride, NeedsReview: value.NeedsReview, ReviewReason: value.ReviewReason, SearchIdentity: value.SearchIdentity, SearchStatus: value.SearchStatus, RemoteRequests: value.RemoteRequests, CacheHits: value.CacheHits, RiskReason: value.RiskReason}
	if value.Item != nil {
		aid, _ := strconv.ParseInt(value.Item.NativeID, 10, 64)
		video := music2bb.Video{BVID: value.Item.ID, AID: aid, Title: value.Item.Title, Uploader: value.Item.Creator, Duration: value.Item.Duration, PlayCount: value.Item.PlayCount, FavoriteCount: value.Item.FavoriteCount, DanmakuCount: value.Item.DanmakuCount, Description: value.Item.Description, Tags: append([]string(nil), value.Item.Tags...), IsVerified: value.Item.IsVerified}
		result.Video = &video
	}
	if value.Failure != nil {
		failure := *value.Failure
		result.Failure = &failure
	}
	result.Candidates = make([]music2bb.MatchResult, len(value.Candidates))
	for index := range value.Candidates {
		result.Candidates[index] = stateMatchFromTarget(value.Candidates[index])
	}
	return result
}

// PlaylistID canonicalizes provider share links before hashing.
func PlaylistID(rawURL string) string {
	return statecontract.PlaylistID(rawURL)
}

func decodeJSON(payload []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func writeJSON(destination string, value any) error {
	payload, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	dir := filepath.Dir(destination)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, destination); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := directory.Sync(); err != nil {
		directory.Close()
		return err
	}
	return directory.Close()
}
