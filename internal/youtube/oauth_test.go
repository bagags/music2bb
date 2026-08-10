package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bagags/music2bb-go/internal/service"
	"golang.org/x/oauth2"
)

type memoryCredentialStore struct {
	mu      sync.Mutex
	payload []byte
	saves   int
}

func (s *memoryCredentialStore) Load(context.Context) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.payload...), len(s.payload) != 0, nil
}
func (s *memoryCredentialStore) Save(_ context.Context, payload []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.payload = append([]byte(nil), payload...)
	s.saves++
	return nil
}
func (s *memoryCredentialStore) Clear(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.payload = nil
	return nil
}

func TestOAuthPKCELoopbackStoresAndReusesCredentials(t *testing.T) {
	store := new(memoryCredentialStore)
	var tokenRequests, channelRequests int
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/token":
			tokenRequests++
			if err := request.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if request.Form.Get("code") != "authorization-code" || request.Form.Get("code_verifier") == "" || !strings.HasPrefix(request.Form.Get("redirect_uri"), "http://127.0.0.1:") {
				t.Errorf("token form = %v", request.Form)
			}
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(writer, `{"access_token":"access","refresh_token":"refresh","token_type":"Bearer","expires_in":3600,"scope":%q}`, youtubeScope)
		case "/channels":
			channelRequests++
			if request.Header.Get("Authorization") != "Bearer access" || request.URL.Query().Get("mine") != "true" {
				t.Errorf("channel request headers/query = %v %v", request.Header, request.URL.Query())
			}
			fmt.Fprint(writer, `{"items":[{"id":"channel","snippet":{"title":"Account"}}]}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	oauthJSON := desktopOAuthJSON(t, server.URL+"/auth", server.URL+"/token")
	client, err := New(Config{HTTP: server.Client(), BaseURL: server.URL, OAuthClientJSON: oauthJSON, CredentialStore: store})
	if err != nil {
		t.Fatal(err)
	}
	client.openBrowser = func(raw string) error {
		authURL, err := url.Parse(raw)
		if err != nil {
			return err
		}
		query := authURL.Query()
		if query.Get("code_challenge_method") != "S256" || query.Get("code_challenge") == "" || query.Get("access_type") != "offline" || query.Get("scope") != youtubeScope {
			t.Errorf("authorization query = %v", query)
		}
		callback, _ := url.Parse(query.Get("redirect_uri"))
		values := callback.Query()
		values.Set("state", query.Get("state"))
		values.Set("code", "authorization-code")
		callback.RawQuery = values.Encode()
		go func() { _, _ = http.Get(callback.String()) }()
		return nil
	}
	var updates []service.LoginUpdate
	account, err := client.Login(context.Background(), service.LoginOptions{UseStoredCredentials: true, Interactive: true, Timeout: 5 * time.Second}, func(update service.LoginUpdate) { updates = append(updates, update) })
	if err != nil {
		t.Fatal(err)
	}
	if account.ID != "channel" || account.Name != "Account" || len(updates) != 1 || updates[0].AuthorizationURL == "" {
		t.Fatalf("account=%#v updates=%#v", account, updates)
	}
	if store.saves == 0 || len(store.payload) == 0 {
		t.Fatal("credentials were not stored")
	}

	second, _ := New(Config{HTTP: server.Client(), BaseURL: server.URL, OAuthClientJSON: oauthJSON, CredentialStore: store})
	account, err = second.Login(context.Background(), service.LoginOptions{UseStoredCredentials: true}, nil)
	if err != nil || account.ID != "channel" {
		t.Fatalf("stored login = %#v, %v", account, err)
	}
	if tokenRequests != 1 || channelRequests != 2 {
		t.Fatalf("requests token=%d channels=%d", tokenRequests, channelRequests)
	}
	if err := second.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Load(context.Background()); ok {
		t.Fatal("logout did not clear credentials")
	}
}

func TestOAuthRejectsStateMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { http.NotFound(writer, request) }))
	defer server.Close()
	client, _ := New(Config{HTTP: server.Client(), BaseURL: server.URL, OAuthClientJSON: desktopOAuthJSON(t, server.URL+"/auth", server.URL+"/token"), CredentialStore: new(memoryCredentialStore)})
	client.openBrowser = func(raw string) error {
		authURL, _ := url.Parse(raw)
		callback, _ := url.Parse(authURL.Query().Get("redirect_uri"))
		values := callback.Query()
		values.Set("state", "wrong")
		values.Set("code", "code")
		callback.RawQuery = values.Encode()
		go func() { _, _ = http.Get(callback.String()) }()
		return nil
	}
	_, err := client.Login(context.Background(), service.LoginOptions{Interactive: true, Timeout: 5 * time.Second}, nil)
	if service.CategoryOf(err) != service.ErrorAuthentication || !strings.Contains(err.Error(), "state mismatch") {
		t.Fatalf("state error = %v", err)
	}
}

func TestStoredOAuthRefreshIsPersisted(t *testing.T) {
	store := new(memoryCredentialStore)
	var refreshes int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/token":
			refreshes++
			if err := request.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if request.Form.Get("grant_type") != "refresh_token" || request.Form.Get("refresh_token") != "refresh" {
				t.Errorf("refresh form = %v", request.Form)
			}
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"access_token":"new-access","token_type":"Bearer","expires_in":3600}`)
		case "/channels":
			if request.Header.Get("Authorization") != "Bearer new-access" {
				t.Errorf("authorization = %q", request.Header.Get("Authorization"))
			}
			fmt.Fprint(writer, `{"items":[{"id":"channel","snippet":{"title":"Account"}}]}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	document := credentialDocument{
		Version: credentialVersion, ClientID: "client", Scopes: []string{youtubeScope},
		Token: &oauth2.Token{AccessToken: "expired", RefreshToken: "refresh", TokenType: "Bearer", Expiry: time.Now().Add(-time.Hour)},
	}
	payload, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	store.payload = payload
	client, err := New(Config{HTTP: server.Client(), BaseURL: server.URL, OAuthClientJSON: desktopOAuthJSON(t, server.URL+"/auth", server.URL+"/token"), CredentialStore: store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Login(context.Background(), service.LoginOptions{UseStoredCredentials: true}, nil); err != nil {
		t.Fatal(err)
	}
	var saved credentialDocument
	if err := json.Unmarshal(store.payload, &saved); err != nil {
		t.Fatal(err)
	}
	if refreshes != 1 || saved.Token.AccessToken != "new-access" || saved.Token.RefreshToken != "refresh" || store.saves != 1 {
		t.Fatalf("refreshes=%d saves=%d token=%#v", refreshes, store.saves, saved.Token)
	}
}

func TestOAuthClientOutlivesLoginContext(t *testing.T) {
	store := new(memoryCredentialStore)
	var tokenRequests int
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/token":
			tokenRequests++
			if err := request.ParseForm(); err != nil {
				t.Fatal(err)
			}
			writer.Header().Set("Content-Type", "application/json")
			if request.Form.Get("grant_type") == "refresh_token" {
				fmt.Fprint(writer, `{"access_token":"refreshed-access","token_type":"Bearer","expires_in":3600}`)
				return
			}
			fmt.Fprintf(writer, `{"access_token":"initial-access","refresh_token":"refresh","token_type":"Bearer","expires_in":3600,"scope":%q}`, youtubeScope)
		case "/channels":
			if request.Header.Get("Authorization") != "Bearer initial-access" {
				t.Errorf("initial authorization = %q", request.Header.Get("Authorization"))
			}
			fmt.Fprint(writer, `{"items":[{"id":"channel","snippet":{"title":"Account"}}]}`)
		case "/playlists":
			if request.Header.Get("Authorization") != "Bearer refreshed-access" {
				t.Errorf("refreshed authorization = %q", request.Header.Get("Authorization"))
			}
			fmt.Fprint(writer, `{"items":[]}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	client, err := New(Config{
		HTTP: server.Client(), BaseURL: server.URL,
		OAuthClientJSON: desktopOAuthJSON(t, server.URL+"/auth", server.URL+"/token"), CredentialStore: store,
	})
	if err != nil {
		t.Fatal(err)
	}
	client.openBrowser = func(raw string) error {
		authURL, _ := url.Parse(raw)
		callback, _ := url.Parse(authURL.Query().Get("redirect_uri"))
		values := callback.Query()
		values.Set("state", authURL.Query().Get("state"))
		values.Set("code", "authorization-code")
		callback.RawQuery = values.Encode()
		go func() { _, _ = http.Get(callback.String()) }()
		return nil
	}
	loginCtx, cancel := context.WithCancel(context.Background())
	if _, err := client.Login(loginCtx, service.LoginOptions{Interactive: true, Timeout: 5 * time.Second}, nil); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()

	transport, ok := client.authHTTP.Transport.(*oauth2.Transport)
	if !ok {
		t.Fatalf("OAuth transport = %T", client.authHTTP.Transport)
	}
	token, err := transport.Source.Token()
	if err != nil {
		t.Fatal(err)
	}
	token.Expiry = time.Now().Add(-time.Hour)
	if _, err := client.ListCollections(context.Background()); err != nil {
		t.Fatalf("post-login refresh failed after login context cancellation: %v", err)
	}
	if tokenRequests != 2 {
		t.Fatalf("token requests = %d", tokenRequests)
	}
}

func TestOAuthLoginHonorsTimeout(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	client, err := New(Config{HTTP: server.Client(), BaseURL: server.URL, OAuthClientJSON: desktopOAuthJSON(t, server.URL+"/auth", server.URL+"/token"), CredentialStore: new(memoryCredentialStore), OpenBrowser: func(string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Login(context.Background(), service.LoginOptions{Interactive: true, Timeout: 10 * time.Millisecond}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout error = %v", err)
	}
}

func desktopOAuthJSON(t *testing.T, authURL, tokenURL string) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"installed": map[string]any{"client_id": "client", "client_secret": "secret", "auth_uri": authURL, "token_uri": tokenURL}})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}
