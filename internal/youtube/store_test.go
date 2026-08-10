package youtube

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFileCredentialStoreUsesOwnerOnlyPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials", "youtube-oauth.json")
	store := NewFileCredentialStore(path)
	payload := []byte("secret")
	if err := store.Save(context.Background(), payload); err != nil {
		t.Fatal(err)
	}
	payload[0] = 'X'
	loaded, ok, err := store.Load(context.Background())
	if err != nil || !ok || string(loaded) != "secret" {
		t.Fatalf("load = %q, %t, %v", loaded, ok, err)
	}
	if runtime.GOOS != "windows" {
		fileInfo, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		dirInfo, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if fileInfo.Mode().Perm() != 0o600 || dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("permissions file=%#o dir=%#o", fileInfo.Mode().Perm(), dirInfo.Mode().Perm())
		}
	}
	if err := store.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Load(context.Background()); err != nil || ok {
		t.Fatalf("load after clear = %t, %v", ok, err)
	}
}
