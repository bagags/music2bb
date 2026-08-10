//go:build live && youtube

package youtube

import (
	"context"
	"os"
	"testing"

	"github.com/bagags/music2bb-go/internal/service"
)

func TestLiveReadOnlySearchCanary(t *testing.T) {
	if os.Getenv("MUSIC2BB_RUN_YOUTUBE_CANARY") != "1" {
		t.Skip("set MUSIC2BB_RUN_YOUTUBE_CANARY=1 to run")
	}
	key := os.Getenv("MUSIC2BB_YOUTUBE_API_KEY")
	if key == "" {
		t.Fatal("MUSIC2BB_YOUTUBE_API_KEY is required")
	}
	client, err := New(Config{APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Search(context.Background(), service.SearchRequest{Keyword: "Beethoven Symphony No. 5", PageSize: 3, Identity: service.SearchIdentityPublic, CachePolicy: service.SearchCacheBypass})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) == 0 {
		t.Fatal("YouTube search returned no videos")
	}
}
