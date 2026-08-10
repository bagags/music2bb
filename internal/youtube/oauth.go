package youtube

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bagags/music2bb-go/internal/service"
	"golang.org/x/oauth2"
)

const (
	credentialVersion = 1
	youtubeScope      = "https://www.googleapis.com/auth/youtube"
)

type oauthClientDocument struct {
	Installed struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		AuthURI      string `json:"auth_uri"`
		TokenURI     string `json:"token_uri"`
	} `json:"installed"`
}

type credentialDocument struct {
	Version  int           `json:"version"`
	ClientID string        `json:"clientID"`
	Scopes   []string      `json:"scopes"`
	Token    *oauth2.Token `json:"token"`
}

func (c *Client) Login(ctx context.Context, options service.LoginOptions, update func(service.LoginUpdate)) (service.TargetAccount, error) {
	oauthConfig, err := c.oauthConfig()
	if err != nil {
		return service.TargetAccount{}, err
	}
	useStored := options.UseStoredCredentials || options.UseStoredCookies
	interactive := options.Interactive || options.AllowQR
	if useStored && c.credentials != nil {
		if document, ok, loadErr := c.loadCredential(ctx, oauthConfig.ClientID); loadErr != nil {
			if !interactive {
				return service.TargetAccount{}, loadErr
			}
		} else if ok {
			client := c.authorizedClient(oauthConfig, document)
			account, accountErr := c.channelIdentity(ctx, client)
			if accountErr == nil {
				return account, nil
			}
			if !interactive {
				return service.TargetAccount{}, accountErr
			}
		}
	}
	if !interactive {
		return service.TargetAccount{}, &service.OperationError{Category: service.ErrorAuthentication, Operation: "login", Platform: service.TargetYouTube, Message: "stored YouTube credentials are unavailable and interactive login is disabled"}
	}
	listen := c.listen
	if listen == nil {
		listen = net.Listen
	}
	listener, err := listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return service.TargetAccount{}, networkError("login callback", err)
	}
	defer listener.Close()
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return service.TargetAccount{}, networkError("login callback", errors.New("unexpected callback listener address"))
	}
	oauthConfig.RedirectURL = fmt.Sprintf("http://127.0.0.1:%d/oauth2/callback", address.Port)
	state, err := randomState()
	if err != nil {
		return service.TargetAccount{}, networkError("login", err)
	}
	verifier := oauth2.GenerateVerifier()
	authorizationURL := oauthConfig.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("prompt", "consent"))
	timeout := options.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	loginCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	loginCtx = context.WithValue(loginCtx, oauth2.HTTPClient, c.http)
	callback := make(chan oauthCallback, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: callbackHandler(state, callback)}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	if update != nil {
		update(service.LoginUpdate{AuthorizationURL: authorizationURL, Status: "Open the YouTube authorization URL in your browser"})
	}
	if c.openBrowser != nil {
		_ = c.openBrowser(authorizationURL)
	} else {
		_ = openSystemBrowser(authorizationURL)
	}

	var received oauthCallback
	select {
	case <-loginCtx.Done():
		_ = server.Shutdown(context.Background())
		return service.TargetAccount{}, loginCtx.Err()
	case received = <-callback:
		_ = server.Shutdown(context.Background())
	}
	select {
	case <-serveDone:
	default:
	}
	if received.err != nil {
		return service.TargetAccount{}, received.err
	}
	token, err := oauthConfig.Exchange(loginCtx, received.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return service.TargetAccount{}, &service.OperationError{Category: service.ErrorAuthentication, Operation: "login exchange", Platform: service.TargetYouTube, Err: err}
	}
	scopes := grantedScopes(token)
	if !slices.Contains(scopes, youtubeScope) {
		return service.TargetAccount{}, &service.OperationError{Category: service.ErrorAuthentication, Operation: "login", Platform: service.TargetYouTube, Message: "Google did not grant the required YouTube scope"}
	}
	document := credentialDocument{Version: credentialVersion, ClientID: oauthConfig.ClientID, Scopes: scopes, Token: token}
	if err := c.saveCredential(loginCtx, document); err != nil {
		return service.TargetAccount{}, err
	}
	client := c.authorizedClient(oauthConfig, document)
	return c.channelIdentity(ctx, client)
}

type oauthCallback struct {
	code string
	err  error
}

func callbackHandler(expectedState string, result chan<- oauthCallback) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/oauth2/callback" {
			http.NotFound(writer, request)
			return
		}
		query := request.URL.Query()
		callback := oauthCallback{}
		switch {
		case query.Get("state") != expectedState:
			callback.err = &service.OperationError{Category: service.ErrorAuthentication, Operation: "login callback", Platform: service.TargetYouTube, Message: "OAuth state mismatch"}
		case query.Get("error") != "":
			callback.err = &service.OperationError{Category: service.ErrorAuthentication, Operation: "login callback", Platform: service.TargetYouTube, Message: query.Get("error")}
		case query.Get("code") == "":
			callback.err = &service.OperationError{Category: service.ErrorAuthentication, Operation: "login callback", Platform: service.TargetYouTube, Message: "authorization code is missing"}
		default:
			callback.code = query.Get("code")
		}
		select {
		case result <- callback:
		default:
		}
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if callback.err != nil {
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte("Authorization failed. You can close this window.\n"))
			return
		}
		_, _ = writer.Write([]byte("Authorization complete. You can close this window.\n"))
	})
}

func (c *Client) Logout(ctx context.Context) error {
	c.authMu.Lock()
	c.authHTTP = nil
	c.authMu.Unlock()
	if c.credentials == nil {
		return nil
	}
	if err := c.credentials.Clear(ctx); err != nil {
		return &service.OperationError{Category: service.ErrorInternal, Operation: "logout", Platform: service.TargetYouTube, Err: err}
	}
	return nil
}

func (c *Client) oauthConfig() (*oauth2.Config, error) {
	if len(c.oauthClientJSON) == 0 {
		return nil, inputError("login", "YouTube OAuth client JSON is required; set MUSIC2BB_YOUTUBE_OAUTH_CLIENT_FILE or Config.YouTube.OAuthClientJSON")
	}
	var document oauthClientDocument
	if err := json.Unmarshal(c.oauthClientJSON, &document); err != nil {
		return nil, inputError("login", "YouTube OAuth client JSON is invalid")
	}
	installed := document.Installed
	if strings.TrimSpace(installed.ClientID) == "" || strings.TrimSpace(installed.AuthURI) == "" || strings.TrimSpace(installed.TokenURI) == "" {
		return nil, inputError("login", "YouTube OAuth client JSON must contain an installed desktop client")
	}
	return &oauth2.Config{ClientID: installed.ClientID, ClientSecret: installed.ClientSecret, Scopes: []string{youtubeScope}, Endpoint: oauth2.Endpoint{AuthURL: installed.AuthURI, TokenURL: installed.TokenURI}}, nil
}

func randomState() (string, error) {
	payload := make([]byte, 32)
	if _, err := rand.Read(payload); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(payload), nil
}

func grantedScopes(token *oauth2.Token) []string {
	value, _ := token.Extra("scope").(string)
	fields := strings.Fields(value)
	slices.Sort(fields)
	return slices.Compact(fields)
}

func (c *Client) loadCredential(ctx context.Context, clientID string) (credentialDocument, bool, error) {
	payload, ok, err := c.credentials.Load(ctx)
	if err != nil {
		return credentialDocument{}, false, &service.OperationError{Category: service.ErrorInternal, Operation: "load YouTube credentials", Platform: service.TargetYouTube, Err: err}
	}
	if !ok {
		return credentialDocument{}, false, nil
	}
	var document credentialDocument
	if err := json.Unmarshal(payload, &document); err != nil || document.Version != credentialVersion || document.Token == nil || document.ClientID != clientID || !slices.Contains(document.Scopes, youtubeScope) {
		return credentialDocument{}, false, &service.OperationError{Category: service.ErrorAuthentication, Operation: "load YouTube credentials", Platform: service.TargetYouTube, Message: "stored credentials do not match the configured OAuth client and scope"}
	}
	return document, true, nil
}

func (c *Client) saveCredential(ctx context.Context, document credentialDocument) error {
	if c.credentials == nil {
		return nil
	}
	payload, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return &service.OperationError{Category: service.ErrorInternal, Operation: "save YouTube credentials", Platform: service.TargetYouTube, Err: err}
	}
	payload = append(payload, '\n')
	if err := c.credentials.Save(ctx, payload); err != nil {
		return &service.OperationError{Category: service.ErrorInternal, Operation: "save YouTube credentials", Platform: service.TargetYouTube, Err: err}
	}
	return nil
}

type persistingTokenSource struct {
	mu       sync.Mutex
	base     oauth2.TokenSource
	client   *Client
	document credentialDocument
}

func (s *persistingTokenSource) Token() (*oauth2.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, err := s.base.Token()
	if err != nil {
		return nil, err
	}
	if s.document.Token == nil || token.AccessToken != s.document.Token.AccessToken || token.RefreshToken != s.document.Token.RefreshToken || !token.Expiry.Equal(s.document.Token.Expiry) {
		s.document.Token = token
		if err := s.client.saveCredential(context.Background(), s.document); err != nil {
			return nil, err
		}
	}
	return token, nil
}

func (c *Client) authorizedClient(config *oauth2.Config, document credentialDocument) *http.Client {
	// The authenticated client is retained after Login returns, so its token
	// source must not inherit the caller's request-scoped login context.
	authCtx := context.WithValue(context.Background(), oauth2.HTTPClient, c.http)
	base := config.TokenSource(authCtx, document.Token)
	source := &persistingTokenSource{base: base, client: c, document: document}
	client := oauth2.NewClient(authCtx, source)
	c.authMu.Lock()
	c.authHTTP = client
	c.authMu.Unlock()
	return client
}

func (c *Client) authenticatedClient() (*http.Client, error) {
	c.authMu.RLock()
	client := c.authHTTP
	c.authMu.RUnlock()
	if client == nil {
		return nil, &service.OperationError{Category: service.ErrorAuthentication, Operation: "YouTube API", Platform: service.TargetYouTube, Message: "YouTube login is required"}
	}
	return client, nil
}

func (c *Client) channelIdentity(ctx context.Context, client *http.Client) (service.TargetAccount, error) {
	var response struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title string `json:"title"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := c.getJSON(ctx, client, "identify account", "/channels", url.Values{"part": {"snippet"}, "mine": {"true"}}, &response); err != nil {
		return service.TargetAccount{}, err
	}
	if len(response.Items) == 0 {
		return service.TargetAccount{}, &service.OperationError{Category: service.ErrorAuthentication, Operation: "identify account", Platform: service.TargetYouTube, Message: "the Google account has no YouTube channel"}
	}
	return service.TargetAccount{Platform: service.TargetYouTube, ID: response.Items[0].ID, Name: response.Items[0].Snippet.Title}, nil
}

func openSystemBrowser(target string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", target)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		command = exec.Command("xdg-open", target)
	}
	return command.Start()
}
