package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/bagags/music2bb-go/internal/cli"
	"github.com/bagags/music2bb-go/internal/config"
)

func TestCLIProfileStoreBridgesValidatedFilesystemOperations(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	cacheDir := filepath.Join(root, "cache")
	if _, err := config.Load(config.Options{Dir: configDir, CacheDir: cacheDir, SkipMigration: true}); err != nil {
		t.Fatal(err)
	}
	store, err := newCLIProfileStore(configDir, cacheDir)
	if err != nil {
		t.Fatal(err)
	}

	raw := "version = 1\nwhitelist = []\nblacklist = []\nregex = []\n"
	source := filepath.Join(root, "custom.toml")
	if err := os.WriteFile(source, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := store.Import(source, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Name != "custom" || !imported.Valid {
		t.Fatalf("imported = %#v", imported)
	}
	profiles, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 || profiles[0].Name != "custom" || profiles[1].Name != "default" {
		t.Fatalf("profiles = %#v", profiles)
	}
	destination := filepath.Join(root, "Downloads", "custom.toml")
	exported, err := store.Export("custom", destination, false)
	if err != nil {
		t.Fatal(err)
	}
	if exported.Path != destination {
		t.Fatalf("exported = %#v", exported)
	}
	payload, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != raw {
		t.Fatalf("exported TOML = %q", payload)
	}

	badSource := filepath.Join(root, "bad.toml")
	if err := os.WriteFile(badSource, []byte("version = [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = store.Import(badSource, "", false)
	var storeError *cli.ProfileStoreError
	if !errors.As(err, &storeError) || !storeError.InvalidInput {
		t.Fatalf("invalid import error = %v", err)
	}
}
