//go:build authenticated && youtube

package youtube

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bagags/music2bb-go/internal/service"
)

func TestAuthenticatedReadOnlyPlaylistListingCanary(t *testing.T) {
	if os.Getenv("MUSIC2BB_RUN_YOUTUBE_AUTH_CANARY") != "1" {
		t.Skip("set MUSIC2BB_RUN_YOUTUBE_AUTH_CANARY=1 to run")
	}
	clientFile := os.Getenv("MUSIC2BB_YOUTUBE_OAUTH_CLIENT_FILE")
	credentialFile := os.Getenv("MUSIC2BB_YOUTUBE_OAUTH_CREDENTIAL_FILE")
	if clientFile == "" || credentialFile == "" {
		t.Fatal("OAuth client and credential file environment variables are required")
	}
	payload, err := os.ReadFile(filepath.Clean(clientFile))
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(Config{OAuthClientJSON: payload, CredentialStore: NewFileCredentialStore(filepath.Clean(credentialFile))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Login(context.Background(), service.LoginOptions{UseStoredCredentials: true}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListCollections(context.Background()); err != nil {
		t.Fatal(err)
	}
}
