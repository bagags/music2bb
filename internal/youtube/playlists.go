package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bagags/music2bb-go/internal/service"
)

func (c *Client) ListCollections(ctx context.Context) ([]service.TargetCollection, error) {
	client, err := c.authenticatedClient()
	if err != nil {
		return nil, err
	}
	return c.listCollections(ctx, client)
}

func (c *Client) listCollections(ctx context.Context, client *http.Client) ([]service.TargetCollection, error) {
	result := make([]service.TargetCollection, 0)
	cursor := ""
	for {
		params := url.Values{"part": {"snippet,contentDetails,status"}, "mine": {"true"}, "maxResults": {"50"}}
		if cursor != "" {
			params.Set("pageToken", cursor)
		}
		var response struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				ID      string `json:"id"`
				Snippet struct {
					Title       string `json:"title"`
					Description string `json:"description"`
				} `json:"snippet"`
				ContentDetails struct {
					ItemCount int `json:"itemCount"`
				} `json:"contentDetails"`
				Status struct {
					PrivacyStatus string `json:"privacyStatus"`
				} `json:"status"`
			} `json:"items"`
		}
		if err := c.getJSON(ctx, client, "list collections", "/playlists", params, &response); err != nil {
			return nil, err
		}
		for _, value := range response.Items {
			result = append(result, service.TargetCollection{Platform: service.TargetYouTube, ID: value.ID, Title: value.Snippet.Title, Count: value.ContentDetails.ItemCount, ItemCount: value.ContentDetails.ItemCount, Privacy: service.CollectionPrivacy(value.Status.PrivacyStatus)})
		}
		cursor = response.NextPageToken
		if cursor == "" {
			return result, nil
		}
	}
}

func (c *Client) CreateCollection(ctx context.Context, request service.CreateCollectionRequest) (service.TargetCollection, error) {
	client, err := c.authenticatedClient()
	if err != nil {
		return service.TargetCollection{}, err
	}
	privacy := request.Privacy
	if privacy == "" {
		privacy = service.CollectionPrivacyPublic
		if request.Private {
			privacy = service.CollectionPrivacyPrivate
		}
	}
	before, err := c.listCollections(ctx, client)
	if err != nil {
		return service.TargetCollection{}, err
	}
	beforeIDs := make(map[string]struct{}, len(before))
	for _, value := range before {
		beforeIDs[value.ID] = struct{}{}
	}
	body := map[string]any{"snippet": map[string]any{"title": request.Title, "description": request.Intro}, "status": map[string]any{"privacyStatus": privacy}}
	for attempt := 0; attempt < 3; attempt++ {
		var response struct {
			ID      string `json:"id"`
			Snippet struct {
				Title string `json:"title"`
			} `json:"snippet"`
			Status struct {
				PrivacyStatus string `json:"privacyStatus"`
			} `json:"status"`
		}
		err := c.postJSONOnce(ctx, client, "create collection", "/playlists", url.Values{"part": {"snippet,status"}}, body, &response)
		if err == nil {
			return service.TargetCollection{Platform: service.TargetYouTube, ID: response.ID, Title: response.Snippet.Title, Privacy: service.CollectionPrivacy(response.Status.PrivacyStatus)}, nil
		}
		attemptErr := new(postAttemptError)
		if !errors.As(err, &attemptErr) || !attemptErr.ambiguous() {
			return service.TargetCollection{}, unwrapPostError(err)
		}
		collections, reconcileErr := c.listCollections(ctx, client)
		if reconcileErr != nil {
			return service.TargetCollection{}, unresolvedPostError("create collection", "playlist creation could not be reconciled safely", err, reconcileErr)
		}
		matches := make([]service.TargetCollection, 0, 1)
		for _, value := range collections {
			if _, existed := beforeIDs[value.ID]; !existed && value.Title == request.Title && value.Privacy == privacy {
				matches = append(matches, value)
			}
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		if len(matches) > 1 {
			return service.TargetCollection{}, &service.OperationError{Category: service.ErrorPartialWrite, Operation: "create collection", Platform: service.TargetYouTube, Message: "ambiguous create produced multiple matching playlists"}
		}
		if attempt == 2 {
			return service.TargetCollection{}, &service.OperationError{Category: service.ErrorWriteFailed, Operation: "create collection", Platform: service.TargetYouTube, Message: "playlist creation could not be reconciled safely", Err: unwrapPostError(err)}
		}
		if err := c.sleep(ctx, attemptErr.delay(c.now(), attempt)); err != nil {
			return service.TargetCollection{}, err
		}
	}
	return service.TargetCollection{}, errors.New("unreachable")
}

func (c *Client) AddToCollection(ctx context.Context, collectionID string, items []service.TargetItem, receipt func(service.TargetWriteReceipt)) (service.TargetWriteResult, error) {
	client, err := c.authenticatedClient()
	result := service.TargetWriteResult{Platform: service.TargetYouTube, CollectionID: collectionID}
	if err != nil {
		return result, err
	}
	collectionID = strings.TrimSpace(collectionID)
	if collectionID == "" {
		return result, inputError("write collection", "playlist ID is required")
	}
	unique := make([]service.TargetItem, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		item.ID = id
		unique = append(unique, item)
	}
	existing, err := c.playlistVideoIDs(ctx, client, collectionID)
	if err != nil {
		return result, err
	}
	for _, item := range unique {
		if _, ok := existing[item.ID]; ok {
			result.Skipped = append(result.Skipped, item.ID)
			emitTargetReceipt(receipt, collectionID, item.ID, service.TargetWriteSkipped, "already present in playlist")
			continue
		}
		status, insertErr := c.insertPlaylistItem(ctx, client, collectionID, item.ID)
		if insertErr == nil {
			existing[item.ID] = struct{}{}
			result.Succeeded = append(result.Succeeded, item.ID)
			emitTargetReceipt(receipt, collectionID, item.ID, status, "")
			continue
		}
		failure := service.TargetWriteFailure{ItemID: item.ID, Reason: insertErr.Error()}
		result.Failed = append(result.Failed, failure)
		emitTargetReceipt(receipt, collectionID, item.ID, service.TargetWriteFailed, failure.Reason)
		return result, insertErr
	}
	return result, nil
}

func emitTargetReceipt(callback func(service.TargetWriteReceipt), collectionID, itemID string, status service.TargetWriteStatus, reason string) {
	if callback == nil {
		return
	}
	callback(service.TargetWriteReceipt{Platform: service.TargetYouTube, CollectionID: collectionID, ItemID: itemID, Succeeded: status == service.TargetWriteWritten || status == service.TargetWriteSkipped, Status: status, Reason: reason})
}

func (c *Client) playlistVideoIDs(ctx context.Context, client *http.Client, playlistID string) (map[string]struct{}, error) {
	result := make(map[string]struct{})
	cursor := ""
	for {
		params := url.Values{"part": {"snippet"}, "playlistId": {playlistID}, "maxResults": {"50"}}
		if cursor != "" {
			params.Set("pageToken", cursor)
		}
		var response struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				Snippet struct {
					ResourceID struct {
						VideoID string `json:"videoId"`
					} `json:"resourceId"`
				} `json:"snippet"`
			} `json:"items"`
		}
		if err := c.getJSON(ctx, client, "list playlist items", "/playlistItems", params, &response); err != nil {
			return nil, err
		}
		for _, value := range response.Items {
			if value.Snippet.ResourceID.VideoID != "" {
				result[value.Snippet.ResourceID.VideoID] = struct{}{}
			}
		}
		cursor = response.NextPageToken
		if cursor == "" {
			return result, nil
		}
	}
}

func (c *Client) insertPlaylistItem(ctx context.Context, client *http.Client, playlistID, videoID string) (service.TargetWriteStatus, error) {
	body := map[string]any{"snippet": map[string]any{"playlistId": playlistID, "resourceId": map[string]any{"kind": "youtube#video", "videoId": videoID}}}
	for attempt := 0; attempt < 3; attempt++ {
		var response struct {
			ID string `json:"id"`
		}
		err := c.postJSONOnce(ctx, client, "insert playlist item", "/playlistItems", url.Values{"part": {"snippet"}}, body, &response)
		if err == nil {
			return service.TargetWriteWritten, nil
		}
		attemptErr := new(postAttemptError)
		if !errors.As(err, &attemptErr) || !attemptErr.ambiguous() {
			return service.TargetWriteFailed, unwrapPostError(err)
		}
		membership, reconcileErr := c.playlistVideoIDs(ctx, client, playlistID)
		if reconcileErr != nil {
			return service.TargetWriteFailed, unresolvedPostError("insert playlist item", "playlist insertion could not be reconciled safely", err, reconcileErr)
		}
		if _, present := membership[videoID]; present {
			return service.TargetWriteWritten, nil
		}
		if attempt == 2 {
			return service.TargetWriteFailed, &service.OperationError{Category: service.ErrorWriteFailed, Operation: "insert playlist item", Platform: service.TargetYouTube, Message: "playlist insertion could not be reconciled safely", Err: unwrapPostError(err)}
		}
		if err := c.sleep(ctx, attemptErr.delay(c.now(), attempt)); err != nil {
			return service.TargetWriteFailed, err
		}
	}
	return service.TargetWriteFailed, errors.New("unreachable")
}

type postAttemptError struct {
	status     int
	retryAfter string
	err        error
}

func (e *postAttemptError) Error() string { return e.err.Error() }
func (e *postAttemptError) Unwrap() error { return e.err }
func (e *postAttemptError) ambiguous() bool {
	return e.status == 0 || e.status == http.StatusTooManyRequests || e.status >= 500
}
func (e *postAttemptError) delay(now time.Time, attempt int) time.Duration {
	if seconds, err := strconv.Atoi(strings.TrimSpace(e.retryAfter)); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(e.retryAfter); err == nil && when.After(now) {
		return when.Sub(now)
	}
	return time.Duration(1<<attempt) * 250 * time.Millisecond
}

func unwrapPostError(err error) error {
	var attempt *postAttemptError
	if errors.As(err, &attempt) {
		return attempt.err
	}
	return err
}

func unresolvedPostError(operation, message string, postErr, reconcileErr error) error {
	return &service.OperationError{
		Category:  service.ErrorWriteFailed,
		Operation: operation,
		Platform:  service.TargetYouTube,
		Message:   message,
		Err:       errors.Join(unwrapPostError(postErr), reconcileErr),
	}
}

func (c *Client) postJSONOnce(ctx context.Context, client *http.Client, operation, path string, params url.Values, body, target any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path+"?"+params.Encode(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return &postAttemptError{err: networkError(operation, err)}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &postAttemptError{status: response.StatusCode, retryAfter: response.Header.Get("Retry-After"), err: decodeAPIError(operation, response)}
	}
	if target == nil {
		_, _ = io.Copy(io.Discard, response.Body)
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(target); err != nil {
		return &postAttemptError{err: networkError(operation, fmt.Errorf("decode successful response: %w", err))}
	}
	return nil
}
