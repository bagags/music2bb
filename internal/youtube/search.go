package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bagags/music2bb-go/internal/service"
)

const defaultAPIBase = "https://www.googleapis.com/youtube/v3"

type Config struct {
	APIKey            string
	OAuthClientJSON   []byte
	RegionCode        string
	RelevanceLanguage string
	SafeSearch        string
	HTTP              *http.Client
	BaseURL           string
	Cache             SearchCache
	CredentialStore   CredentialStore
	OpenBrowser       func(string) error
	Now               func() time.Time
	Sleep             func(context.Context, time.Duration) error
	Listen            func(string, string) (net.Listener, error)
}

type Client struct {
	apiKey            string
	oauthClientJSON   []byte
	regionCode        string
	relevanceLanguage string
	safeSearch        string
	http              *http.Client
	baseURL           string
	cache             SearchCache
	credentials       CredentialStore
	openBrowser       func(string) error
	now               func() time.Time
	sleep             func(context.Context, time.Duration) error
	listen            func(string, string) (net.Listener, error)
	authMu            sync.RWMutex
	authHTTP          *http.Client
	searchMu          sync.Mutex
	inflight          map[SearchCacheKey]*searchFlight
}

type searchFlight struct {
	done   chan struct{}
	result service.TargetSearchResponse
	err    error
}

func New(config Config) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
	if base == "" {
		base = defaultAPIBase
	}
	httpClient := config.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	safeSearch := strings.TrimSpace(config.SafeSearch)
	if safeSearch == "" {
		safeSearch = "moderate"
	}
	if safeSearch != "none" && safeSearch != "moderate" && safeSearch != "strict" {
		return nil, inputError("configure", fmt.Sprintf("unknown YouTube safe-search policy %q", safeSearch))
	}
	sleep := config.Sleep
	if sleep == nil {
		sleep = func(ctx context.Context, delay time.Duration) error {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		}
	}
	return &Client{
		apiKey: strings.TrimSpace(config.APIKey), oauthClientJSON: append([]byte(nil), config.OAuthClientJSON...),
		regionCode: strings.TrimSpace(config.RegionCode), relevanceLanguage: strings.TrimSpace(config.RelevanceLanguage), safeSearch: safeSearch,
		http: httpClient, baseURL: base, cache: config.Cache, credentials: config.CredentialStore,
		openBrowser: config.OpenBrowser, now: now, sleep: sleep, listen: config.Listen,
		inflight: make(map[SearchCacheKey]*searchFlight),
	}, nil
}

func (c *Client) Search(ctx context.Context, request service.SearchRequest) (service.TargetSearchResponse, error) {
	if err := ctx.Err(); err != nil {
		return service.TargetSearchResponse{}, err
	}
	query := strings.TrimSpace(request.Keyword)
	if query == "" {
		return service.TargetSearchResponse{}, inputError("search", "query is required")
	}
	if c.apiKey == "" {
		return service.TargetSearchResponse{}, inputError("search", "YouTube API key is required; set MUSIC2BB_YOUTUBE_API_KEY or Config.YouTube.APIKey")
	}
	if request.Identity != "" && request.Identity != service.SearchIdentityPublic {
		return service.TargetSearchResponse{}, inputError("search", fmt.Sprintf("YouTube search requires identity %q", service.SearchIdentityPublic))
	}
	pageSize := request.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 50 {
		pageSize = 50
	}
	key := SearchCacheKey{Query: query, Cursor: request.Cursor, PageSize: pageSize, RegionCode: c.regionCode, RelevanceLanguage: c.relevanceLanguage, SafeSearch: c.safeSearch}
	if request.CachePolicy == service.SearchCacheDefault && c.cache != nil {
		entry, ok, err := c.cache.Get(ctx, key)
		if err != nil {
			return service.TargetSearchResponse{}, networkError("search cache", err)
		}
		if ok && cacheFresh(entry, c.now()) {
			return service.TargetSearchResponse{Items: cloneItems(entry.Items), NextCursor: entry.NextCursor, CacheHit: true}, nil
		}
	}
	if request.CacheOnly {
		return service.TargetSearchResponse{}, cacheMissError{}
	}
	if request.CachePolicy == service.SearchCacheDefault {
		c.searchMu.Lock()
		if flight := c.inflight[key]; flight != nil {
			c.searchMu.Unlock()
			select {
			case <-ctx.Done():
				return service.TargetSearchResponse{}, ctx.Err()
			case <-flight.done:
				result := flight.result
				result.Items = cloneItems(result.Items)
				if flight.err == nil {
					result.RemoteRequest, result.CacheHit = false, false
				}
				return result, flight.err
			}
		}
		flight := &searchFlight{done: make(chan struct{})}
		c.inflight[key] = flight
		c.searchMu.Unlock()
		result, err := c.searchAndStore(ctx, key, query, request.Cursor, pageSize, request.CachePolicy)
		c.searchMu.Lock()
		flight.result, flight.err = result, err
		delete(c.inflight, key)
		close(flight.done)
		c.searchMu.Unlock()
		return result, err
	}
	return c.searchAndStore(ctx, key, query, request.Cursor, pageSize, request.CachePolicy)
}

func (c *Client) searchAndStore(ctx context.Context, key SearchCacheKey, query, cursor string, pageSize int, policy service.SearchCachePolicy) (service.TargetSearchResponse, error) {
	items, next, err := c.searchRemote(ctx, query, cursor, pageSize)
	result := service.TargetSearchResponse{Items: cloneItems(items), NextCursor: next, RemoteRequest: true}
	if err != nil {
		return result, err
	}
	if policy != service.SearchCacheBypass && c.cache != nil {
		_ = c.cache.Put(ctx, SearchCacheEntry{Key: key, Items: items, NextCursor: next, StoredAt: c.now()})
	}
	return result, nil
}

type searchListResponse struct {
	NextPageToken string `json:"nextPageToken"`
	Items         []struct {
		ID struct {
			VideoID string `json:"videoId"`
		} `json:"id"`
	} `json:"items"`
}

type videoListResponse struct {
	Items []videoResource `json:"items"`
}

type videoResource struct {
	ID      string `json:"id"`
	Snippet struct {
		ChannelID    string   `json:"channelId"`
		ChannelTitle string   `json:"channelTitle"`
		Title        string   `json:"title"`
		Description  string   `json:"description"`
		Tags         []string `json:"tags"`
	} `json:"snippet"`
	ContentDetails struct {
		Duration string `json:"duration"`
	} `json:"contentDetails"`
	Statistics struct {
		ViewCount    string `json:"viewCount"`
		LikeCount    string `json:"likeCount"`
		CommentCount string `json:"commentCount"`
	} `json:"statistics"`
}

func (c *Client) searchRemote(ctx context.Context, query, cursor string, pageSize int) ([]service.TargetItem, string, error) {
	params := url.Values{
		"part": {"snippet"}, "type": {"video"}, "order": {"relevance"}, "maxResults": {strconv.Itoa(pageSize)},
		"q": {query}, "safeSearch": {c.safeSearch}, "key": {c.apiKey},
	}
	if cursor != "" {
		params.Set("pageToken", cursor)
	}
	if c.regionCode != "" {
		params.Set("regionCode", c.regionCode)
	}
	if c.relevanceLanguage != "" {
		params.Set("relevanceLanguage", c.relevanceLanguage)
	}
	var search searchListResponse
	if err := c.getJSON(ctx, c.http, "search", "/search", params, &search); err != nil {
		return nil, "", err
	}
	ids := make([]string, 0, len(search.Items))
	seen := make(map[string]struct{}, len(search.Items))
	for _, value := range search.Items {
		id := strings.TrimSpace(value.ID.VideoID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return []service.TargetItem{}, search.NextPageToken, nil
	}
	params = url.Values{"part": {"snippet,contentDetails,statistics"}, "id": {strings.Join(ids, ",")}, "key": {c.apiKey}}
	var details videoListResponse
	if err := c.getJSON(ctx, c.http, "video details", "/videos", params, &details); err != nil {
		return nil, "", err
	}
	byID := make(map[string]videoResource, len(details.Items))
	for _, item := range details.Items {
		byID[item.ID] = item
	}
	result := make([]service.TargetItem, 0, len(ids))
	for _, id := range ids {
		item, ok := byID[id]
		if !ok {
			continue
		}
		result = append(result, targetItem(item))
	}
	return result, search.NextPageToken, nil
}

func (c *Client) ItemDetail(ctx context.Context, id string) (service.TargetItem, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return service.TargetItem{}, inputError("item detail", "video ID is required")
	}
	if c.apiKey == "" {
		return service.TargetItem{}, inputError("item detail", "YouTube API key is required; set MUSIC2BB_YOUTUBE_API_KEY or Config.YouTube.APIKey")
	}
	params := url.Values{"part": {"snippet,contentDetails,statistics"}, "id": {id}, "key": {c.apiKey}}
	var response videoListResponse
	if err := c.getJSON(ctx, c.http, "item detail", "/videos", params, &response); err != nil {
		return service.TargetItem{}, err
	}
	if len(response.Items) == 0 {
		return service.TargetItem{}, inputError("item detail", fmt.Sprintf("YouTube video %q was not found", id))
	}
	return targetItem(response.Items[0]), nil
}

func targetItem(value videoResource) service.TargetItem {
	return service.TargetItem{
		Platform: service.TargetYouTube, ID: value.ID, Title: value.Snippet.Title, Creator: value.Snippet.ChannelTitle,
		ChannelID: value.Snippet.ChannelID, Duration: formatDuration(value.ContentDetails.Duration),
		PlayCount: parseCount(value.Statistics.ViewCount), LikeCount: parseCount(value.Statistics.LikeCount), CommentCount: parseCount(value.Statistics.CommentCount),
		Description: value.Snippet.Description, Tags: append([]string(nil), value.Snippet.Tags...),
	}
}

func parseCount(value string) int64 { number, _ := strconv.ParseInt(value, 10, 64); return number }

func formatDuration(value string) string {
	if !strings.HasPrefix(value, "P") {
		return value
	}
	value = strings.TrimPrefix(value, "P")
	days := int64(0)
	if before, after, ok := strings.Cut(value, "D"); ok {
		days, _ = strconv.ParseInt(before, 10, 64)
		value = after
	}
	value = strings.TrimPrefix(value, "T")
	var hours, minutes, seconds int64
	for _, unit := range []struct {
		marker byte
		target *int64
	}{{'H', &hours}, {'M', &minutes}, {'S', &seconds}} {
		if index := strings.IndexByte(value, unit.marker); index >= 0 {
			*unit.target, _ = strconv.ParseInt(value[:index], 10, 64)
			value = value[index+1:]
		}
	}
	hours += days * 24
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}

func (c *Client) getJSON(ctx context.Context, client *http.Client, operation, path string, params url.Values, target any) error {
	endpoint := c.baseURL + path + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return networkError(operation, err)
	}
	response, err := client.Do(req)
	if err != nil {
		return networkError(operation, redactError(err, c.apiKey))
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return redactError(decodeAPIError(operation, response), c.apiKey)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 8<<20))
	if err := decoder.Decode(target); err != nil {
		return networkError(operation, err)
	}
	return nil
}

func (c *Client) CloseIdleConnections() {
	if c == nil {
		return
	}
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
	c.authMu.RLock()
	defer c.authMu.RUnlock()
	if c != nil && c.authHTTP != nil {
		c.authHTTP.CloseIdleConnections()
	}
}

func redactError(err error, secret string) error {
	if err == nil {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if secret == "" {
		return err
	}
	var operation *service.OperationError
	if errors.As(err, &operation) {
		clone := *operation
		clone.Message = strings.ReplaceAll(clone.Message, secret, "[REDACTED]")
		if clone.Err != nil {
			clone.Err = redactError(clone.Err, secret)
		}
		return &clone
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "[REDACTED]"))
}
