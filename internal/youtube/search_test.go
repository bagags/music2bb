package youtube

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bagags/music2bb-go/internal/service"
)

func TestSearchEnrichesInSearchOrderAndCachesCursor(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	requests := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		requests = append(requests, request.URL.Path+"?"+request.URL.RawQuery)
		mu.Unlock()
		switch request.URL.Path {
		case "/search":
			query := request.URL.Query()
			for key, want := range map[string]string{"part": "snippet", "type": "video", "order": "relevance", "maxResults": "50", "q": "work", "pageToken": "opaque", "regionCode": "US", "relevanceLanguage": "en", "safeSearch": "strict", "key": "secret-key"} {
				if got := query.Get(key); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
			fmt.Fprint(writer, `{"nextPageToken":"next","items":[{"id":{"videoId":"second"}},{"id":{"videoId":"missing"}},{"id":{"videoId":"first"}}]}`)
		case "/videos":
			if got := request.URL.Query().Get("id"); got != "second,missing,first" {
				t.Errorf("id = %q", got)
			}
			if got := request.URL.Query().Get("part"); got != "snippet,contentDetails,statistics" {
				t.Errorf("part = %q", got)
			}
			fmt.Fprint(writer, `{"items":[{"id":"first","snippet":{"channelId":"channel-1","channelTitle":"Creator 1","title":"First","description":"desc","tags":["a"]},"contentDetails":{"duration":"PT1H2M3S"},"statistics":{"viewCount":"100","likeCount":"10","commentCount":"2"}},{"id":"second","snippet":{"channelId":"channel-2","channelTitle":"Creator 2","title":"Second"},"contentDetails":{"duration":"PT4M5S"},"statistics":{"viewCount":"200","likeCount":"20","commentCount":"3"}}]}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	cache := NewFileSearchCache(t.TempDir())
	client, err := New(Config{APIKey: "secret-key", RegionCode: "US", RelevanceLanguage: "en", SafeSearch: "strict", HTTP: server.Client(), BaseURL: server.URL, Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	request := service.SearchRequest{Keyword: "work", Cursor: "opaque", PageSize: 99, Identity: service.SearchIdentityPublic}
	result, err := client.Search(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !result.RemoteRequest || result.CacheHit || result.NextCursor != "next" {
		t.Fatalf("metadata = %#v", result)
	}
	if len(result.Items) != 2 || result.Items[0].ID != "second" || result.Items[1].ID != "first" {
		t.Fatalf("items = %#v", result.Items)
	}
	if result.Items[1].Duration != "1:02:03" || result.Items[1].ChannelID != "channel-1" || result.Items[1].LikeCount != 10 || result.Items[1].CommentCount != 2 {
		t.Fatalf("enriched item = %#v", result.Items[1])
	}
	result.Items[0].Tags = append(result.Items[0].Tags, "mutated")
	cached, err := client.Search(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !cached.CacheHit || cached.RemoteRequest || len(requests) != 2 {
		t.Fatalf("cached result = %#v, requests=%d", cached, len(requests))
	}
	if len(cached.Items[0].Tags) != 0 {
		t.Fatalf("cache returned shared tags: %#v", cached.Items[0].Tags)
	}
}

func TestSearchCacheOnlyMissAndConfigurationRedaction(t *testing.T) {
	t.Parallel()
	client, err := New(Config{Cache: NewFileSearchCache(t.TempDir())})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Search(context.Background(), service.SearchRequest{Keyword: "song", Identity: service.SearchIdentityPublic})
	if service.CategoryOf(err) != service.ErrorInvalidInput || strings.Contains(err.Error(), "key=") {
		t.Fatalf("configuration error = %v", err)
	}

	client, _ = New(Config{APIKey: "top-secret", Cache: NewFileSearchCache(t.TempDir()), HTTP: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("request %s failed", request.URL.String())
	})}})
	_, err = client.Search(context.Background(), service.SearchRequest{Keyword: "song", Identity: service.SearchIdentityPublic})
	if err == nil || strings.Contains(err.Error(), "top-secret") || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("redacted error = %v", err)
	}

	client, _ = New(Config{APIKey: "key", Cache: NewFileSearchCache(t.TempDir())})
	_, err = client.Search(context.Background(), service.SearchRequest{Keyword: "uncached", Identity: service.SearchIdentityPublic, CacheOnly: true})
	var miss interface{ SearchCacheMiss() bool }
	if !errors.As(err, &miss) || !miss.SearchCacheMiss() {
		t.Fatalf("cache-only error = %v", err)
	}
}

func TestFileSearchCacheQuarantinesCorruption(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cache := NewFileSearchCache(dir).(*fileSearchCache)
	key := SearchCacheKey{Query: "q", PageSize: 20, SafeSearch: "moderate"}
	path, err := cache.path(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := cache.Get(context.Background(), key); err != nil || ok {
		t.Fatalf("get = ok %t, err %v", ok, err)
	}
	entries, err := filepathGlob(path + ".corrupt-*")
	if err != nil || len(entries) != 1 {
		t.Fatalf("quarantine = %v, %v", entries, err)
	}
}

func TestSearchHonorsCancellation(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		close(started)
		<-request.Context().Done()
	}))
	defer server.Close()
	client, err := New(Config{APIKey: "key", HTTP: server.Client(), BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := client.Search(ctx, service.SearchRequest{Keyword: "song", Identity: service.SearchIdentityPublic})
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func filepathGlob(pattern string) ([]string, error) { return filepath.Glob(pattern) }
