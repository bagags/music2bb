package cli

import (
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
	conversionStateVersion = statecontract.Version
	manualDecisionTTL      = 7 * 24 * time.Hour
)

type conversionCheckpoint struct {
	Version          int                       `json:"version"`
	Target           music2bb.TargetPlatform   `json:"target"`
	PlaylistID       string                    `json:"playlistID"`
	SourceURL        string                    `json:"sourceURL"`
	UpdatedAt        time.Time                 `json:"updatedAt"`
	MatchFingerprint *matchFingerprint         `json:"-"`
	Songs            map[string]checkpointSong `json:"songs"`
	// Writes is additive to the v1 schema so checkpoints created before write
	// recovery remain readable without migration.
	Writes map[string]favoriteWriteReceipt `json:"writes,omitempty"`
}

type checkpointFingerprint struct {
	Target  music2bb.TargetPlatform `json:"target"`
	Mode    music2bb.MatchMode      `json:"mode"`
	Profile music2bb.KeywordProfile `json:"profile"`
	SHA256  string                  `json:"sha256"`
}

type conversionCheckpointWire struct {
	Version          int                             `json:"version"`
	Target           music2bb.TargetPlatform         `json:"target"`
	PlaylistID       string                          `json:"playlistID"`
	SourceURL        string                          `json:"sourceURL"`
	UpdatedAt        time.Time                       `json:"updatedAt"`
	MatchFingerprint *checkpointFingerprint          `json:"matchFingerprint,omitempty"`
	Songs            map[string]checkpointSong       `json:"songs"`
	Writes           map[string]favoriteWriteReceipt `json:"writes,omitempty"`
}

func (c conversionCheckpoint) MarshalJSON() ([]byte, error) {
	wire := conversionCheckpointWire{Version: c.Version, Target: c.Target, PlaylistID: c.PlaylistID, SourceURL: c.SourceURL, UpdatedAt: c.UpdatedAt, Songs: c.Songs, Writes: c.Writes}
	if c.MatchFingerprint != nil {
		wire.MatchFingerprint = &checkpointFingerprint{Target: c.Target, Mode: c.MatchFingerprint.Mode, Profile: c.MatchFingerprint.Profile, SHA256: c.MatchFingerprint.SHA256}
	}
	return json.Marshal(wire)
}

func (c *conversionCheckpoint) UnmarshalJSON(payload []byte) error {
	var wire conversionCheckpointWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return err
	}
	c.Version, c.Target, c.PlaylistID, c.SourceURL, c.UpdatedAt = wire.Version, wire.Target, wire.PlaylistID, wire.SourceURL, wire.UpdatedAt
	c.Songs, c.Writes = wire.Songs, wire.Writes
	for key, entry := range c.Songs {
		entry.Platform = wire.Target
		c.Songs[key] = entry
	}
	if wire.MatchFingerprint != nil {
		if wire.Version == conversionStateVersion && wire.MatchFingerprint.Target != wire.Target {
			return errors.New("match fingerprint target mismatch")
		}
		c.MatchFingerprint = &matchFingerprint{Mode: wire.MatchFingerprint.Mode, Profile: wire.MatchFingerprint.Profile, SHA256: wire.MatchFingerprint.SHA256}
	} else {
		c.MatchFingerprint = nil
	}
	return nil
}

type matchFingerprint struct {
	Mode    music2bb.MatchMode      `json:"mode"`
	Profile music2bb.KeywordProfile `json:"profile"`
	SHA256  string                  `json:"sha256"`
}

type favoriteWriteReceipt struct {
	CollectionID string                        `json:"-"`
	FavoriteID   int64                         `json:"-"`
	Succeeded    map[string]time.Time          `json:"succeeded"`
	Failed       map[string]failedWriteReceipt `json:"failed,omitempty"`
}

type favoriteWriteReceiptWire struct {
	CollectionID string                        `json:"collectionID"`
	FavoriteID   int64                         `json:"favoriteID,omitempty"`
	Succeeded    map[string]time.Time          `json:"succeeded"`
	Failed       map[string]failedWriteReceipt `json:"failed,omitempty"`
}

func (r favoriteWriteReceipt) MarshalJSON() ([]byte, error) {
	id := r.CollectionID
	if id == "" && r.FavoriteID > 0 {
		id = strconv.FormatInt(r.FavoriteID, 10)
	}
	return json.Marshal(favoriteWriteReceiptWire{CollectionID: id, Succeeded: r.Succeeded, Failed: r.Failed})
}
func (r *favoriteWriteReceipt) UnmarshalJSON(payload []byte) error {
	var wire favoriteWriteReceiptWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return err
	}
	id := wire.CollectionID
	if id == "" && wire.FavoriteID > 0 {
		id = strconv.FormatInt(wire.FavoriteID, 10)
	}
	legacyID, _ := strconv.ParseInt(id, 10, 64)
	r.CollectionID, r.FavoriteID, r.Succeeded, r.Failed = id, legacyID, wire.Succeeded, wire.Failed
	return nil
}

type failedWriteReceipt struct {
	Reason    string    `json:"reason"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type legacyWriteDelta struct {
	FavoriteID int64     `json:"favoriteID"`
	BVID       string    `json:"bvid"`
	Succeeded  bool      `json:"succeeded"`
	Reason     string    `json:"reason,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type legacyJournalEntry struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data,omitempty"`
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
	converted := targetResultsFromMatches([]music2bb.MatchResult{s.Outcome}, platform)[0]
	return json.Marshal(checkpointSongWire{SourceID: s.SourceID, TargetOutcome: &converted, ManualDecision: s.ManualDecision, UpdatedAt: s.UpdatedAt})
}

func (s *checkpointSong) UnmarshalJSON(payload []byte) error {
	var wire checkpointSongWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return err
	}
	s.SourceID, s.ManualDecision, s.UpdatedAt = wire.SourceID, wire.ManualDecision, wire.UpdatedAt
	if wire.TargetOutcome != nil {
		s.Outcome = matchResultFromTarget(*wire.TargetOutcome)
	} else if wire.LegacyOutcome != nil {
		s.Outcome = *wire.LegacyOutcome
	} else {
		return errors.New("checkpoint song outcome is missing")
	}
	return nil
}

type manualDecision struct {
	Version   int                     `json:"version"`
	Target    music2bb.TargetPlatform `json:"target"`
	SourceID  string                  `json:"sourceID"`
	Kind      string                  `json:"kind"`
	Video     *music2bb.Video         `json:"-"`
	UpdatedAt time.Time               `json:"updatedAt"`
}

type manualDecisionWire struct {
	Version     int                     `json:"version"`
	Target      music2bb.TargetPlatform `json:"target"`
	SourceID    string                  `json:"sourceID"`
	Kind        string                  `json:"kind"`
	Item        *music2bb.TargetItem    `json:"item,omitempty"`
	LegacyVideo *music2bb.Video         `json:"video,omitempty"`
	UpdatedAt   time.Time               `json:"updatedAt"`
}

func (d manualDecision) MarshalJSON() ([]byte, error) {
	wire := manualDecisionWire{Version: d.Version, Target: d.Target, SourceID: d.SourceID, Kind: d.Kind, UpdatedAt: d.UpdatedAt}
	if d.Video != nil {
		platform := d.Target
		if platform == "" {
			platform = music2bb.TargetBilibili
		}
		item := targetItemFromVideo(*d.Video, platform)
		wire.Item = &item
	}
	return json.Marshal(wire)
}

func (d *manualDecision) UnmarshalJSON(payload []byte) error {
	var wire manualDecisionWire
	if err := json.Unmarshal(payload, &wire); err != nil {
		return err
	}
	d.Version, d.Target, d.SourceID, d.Kind, d.UpdatedAt = wire.Version, wire.Target, wire.SourceID, wire.Kind, wire.UpdatedAt
	if wire.Item != nil {
		video := videoFromTargetItem(*wire.Item)
		d.Video = &video
	} else {
		d.Video = wire.LegacyVideo
	}
	return nil
}

type conversionState struct {
	mu                   sync.Mutex
	now                  func() time.Time
	rawURL               string
	configDir            string
	target               music2bb.TargetPlatform
	playlistID           string
	checkpointPath       string
	decisionsDir         string
	legacyCheckpointPath string
	legacyDecisionsDir   string
	document             conversionCheckpoint
	loaded               bool
	loadErr              error
	fingerprint          matchFingerprint
}

func newConversionState(configDir, rawURL string, now func() time.Time) *conversionState {
	return newConversionStateForTarget(configDir, music2bb.TargetBilibili, rawURL, now)
}

func newConversionStateForTarget(configDir string, target music2bb.TargetPlatform, rawURL string, now func() time.Time) *conversionState {
	if strings.TrimSpace(configDir) == "" {
		return nil
	}
	if now == nil {
		now = time.Now
	}
	playlistID := normalizedPlaylistID(rawURL)
	return &conversionState{
		now: now, configDir: configDir, rawURL: rawURL, playlistID: playlistID, target: target,
		checkpointPath:       statecontract.CheckpointPath(configDir, string(target), playlistID),
		decisionsDir:         statecontract.DecisionsDir(configDir, string(target)),
		legacyCheckpointPath: statecontract.LegacyCheckpointPath(configDir, playlistID),
		legacyDecisionsDir:   statecontract.LegacyDecisionsDir(configDir),
	}
}

func (s *conversionState) setMatchFingerprint(fingerprint matchFingerprint) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fingerprint = fingerprint
}

func (s *conversionState) restore(songs []music2bb.Song, fresh bool) (map[string]music2bb.MatchResult, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadCheckpointLocked(); err != nil {
		return nil, err
	}
	if err := s.applyMatchFingerprintLocked(); err != nil {
		return nil, err
	}
	restored := make(map[string]music2bb.MatchResult)
	for _, song := range songs {
		sourceID := stableSongID(song)
		decision, ok, err := s.loadDecisionLocked(sourceID)
		if err != nil {
			return nil, err
		}
		if ok {
			if !fresh && s.decisionFresh(decision) {
				restored[sourceID] = outcomeFromDecision(song, decision)
			}
			// A present decision file is authoritative even when expired. An
			// expired decision must be re-matched rather than revived from the
			// same-playlist checkpoint.
			continue
		}
		if fresh {
			continue
		}
		entry, ok := s.document.Songs[sourceID]
		if !ok || entry.ManualDecision || !checkpointOutcomeReusable(entry.Outcome) {
			continue
		}
		outcome := cloneMatchResults([]music2bb.MatchResult{entry.Outcome})[0]
		outcome.Song = songWithStableID(song)
		for index := range outcome.Candidates {
			outcome.Candidates[index].Song = outcome.Song
		}
		restored[sourceID] = outcome
	}
	if fresh {
		writes := s.document.Writes
		s.document = s.newDocument()
		s.document.Writes = writes
	}
	return restored, nil
}

func (s *conversionState) saveOutcome(outcome music2bb.MatchResult) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadCheckpointLocked(); err != nil {
		return err
	}
	if err := s.applyMatchFingerprintLocked(); err != nil {
		return err
	}
	sourceID := stableSongID(outcome.Song)
	decision, hasDecision, err := s.loadDecisionLocked(sourceID)
	if err != nil {
		return err
	}
	if hasDecision && !s.decisionFresh(decision) {
		if err := os.Remove(s.decisionPath(sourceID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove expired manual decision: %w", err)
		}
	}
	outcome = cloneMatchResults([]music2bb.MatchResult{outcome})[0]
	outcome.Song = songWithStableID(outcome.Song)
	now := s.now().UTC()
	s.document.Songs[sourceID] = checkpointSong{Platform: s.target, SourceID: sourceID, Outcome: outcome, ManualDecision: false, UpdatedAt: now}
	s.document.UpdatedAt = now
	return writeStateJSON(s.checkpointPath, s.document)
}

func (s *conversionState) saveDecision(outcome music2bb.MatchResult, skipped bool) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadCheckpointLocked(); err != nil {
		return err
	}
	sourceID := stableSongID(outcome.Song)
	if _, _, err := s.loadDecisionLocked(sourceID); err != nil {
		return err
	}
	decision := manualDecision{Version: conversionStateVersion, Target: s.target, SourceID: sourceID, Kind: "skip", UpdatedAt: s.now().UTC()}
	if !skipped {
		if !outcome.HasSelection || outcome.Video == nil {
			return errors.New("manual selection has no video")
		}
		video := *outcome.Video
		video.Tags = append([]string(nil), outcome.Video.Tags...)
		decision.Kind, decision.Video = "select", &video
	}
	if err := writeStateJSON(s.decisionPath(sourceID), decision); err != nil {
		return err
	}
	checkpointOutcome := cloneMatchResults([]music2bb.MatchResult{outcome})[0]
	checkpointOutcome.Song = songWithStableID(outcome.Song)
	checkpointOutcome.ManualOverride = !skipped
	checkpointOutcome.NeedsReview = false
	checkpointOutcome.ReviewReason = music2bb.ReviewNone
	checkpointOutcome.SearchStatus = music2bb.SearchStatusCompleted
	if skipped {
		checkpointOutcome.Video = nil
		checkpointOutcome.HasSelection = false
		checkpointOutcome.Matched = false
	}
	now := s.now().UTC()
	s.document.Songs[sourceID] = checkpointSong{Platform: s.target, SourceID: sourceID, Outcome: checkpointOutcome, ManualDecision: true, UpdatedAt: now}
	s.document.UpdatedAt = now
	return writeStateJSON(s.checkpointPath, s.document)
}

func (s *conversionState) removeDecision(song music2bb.Song) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadCheckpointLocked(); err != nil {
		return err
	}
	sourceID := stableSongID(song)
	if _, _, err := s.loadDecisionLocked(sourceID); err != nil {
		return err
	}
	if err := os.Remove(s.decisionPath(sourceID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove manual decision: %w", err)
	}
	if _, ok := s.document.Songs[sourceID]; ok {
		delete(s.document.Songs, sourceID)
		s.document.UpdatedAt = s.now().UTC()
		if err := writeStateJSON(s.checkpointPath, s.document); err != nil {
			return err
		}
	}
	return nil
}

func (s *conversionState) successfulWrites(favoriteID int64) (map[string]struct{}, error) {
	return s.successfulTargetWrites(strconv.FormatInt(favoriteID, 10))
}

func (s *conversionState) successfulTargetWrites(collectionID string) (map[string]struct{}, error) {
	result := make(map[string]struct{})
	collectionID = strings.TrimSpace(collectionID)
	if s == nil || collectionID == "" {
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadCheckpointLocked(); err != nil {
		return nil, err
	}
	receipt, ok := s.document.Writes[collectionID]
	if !ok || receipt.CollectionID != collectionID {
		return result, nil
	}
	for bvid := range receipt.Succeeded {
		result[bvid] = struct{}{}
	}
	return result, nil
}

func (s *conversionState) saveWriteReceipt(item music2bb.WriteReceipt) error {
	platform := music2bb.TargetBilibili
	if s != nil {
		platform = s.target
	}
	return s.saveTargetWriteReceipt(music2bb.TargetWriteReceipt{Platform: platform, CollectionID: strconv.FormatInt(item.FavoriteID, 10), ItemID: item.BVID, Succeeded: item.Succeeded, Reason: item.Reason})
}

func (s *conversionState) saveTargetWriteReceipt(item music2bb.TargetWriteReceipt) error {
	collectionID, itemID := strings.TrimSpace(item.CollectionID), strings.TrimSpace(item.ItemID)
	if s == nil || collectionID == "" || itemID == "" {
		return nil
	}
	if item.Platform != "" && item.Platform != s.target {
		return fmt.Errorf("write receipt target mismatch")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadCheckpointLocked(); err != nil {
		return err
	}
	key := collectionID
	receipt := s.document.Writes[key]
	if receipt.Succeeded == nil {
		legacyID, _ := strconv.ParseInt(collectionID, 10, 64)
		receipt = favoriteWriteReceipt{
			CollectionID: collectionID, FavoriteID: legacyID, Succeeded: make(map[string]time.Time), Failed: make(map[string]failedWriteReceipt),
		}
	}
	if receipt.Failed == nil {
		receipt.Failed = make(map[string]failedWriteReceipt)
	}
	now := s.now().UTC()
	succeeded := item.Succeeded || item.Status == music2bb.TargetWriteWritten || item.Status == music2bb.TargetWriteSkipped
	if succeeded {
		receipt.Succeeded[itemID] = now
		delete(receipt.Failed, itemID)
	} else {
		receipt.Failed[itemID] = failedWriteReceipt{Reason: item.Reason, UpdatedAt: now}
	}
	s.document.Writes[key] = receipt
	s.document.UpdatedAt = now
	return writeStateJSON(s.checkpointPath, s.document)
}

func (s *conversionState) saveWriteSuccess(favoriteID int64, bvid string) error {
	return s.saveWriteReceipt(music2bb.WriteReceipt{FavoriteID: favoriteID, BVID: bvid, Succeeded: true})
}

func (s *conversionState) loadCheckpointLocked() error {
	if s.loaded {
		return s.loadErr
	}
	s.loaded = true
	if err := s.migrateAllLegacyLocked(); err != nil {
		s.loadErr = err
		return err
	}
	payload, err := os.ReadFile(s.checkpointPath)
	if errors.Is(err, fs.ErrNotExist) {
		s.document = s.newDocument()
		return nil
	}
	if err != nil {
		s.loadErr = fmt.Errorf("read conversion checkpoint: %w", err)
		return s.loadErr
	}
	var document conversionCheckpoint
	decodeErr := decodeStateJSON(payload, &document)
	if decodeErr == nil && document.Version == 1 && document.PlaylistID == s.playlistID && document.Songs != nil {
		document.Version, document.Target = conversionStateVersion, s.target
		if document.Writes == nil {
			document.Writes = make(map[string]favoriteWriteReceipt)
		}
		for sourceID, entry := range document.Songs {
			if !entry.ManualDecision {
				delete(document.Songs, sourceID)
			}
		}
		if err := writeStateJSON(s.checkpointPath, document); err != nil {
			s.loadErr = err
			return err
		}
	}
	if decodeErr != nil || document.Version != conversionStateVersion || document.Target != s.target || document.PlaylistID != s.playlistID || document.Songs == nil {
		if decodeErr == nil {
			decodeErr = errors.New("schema or playlist identity mismatch")
		}
		s.loadErr = fmt.Errorf("conversion checkpoint %s is corrupt; original file preserved: %w", s.checkpointPath, decodeErr)
		return s.loadErr
	}
	if document.Writes == nil {
		document.Writes = make(map[string]favoriteWriteReceipt)
	}
	for key, receipt := range document.Writes {
		if receipt.CollectionID == "" && receipt.FavoriteID > 0 {
			receipt.CollectionID = strconv.FormatInt(receipt.FavoriteID, 10)
		}
		if strings.TrimSpace(receipt.CollectionID) == "" || key != receipt.CollectionID {
			s.loadErr = fmt.Errorf("conversion checkpoint %s is corrupt; original file preserved: invalid write receipt destination", s.checkpointPath)
			return s.loadErr
		}
		if receipt.Succeeded == nil {
			receipt.Succeeded = make(map[string]time.Time)
		}
		if receipt.Failed == nil {
			receipt.Failed = make(map[string]failedWriteReceipt)
		}
		for bvid, updatedAt := range receipt.Succeeded {
			if strings.TrimSpace(bvid) == "" || updatedAt.IsZero() {
				s.loadErr = fmt.Errorf("conversion checkpoint %s is corrupt; original file preserved: invalid successful write receipt", s.checkpointPath)
				return s.loadErr
			}
		}
		for bvid, failure := range receipt.Failed {
			if strings.TrimSpace(bvid) == "" || failure.UpdatedAt.IsZero() {
				s.loadErr = fmt.Errorf("conversion checkpoint %s is corrupt; original file preserved: invalid failed write receipt", s.checkpointPath)
				return s.loadErr
			}
			if _, succeeded := receipt.Succeeded[bvid]; succeeded {
				s.loadErr = fmt.Errorf("conversion checkpoint %s is corrupt; original file preserved: conflicting write receipts", s.checkpointPath)
				return s.loadErr
			}
		}
		document.Writes[key] = receipt
	}
	s.document = document
	return nil
}

func (s *conversionState) migrateAllLegacyLocked() error {
	if s.target != music2bb.TargetBilibili {
		return nil
	}
	legacyDir := filepath.Join(s.configDir, "conversions", "v1")
	entries, err := os.ReadDir(legacyDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read legacy conversions %s: %w", legacyDir, err)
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
		candidate := &conversionState{
			now: s.now, configDir: s.configDir, rawURL: s.rawURL, target: music2bb.TargetBilibili, playlistID: id,
			checkpointPath:       filepath.Join(s.configDir, "conversions", "v2", string(music2bb.TargetBilibili), id+".json"),
			decisionsDir:         filepath.Join(s.configDir, "decisions", "v2", string(music2bb.TargetBilibili)),
			legacyCheckpointPath: filepath.Join(legacyDir, id+".json"), legacyDecisionsDir: filepath.Join(s.configDir, "decisions", "v1"),
		}
		candidate.fingerprint = s.fingerprint
		if id != s.playlistID {
			if payload, readErr := os.ReadFile(candidate.legacyCheckpointPath); readErr == nil {
				var identity struct {
					SourceURL string `json:"sourceURL"`
				}
				if decodeErr := decodeStateJSON(payload, &identity); decodeErr == nil {
					candidate.rawURL = identity.SourceURL
				}
			}
		}
		if err := candidate.migrateLegacyLocked(); err != nil {
			return err
		}
	}
	return s.migrateLegacyDecisionsLocked()
}

func (s *conversionState) migrateLegacyLocked() error {
	if s.target != music2bb.TargetBilibili {
		return nil
	}
	legacyPayload, legacyErr := os.ReadFile(s.legacyCheckpointPath)
	journalPath := strings.TrimSuffix(s.legacyCheckpointPath, ".json") + ".journal"
	journalExists := false
	if _, err := os.Stat(journalPath); err == nil {
		journalExists = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect legacy conversion journal %s while migrating to %s: %w", journalPath, s.checkpointPath, err)
	}
	if legacyErr == nil || journalExists {
		legacy := newCheckpointDocument(s.playlistID, s.rawURL)
		legacy.Version = 1
		legacy.Target = ""
		if legacyErr == nil {
			if err := decodeStateJSON(legacyPayload, &legacy); err != nil || legacy.Version != 1 || legacy.PlaylistID != s.playlistID || legacy.Songs == nil {
				if err == nil {
					err = errors.New("schema or playlist identity mismatch")
				}
				return fmt.Errorf("legacy conversion checkpoint %s is corrupt; source and destination %s preserved: %w", s.legacyCheckpointPath, s.checkpointPath, err)
			}
		} else if !errors.Is(legacyErr, fs.ErrNotExist) {
			return fmt.Errorf("read legacy conversion checkpoint %s while migrating to %s: %w", s.legacyCheckpointPath, s.checkpointPath, legacyErr)
		}
		if legacy.Writes == nil {
			legacy.Writes = make(map[string]favoriteWriteReceipt)
		}
		if journalExists {
			if err := replayLegacyJournal(journalPath, &legacy); err != nil {
				return fmt.Errorf("legacy conversion journal %s is corrupt; source and destination %s preserved: %w", journalPath, s.checkpointPath, err)
			}
		}
		migrated := s.newDocument()
		if payload, err := os.ReadFile(s.checkpointPath); err == nil {
			if err := decodeStateJSON(payload, &migrated); err != nil || migrated.Version != conversionStateVersion || migrated.Target != s.target || migrated.PlaylistID != s.playlistID || migrated.Songs == nil {
				if err == nil {
					err = errors.New("schema or target identity mismatch")
				}
				return fmt.Errorf("destination conversion checkpoint %s conflicts with legacy source %s; both preserved: %w", s.checkpointPath, s.legacyCheckpointPath, err)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("read destination conversion checkpoint %s while migrating %s: %w", s.checkpointPath, s.legacyCheckpointPath, err)
		}
		mergeLegacyCheckpoint(&migrated, legacy)
		if err := writeStateJSON(s.checkpointPath, migrated); err != nil {
			return fmt.Errorf("migrate legacy conversion checkpoint %s to %s: %w", s.legacyCheckpointPath, s.checkpointPath, err)
		}
		if err := validateMigratedCheckpoint(s.checkpointPath, s.target, s.playlistID); err != nil {
			return fmt.Errorf("verify migrated conversion checkpoint %s from %s; both preserved: %w", s.checkpointPath, s.legacyCheckpointPath, err)
		}
		if err := s.migrateLegacyDecisionsLocked(); err != nil {
			return err
		}
		if legacyErr == nil {
			if err := os.Remove(s.legacyCheckpointPath); err != nil {
				return fmt.Errorf("remove migrated legacy checkpoint %s after verifying %s: %w", s.legacyCheckpointPath, s.checkpointPath, err)
			}
		}
		if journalExists {
			if err := os.Remove(journalPath); err != nil {
				return fmt.Errorf("remove migrated legacy journal %s after verifying %s: %w", journalPath, s.checkpointPath, err)
			}
		}
		return nil
	}
	return s.migrateLegacyDecisionsLocked()
}

func mergeLegacyCheckpoint(destination *conversionCheckpoint, legacy conversionCheckpoint) {
	if destination.MatchFingerprint == nil && legacy.MatchFingerprint != nil {
		fingerprint := *legacy.MatchFingerprint
		destination.MatchFingerprint = &fingerprint
	}
	if destination.Songs == nil {
		destination.Songs = make(map[string]checkpointSong)
	}
	for sourceID, entry := range legacy.Songs {
		// A missing v1 fingerprint invalidates automatic results, but manual
		// decisions and all receipts remain durable.
		if legacy.MatchFingerprint == nil && !entry.ManualDecision {
			continue
		}
		current, ok := destination.Songs[sourceID]
		if !ok || entry.UpdatedAt.After(current.UpdatedAt) {
			destination.Songs[sourceID] = entry
		}
	}
	if destination.Writes == nil {
		destination.Writes = make(map[string]favoriteWriteReceipt)
	}
	for key, legacyReceipt := range legacy.Writes {
		current := destination.Writes[key]
		if current.CollectionID == "" {
			id := legacyReceipt.CollectionID
			if id == "" && legacyReceipt.FavoriteID > 0 {
				id = strconv.FormatInt(legacyReceipt.FavoriteID, 10)
			}
			current = favoriteWriteReceipt{CollectionID: id, FavoriteID: legacyReceipt.FavoriteID, Succeeded: make(map[string]time.Time), Failed: make(map[string]failedWriteReceipt)}
		}
		if current.Succeeded == nil {
			current.Succeeded = make(map[string]time.Time)
		}
		if current.Failed == nil {
			current.Failed = make(map[string]failedWriteReceipt)
		}
		for id, at := range legacyReceipt.Succeeded {
			failed, failedOK := current.Failed[id]
			succeededAt, succeededOK := current.Succeeded[id]
			if (!succeededOK || at.After(succeededAt)) && (!failedOK || !failed.UpdatedAt.After(at)) {
				current.Succeeded[id] = at
				delete(current.Failed, id)
			}
		}
		for id, failure := range legacyReceipt.Failed {
			succeededAt, succeededOK := current.Succeeded[id]
			currentFailure, failedOK := current.Failed[id]
			if succeededOK && !failure.UpdatedAt.After(succeededAt) {
				continue
			}
			if !failedOK || failure.UpdatedAt.After(currentFailure.UpdatedAt) {
				current.Failed[id] = failure
				delete(current.Succeeded, id)
			}
		}
		destination.Writes[key] = current
	}
	if legacy.UpdatedAt.After(destination.UpdatedAt) {
		destination.UpdatedAt = legacy.UpdatedAt
	}
}

func replayLegacyJournal(filename string, doc *conversionCheckpoint) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	for {
		var entry legacyJournalEntry
		if err := decoder.Decode(&entry); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		switch entry.Kind {
		case "song":
			var value checkpointSong
			if err := json.Unmarshal(entry.Data, &value); err != nil || value.SourceID == "" || value.UpdatedAt.IsZero() {
				if err == nil {
					err = errors.New("invalid song entry")
				}
				return err
			}
			current, ok := doc.Songs[value.SourceID]
			if !ok || value.UpdatedAt.After(current.UpdatedAt) {
				doc.Songs[value.SourceID] = value
			}
		case "delete_song":
			var sourceID string
			if err := json.Unmarshal(entry.Data, &sourceID); err != nil || sourceID == "" {
				if err == nil {
					err = errors.New("invalid deleted song")
				}
				return err
			}
			delete(doc.Songs, sourceID)
		case "write":
			var delta legacyWriteDelta
			if err := json.Unmarshal(entry.Data, &delta); err != nil || delta.FavoriteID <= 0 || strings.TrimSpace(delta.BVID) == "" || delta.UpdatedAt.IsZero() {
				if err == nil {
					err = errors.New("invalid write receipt")
				}
				return err
			}
			key := fmt.Sprint(delta.FavoriteID)
			receipt := doc.Writes[key]
			if receipt.CollectionID == "" {
				receipt = favoriteWriteReceipt{CollectionID: key, FavoriteID: delta.FavoriteID, Succeeded: make(map[string]time.Time), Failed: make(map[string]failedWriteReceipt)}
			}
			if receipt.Succeeded == nil {
				receipt.Succeeded = make(map[string]time.Time)
			}
			if receipt.Failed == nil {
				receipt.Failed = make(map[string]failedWriteReceipt)
			}
			if delta.Succeeded {
				receipt.Succeeded[delta.BVID] = delta.UpdatedAt
				delete(receipt.Failed, delta.BVID)
			} else {
				if at, ok := receipt.Succeeded[delta.BVID]; !ok || delta.UpdatedAt.After(at) {
					receipt.Failed[delta.BVID] = failedWriteReceipt{Reason: delta.Reason, UpdatedAt: delta.UpdatedAt}
					delete(receipt.Succeeded, delta.BVID)
				}
			}
			doc.Writes[key] = receipt
		default:
			return fmt.Errorf("unknown journal entry %q", entry.Kind)
		}
	}
}

func (s *conversionState) migrateLegacyDecisionsLocked() error {
	entries, err := os.ReadDir(s.legacyDecisionsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read legacy decisions %s while migrating to %s: %w", s.legacyDecisionsDir, s.decisionsDir, err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		source := filepath.Join(s.legacyDecisionsDir, entry.Name())
		payload, err := os.ReadFile(source)
		if err != nil {
			return fmt.Errorf("read legacy decision %s: %w", source, err)
		}
		var legacy manualDecision
		if err := decodeStateJSON(payload, &legacy); err != nil || legacy.Version != 1 || legacy.SourceID == "" || (legacy.Kind != "select" && legacy.Kind != "skip") || (legacy.Kind == "select" && legacy.Video == nil) || legacy.UpdatedAt.IsZero() {
			if err == nil {
				err = errors.New("schema or source identity mismatch")
			}
			return fmt.Errorf("legacy manual decision %s is corrupt; source and destination %s preserved: %w", source, s.decisionsDir, err)
		}
		destination := filepath.Join(s.decisionsDir, entry.Name())
		legacy.Version, legacy.Target = conversionStateVersion, s.target
		selected := legacy
		if currentPayload, err := os.ReadFile(destination); err == nil {
			var current manualDecision
			if err := decodeStateJSON(currentPayload, &current); err != nil || current.Version != conversionStateVersion || current.Target != s.target || current.SourceID != legacy.SourceID {
				if err == nil {
					err = errors.New("schema or target identity mismatch")
				}
				return fmt.Errorf("destination manual decision %s conflicts with legacy source %s; both preserved: %w", destination, source, err)
			}
			if !legacy.UpdatedAt.After(current.UpdatedAt) {
				selected = current
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("read destination manual decision %s: %w", destination, err)
		}
		if err := writeStateJSON(destination, selected); err != nil {
			return fmt.Errorf("migrate legacy manual decision %s to %s: %w", source, destination, err)
		}
		verify, err := os.ReadFile(destination)
		if err != nil {
			return err
		}
		var checked manualDecision
		if err := decodeStateJSON(verify, &checked); err != nil || checked.Version != conversionStateVersion || checked.Target != s.target || checked.SourceID != legacy.SourceID {
			if err == nil {
				err = errors.New("identity verification failed")
			}
			return fmt.Errorf("verify migrated manual decision %s from %s; both preserved: %w", destination, source, err)
		}
		if err := os.Remove(source); err != nil {
			return fmt.Errorf("remove migrated legacy decision %s after verifying %s: %w", source, destination, err)
		}
	}
	return nil
}

func validateMigratedCheckpoint(filename string, target music2bb.TargetPlatform, playlistID string) error {
	payload, err := os.ReadFile(filename)
	if err != nil {
		return err
	}
	var document conversionCheckpoint
	if err := decodeStateJSON(payload, &document); err != nil {
		return err
	}
	if document.Version != conversionStateVersion || document.Target != target || document.PlaylistID != playlistID || document.Songs == nil || document.Writes == nil {
		return errors.New("schema or target identity mismatch")
	}
	return nil
}

func (s *conversionState) applyMatchFingerprintLocked() error {
	if s.fingerprint.SHA256 == "" {
		return nil
	}
	if s.document.MatchFingerprint != nil && *s.document.MatchFingerprint == s.fingerprint {
		return nil
	}
	for sourceID, entry := range s.document.Songs {
		if !entry.ManualDecision {
			delete(s.document.Songs, sourceID)
		}
	}
	fingerprint := s.fingerprint
	s.document.MatchFingerprint = &fingerprint
	s.document.UpdatedAt = s.now().UTC()
	return writeStateJSON(s.checkpointPath, s.document)
}

func (s *conversionState) loadDecisionLocked(sourceID string) (manualDecision, bool, error) {
	path := s.decisionPath(sourceID)
	payload, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return manualDecision{}, false, nil
	}
	if err != nil {
		return manualDecision{}, false, fmt.Errorf("read manual decision: %w", err)
	}
	var decision manualDecision
	if err := decodeStateJSON(payload, &decision); err != nil || decision.Version != conversionStateVersion || decision.Target != s.target || decision.SourceID != sourceID || (decision.Kind != "select" && decision.Kind != "skip") || (decision.Kind == "select" && decision.Video == nil) || decision.UpdatedAt.IsZero() {
		if err == nil {
			err = errors.New("schema or source identity mismatch")
		}
		return manualDecision{}, false, fmt.Errorf("manual decision %s is corrupt; original file preserved: %w", path, err)
	}
	return decision, true, nil
}

func (s *conversionState) decisionFresh(decision manualDecision) bool {
	return s.now().Sub(decision.UpdatedAt) < manualDecisionTTL
}

func (s *conversionState) decisionPath(sourceID string) string {
	digest := sha256.Sum256([]byte(sourceID))
	return filepath.Join(s.decisionsDir, hex.EncodeToString(digest[:])+".json")
}

func newCheckpointDocument(playlistID, rawURL string, fingerprints ...matchFingerprint) conversionCheckpoint {
	document := conversionCheckpoint{
		Version: conversionStateVersion, Target: music2bb.TargetBilibili, PlaylistID: playlistID, SourceURL: rawURL,
		Songs: make(map[string]checkpointSong), Writes: make(map[string]favoriteWriteReceipt),
	}
	if len(fingerprints) != 0 && fingerprints[0].SHA256 != "" {
		fingerprint := fingerprints[0]
		document.MatchFingerprint = &fingerprint
	}
	return document
}

func (s *conversionState) newDocument() conversionCheckpoint {
	document := newCheckpointDocument(s.playlistID, s.rawURL, s.fingerprint)
	document.Target = s.target
	return document
}

func checkpointOutcomeReusable(outcome music2bb.MatchResult) bool {
	return outcome.SearchStatus == music2bb.SearchStatusCompleted
}

func outcomeFromDecision(song music2bb.Song, decision manualDecision) music2bb.MatchResult {
	outcome := music2bb.MatchResult{
		Song: songWithStableID(song), NeedsReview: false, ReviewReason: music2bb.ReviewNone,
		SearchStatus: music2bb.SearchStatusCompleted,
	}
	if decision.Kind == "skip" {
		return outcome
	}
	video := *decision.Video
	video.Tags = append([]string(nil), decision.Video.Tags...)
	outcome.Video = &video
	outcome.Score = 999
	outcome.Matched = true
	outcome.HasSelection = true
	outcome.ManualOverride = true
	candidate := outcome
	candidate.Candidates = nil
	outcome.Candidates = []music2bb.MatchResult{candidate}
	return outcome
}

func stableSongID(song music2bb.Song) string { return song.StableSourceID() }

func songWithStableID(song music2bb.Song) music2bb.Song {
	song.SourceID = stableSongID(song)
	return song
}

func normalizedPlaylistID(rawURL string) string {
	return statecontract.PlaylistID(rawURL)
}

func decodeStateJSON(payload []byte, target any) error {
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

func writeStateJSON(destination string, value any) error {
	payload, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode persistent conversion state: %w", err)
	}
	payload = append(payload, '\n')
	dir := filepath.Dir(destination)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create persistent state directory: %w", err)
	}
	temporary, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create persistent state temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(payload); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, destination); err != nil {
		return fmt.Errorf("replace persistent state: %w", err)
	}
	directory, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open persistent state directory for sync: %w", err)
	}
	if err := directory.Sync(); err != nil {
		directory.Close()
		return fmt.Errorf("sync persistent state directory: %w", err)
	}
	if err := directory.Close(); err != nil {
		return fmt.Errorf("close persistent state directory: %w", err)
	}
	return nil
}
