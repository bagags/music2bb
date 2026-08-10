package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bagags/music2bb-go/internal/service"
)

func TestListAndCreateCollectionsUsePaginationAndPrivacy(t *testing.T) {
	var createBody string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/playlists" && request.URL.Query().Get("pageToken") == "":
			if request.URL.Query().Get("mine") != "true" || request.URL.Query().Get("part") != "snippet,contentDetails,status" {
				t.Errorf("list query = %s", request.URL.RawQuery)
			}
			fmt.Fprint(writer, `{"nextPageToken":"page-2","items":[{"id":"one","snippet":{"title":"One"},"contentDetails":{"itemCount":3},"status":{"privacyStatus":"private"}}]}`)
		case request.Method == http.MethodGet && request.URL.Path == "/playlists":
			fmt.Fprint(writer, `{"items":[{"id":"two","snippet":{"title":"Two"},"contentDetails":{"itemCount":4},"status":{"privacyStatus":"unlisted"}}]}`)
		case request.Method == http.MethodPost && request.URL.Path == "/playlists":
			payload, _ := io.ReadAll(request.Body)
			createBody = string(payload)
			fmt.Fprint(writer, `{"id":"created","snippet":{"title":"Created"},"status":{"privacyStatus":"unlisted"}}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client, _ := New(Config{HTTP: server.Client(), BaseURL: server.URL})
	client.authHTTP = server.Client()
	collections, err := client.ListCollections(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(collections) != 2 || collections[1].Privacy != service.CollectionPrivacyUnlisted || collections[1].ItemCount != 4 {
		t.Fatalf("collections = %#v", collections)
	}
	created, err := client.CreateCollection(context.Background(), service.CreateCollectionRequest{Title: "Created", Intro: "intro", Privacy: service.CollectionPrivacyUnlisted})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "created" || created.Privacy != service.CollectionPrivacyUnlisted {
		t.Fatalf("created = %#v", created)
	}
	if !strings.Contains(createBody, `"privacyStatus":"unlisted"`) || !strings.Contains(createBody, `"description":"intro"`) {
		t.Fatalf("create body = %s", createBody)
	}
}

func TestCreateCollectionStopsWhenAmbiguousWriteCannotBeReconciled(t *testing.T) {
	var listCalls, createCalls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.Method {
		case http.MethodGet:
			listCalls++
			if listCalls == 1 {
				fmt.Fprint(writer, `{"items":[]}`)
				return
			}
			writer.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(writer, `{"error":{"code":503,"message":"reconciliation unavailable"}}`)
		case http.MethodPost:
			createCalls++
			writer.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(writer, `{"error":{"code":500,"message":"ambiguous create"}}`)
		}
	}))
	defer server.Close()
	client, _ := New(Config{HTTP: server.Client(), BaseURL: server.URL, Sleep: func(context.Context, time.Duration) error { return nil }})
	client.authHTTP = server.Client()

	_, err := client.CreateCollection(context.Background(), service.CreateCollectionRequest{Title: "Maybe created", Privacy: service.CollectionPrivacyPrivate})
	if service.CategoryOf(err) != service.ErrorWriteFailed || !strings.Contains(err.Error(), "could not be reconciled safely") {
		t.Fatalf("create error = %v", err)
	}
	if createCalls != 1 || listCalls != 2 {
		t.Fatalf("unsafe retry occurred: create=%d list=%d", createCalls, listCalls)
	}
}

func TestAddToCollectionDeduplicatesSkipsAndReconcilesAmbiguousWrite(t *testing.T) {
	var mu sync.Mutex
	membership := map[string]bool{"existing": true}
	insertCalls := make(map[string]int)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/playlistItems":
			fmt.Fprint(writer, `{"items":[`)
			first := true
			for id, present := range membership {
				if present {
					if !first {
						fmt.Fprint(writer, ",")
					}
					first = false
					fmt.Fprintf(writer, `{"snippet":{"resourceId":{"videoId":%q}}}`, id)
				}
			}
			fmt.Fprint(writer, `]}`)
		case request.Method == http.MethodPost && request.URL.Path == "/playlistItems":
			var body struct {
				Snippet struct {
					ResourceID struct {
						VideoID string `json:"videoId"`
					} `json:"resourceId"`
				} `json:"snippet"`
			}
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			id := body.Snippet.ResourceID.VideoID
			insertCalls[id]++
			membership[id] = true
			if id == "ambiguous" && insertCalls[id] == 1 {
				writer.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(writer, `{"error":{"code":500,"message":"unknown"}}`)
				return
			}
			fmt.Fprint(writer, `{"id":"playlist-item"}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client, _ := New(Config{HTTP: server.Client(), BaseURL: server.URL})
	client.authHTTP = server.Client()
	var receipts []service.TargetWriteReceipt
	items := []service.TargetItem{{ID: "existing"}, {ID: "new"}, {ID: "new"}, {ID: "ambiguous"}}
	result, err := client.AddToCollection(context.Background(), "playlist", items, func(receipt service.TargetWriteReceipt) { receipts = append(receipts, receipt) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(result.Skipped, ",") != "existing" || strings.Join(result.Succeeded, ",") != "new,ambiguous" {
		t.Fatalf("result = %#v", result)
	}
	if insertCalls["new"] != 1 || insertCalls["ambiguous"] != 1 {
		t.Fatalf("insert calls = %#v", insertCalls)
	}
	wantStatuses := []service.TargetWriteStatus{service.TargetWriteSkipped, service.TargetWriteWritten, service.TargetWriteWritten}
	if len(receipts) != len(wantStatuses) {
		t.Fatalf("receipts = %#v", receipts)
	}
	for index, want := range wantStatuses {
		if receipts[index].Status != want {
			t.Fatalf("receipt %d = %#v", index, receipts[index])
		}
	}
}

func TestAddToCollectionStopsAtFirstFailure(t *testing.T) {
	var attempted []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.Method {
		case http.MethodGet:
			fmt.Fprint(writer, `{"items":[]}`)
		case http.MethodPost:
			var body struct {
				Snippet struct {
					ResourceID struct {
						VideoID string `json:"videoId"`
					} `json:"resourceId"`
				} `json:"snippet"`
			}
			_ = json.NewDecoder(request.Body).Decode(&body)
			attempted = append(attempted, body.Snippet.ResourceID.VideoID)
			writer.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(writer, `{"error":{"code":400,"message":"missing","errors":[{"reason":"videoNotFound"}]}}`)
		}
	}))
	defer server.Close()
	client, _ := New(Config{HTTP: server.Client(), BaseURL: server.URL})
	client.authHTTP = server.Client()
	result, err := client.AddToCollection(context.Background(), "playlist", []service.TargetItem{{ID: "bad"}, {ID: "later"}}, nil)
	if err == nil || len(result.Failed) != 1 || strings.Join(attempted, ",") != "bad" {
		t.Fatalf("result=%#v err=%v attempted=%v", result, err, attempted)
	}
}

func TestAddToCollectionStopsWhenAmbiguousWriteCannotBeReconciled(t *testing.T) {
	var listCalls, insertCalls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.Method {
		case http.MethodGet:
			listCalls++
			if listCalls == 1 {
				fmt.Fprint(writer, `{"items":[]}`)
				return
			}
			writer.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(writer, `{"error":{"code":503,"message":"reconciliation unavailable"}}`)
		case http.MethodPost:
			insertCalls++
			writer.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(writer, `{"error":{"code":500,"message":"ambiguous insert"}}`)
		}
	}))
	defer server.Close()
	client, _ := New(Config{HTTP: server.Client(), BaseURL: server.URL, Sleep: func(context.Context, time.Duration) error { return nil }})
	client.authHTTP = server.Client()

	result, err := client.AddToCollection(context.Background(), "playlist", []service.TargetItem{{ID: "video"}}, nil)
	if service.CategoryOf(err) != service.ErrorWriteFailed || len(result.Failed) != 1 || !strings.Contains(err.Error(), "could not be reconciled safely") {
		t.Fatalf("result=%#v error=%v", result, err)
	}
	if insertCalls != 1 || listCalls != 2 {
		t.Fatalf("unsafe retry occurred: insert=%d list=%d", insertCalls, listCalls)
	}
}

func TestAddToCollectionRetriesAfterReconciliationProvesItemAbsent(t *testing.T) {
	var listCalls, insertCalls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.Method {
		case http.MethodGet:
			listCalls++
			fmt.Fprint(writer, `{"items":[]}`)
		case http.MethodPost:
			insertCalls++
			if insertCalls == 1 {
				writer.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(writer, `{"error":{"code":500,"message":"ambiguous insert"}}`)
				return
			}
			fmt.Fprint(writer, `{"id":"playlist-item"}`)
		}
	}))
	defer server.Close()
	client, _ := New(Config{HTTP: server.Client(), BaseURL: server.URL, Sleep: func(context.Context, time.Duration) error { return nil }})
	client.authHTTP = server.Client()

	result, err := client.AddToCollection(context.Background(), "playlist", []service.TargetItem{{ID: "video"}}, nil)
	if err != nil || strings.Join(result.Succeeded, ",") != "video" {
		t.Fatalf("result=%#v error=%v", result, err)
	}
	if insertCalls != 2 || listCalls != 2 {
		t.Fatalf("retry calls: insert=%d list=%d", insertCalls, listCalls)
	}
}
