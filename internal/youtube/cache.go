package youtube

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/bagags/music2bb-go/internal/service"
)

const searchCacheVersion = 1

var (
	positiveCacheTTL = 7 * 24 * time.Hour
	negativeCacheTTL = time.Hour
)

type SearchCacheKey struct {
	Query             string `json:"query"`
	Cursor            string `json:"cursor,omitempty"`
	PageSize          int    `json:"pageSize"`
	RegionCode        string `json:"regionCode,omitempty"`
	RelevanceLanguage string `json:"relevanceLanguage,omitempty"`
	SafeSearch        string `json:"safeSearch"`
}

type SearchCacheEntry struct {
	Key        SearchCacheKey       `json:"key"`
	Items      []service.TargetItem `json:"items"`
	NextCursor string               `json:"nextCursor,omitempty"`
	StoredAt   time.Time            `json:"storedAt"`
}

type SearchCache interface {
	Get(context.Context, SearchCacheKey) (SearchCacheEntry, bool, error)
	Put(context.Context, SearchCacheEntry) error
}

type fileSearchCache struct {
	dir string
	mu  sync.Mutex
}

type cacheDocument struct {
	Version int              `json:"version"`
	Entry   SearchCacheEntry `json:"entry"`
}

func NewFileSearchCache(dir string) SearchCache {
	return &fileSearchCache{dir: filepath.Clean(dir)}
}

func (c *fileSearchCache) Get(ctx context.Context, key SearchCacheKey) (SearchCacheEntry, bool, error) {
	if err := ctx.Err(); err != nil {
		return SearchCacheEntry{}, false, err
	}
	path, err := c.path(key)
	if err != nil {
		return SearchCacheEntry{}, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	payload, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return SearchCacheEntry{}, false, nil
	}
	if err != nil {
		return SearchCacheEntry{}, false, fmt.Errorf("read YouTube search cache: %w", err)
	}
	var document cacheDocument
	if err := json.Unmarshal(payload, &document); err != nil || document.Version != searchCacheVersion || !reflect.DeepEqual(document.Entry.Key, key) || document.Entry.StoredAt.IsZero() {
		if renameErr := os.Rename(path, path+".corrupt-"+time.Now().UTC().Format("20060102T150405.000000000Z")); renameErr != nil {
			return SearchCacheEntry{}, false, fmt.Errorf("quarantine corrupt YouTube search cache: %w", renameErr)
		}
		return SearchCacheEntry{}, false, nil
	}
	return cloneSearchCacheEntry(document.Entry), true, nil
}

func (c *fileSearchCache) Put(ctx context.Context, entry SearchCacheEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := c.path(entry.Key)
	if err != nil {
		return err
	}
	payload, err := json.MarshalIndent(cacheDocument{Version: searchCacheVersion, Entry: cloneSearchCacheEntry(entry)}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode YouTube search cache: %w", err)
	}
	payload = append(payload, '\n')
	c.mu.Lock()
	defer c.mu.Unlock()
	return atomicWrite(path, payload, 0o600)
}

func (c *fileSearchCache) path(key SearchCacheKey) (string, error) {
	if c == nil || c.dir == "" || c.dir == "." {
		return "", errors.New("YouTube search cache directory is required")
	}
	payload, err := json.Marshal(key)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return filepath.Join(c.dir, hex.EncodeToString(digest[:])+".json"), nil
}

func cacheFresh(entry SearchCacheEntry, now time.Time) bool {
	ttl := positiveCacheTTL
	if len(entry.Items) == 0 {
		ttl = negativeCacheTTL
	}
	age := now.Sub(entry.StoredAt)
	return !entry.StoredAt.IsZero() && age >= 0 && age < ttl
}

func cloneSearchCacheEntry(entry SearchCacheEntry) SearchCacheEntry {
	entry.Items = cloneItems(entry.Items)
	return entry
}

func cloneItems(items []service.TargetItem) []service.TargetItem {
	result := make([]service.TargetItem, len(items))
	copy(result, items)
	for index := range result {
		result[index].Tags = append([]string(nil), result[index].Tags...)
	}
	return result
}

func atomicWrite(path string, payload []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("secure state directory: %w", err)
	}
	temporary, err := os.CreateTemp(dir, ".music2bb-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(mode); err != nil {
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
	return os.Rename(temporaryPath, path)
}

type cacheMissError struct{}

func (cacheMissError) Error() string         { return "YouTube search cache miss" }
func (cacheMissError) SearchCacheMiss() bool { return true }
