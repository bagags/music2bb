// Package statecontract defines the shared target-aware persistent-state
// identity and layout contract used by music2bb frontends.
package statecontract

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path"
	"path/filepath"
	"strings"
)

const Version = 2

func CheckpointPath(configDir, target, playlistID string) string {
	return filepath.Join(configDir, "conversions", "v2", target, playlistID+".json")
}

func JournalPath(configDir, target, playlistID string) string {
	return filepath.Join(configDir, "conversions", "v2", target, playlistID+".journal")
}

func DecisionsDir(configDir, target string) string {
	return filepath.Join(configDir, "decisions", "v2", target)
}

func LegacyCheckpointPath(configDir, playlistID string) string {
	return filepath.Join(configDir, "conversions", "v1", playlistID+".json")
}

func LegacyJournalPath(configDir, playlistID string) string {
	return filepath.Join(configDir, "conversions", "v1", playlistID+".journal")
}

func LegacyDecisionsDir(configDir string) string { return filepath.Join(configDir, "decisions", "v1") }
func ConversionsRoot(configDir string) string    { return filepath.Join(configDir, "conversions") }
func DecisionsRoot(configDir string) string      { return filepath.Join(configDir, "decisions") }

// PlaylistID canonicalizes provider share links before hashing.
func PlaylistID(rawURL string) string {
	canonical := strings.TrimSpace(rawURL)
	if parsed, err := url.Parse(canonical); err == nil && parsed.Host != "" {
		if id := providerID(parsed); id != "" {
			canonical = id
		} else {
			parsed.Scheme, parsed.Host, parsed.Fragment, parsed.Path = strings.ToLower(parsed.Scheme), strings.ToLower(parsed.Host), "", path.Clean(parsed.Path)
			query := parsed.Query()
			for key := range query {
				lower := strings.ToLower(key)
				if strings.HasPrefix(lower, "utm_") || lower == "spm_id_from" || lower == "share_source" {
					query.Del(key)
				}
			}
			parsed.RawQuery = query.Encode()
			canonical = parsed.String()
		}
	}
	digest := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(digest[:])
}

func providerID(parsed *url.URL) string {
	host := strings.ToLower(parsed.Hostname())
	if host == "music.apple.com" || strings.HasSuffix(host, ".music.apple.com") {
		for _, segment := range strings.Split(parsed.Path, "/") {
			if strings.HasPrefix(segment, "pl.") {
				return "applemusic:" + segment
			}
		}
	}
	if host == "kugou.com" || strings.HasSuffix(host, ".kugou.com") {
		id := parsed.Query().Get("specialid")
		if id == "" || id == "-2147483648" {
			id = parsed.Query().Get("global_specialid")
		}
		if id != "" {
			return "kugou:" + id
		}
	}
	return ""
}
