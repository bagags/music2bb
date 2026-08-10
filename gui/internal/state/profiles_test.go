package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProfileStoreImportListAndExport(t *testing.T) {
	root := t.TempDir()
	store, err := NewProfileStore(root)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "shared.toml")
	const profile = "version = 1\nwhitelist = []\nblacklist = []\nregex = []\n"
	if err := os.WriteFile(source, []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := store.Import(source, "custom", false)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Name != "custom" || !imported.Valid {
		t.Fatalf("imported = %#v", imported)
	}
	items, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Name != "custom" || !items[0].Valid {
		t.Fatalf("items = %#v", items)
	}
	destination := filepath.Join(root, "exported")
	exported, err := store.Export("custom", destination, false)
	if err != nil {
		t.Fatal(err)
	}
	if exported.Path != destination+".toml" {
		t.Fatalf("exported path = %q", exported.Path)
	}
	payload, err := os.ReadFile(exported.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != profile {
		t.Fatalf("exported payload = %q", payload)
	}
}
