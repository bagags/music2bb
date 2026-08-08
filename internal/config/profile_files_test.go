package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const minimalKeywordProfile = "version = 1\nwhitelist = []\nblacklist = []\nregex = []\n"

func TestListKeywordProfileFilesIncludesValidationStatus(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	paths := Paths{ProfilesDir: filepath.Join(root, "profiles")}
	writeTestFile(t, filepath.Join(paths.ProfilesDir, "default.toml"), minimalKeywordProfile, 0o644)
	writeTestFile(t, filepath.Join(paths.ProfilesDir, "broken.toml"), "version = [\n", 0o644)
	writeTestFile(t, filepath.Join(paths.ProfilesDir, "upper.TOML"), minimalKeywordProfile, 0o644)
	writeTestFile(t, filepath.Join(paths.ProfilesDir, "ignored.txt"), "not a profile", 0o644)

	profiles, err := ListKeywordProfileFiles(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 3 {
		t.Fatalf("profiles = %#v", profiles)
	}
	if profiles[0].Name != "broken" || profiles[0].Valid || !strings.Contains(profiles[0].ValidationError, "parse keyword profile") {
		t.Fatalf("broken profile = %#v", profiles[0])
	}
	if profiles[1].Name != "default" || !profiles[1].Valid || !profiles[1].Default {
		t.Fatalf("default profile = %#v", profiles[1])
	}
	if profiles[2].Name != "upper" || profiles[2].Valid || !strings.Contains(profiles[2].ValidationError, ".toml suffix") {
		t.Fatalf("upper profile = %#v", profiles[2])
	}
}

func TestImportKeywordProfileValidatesBeforeAtomicReplacement(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	paths := Paths{ProfilesDir: filepath.Join(root, "profiles")}
	source := filepath.Join(root, "source", "classical.toml")
	writeTestFile(t, source, minimalKeywordProfile, 0o600)

	profile, err := ImportKeywordProfile(paths, source, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Name != "classical" || !profile.Valid || profile.Path != filepath.Join(paths.ProfilesDir, "classical.toml") {
		t.Fatalf("profile = %#v", profile)
	}
	assertFileContent(t, profile.Path, minimalKeywordProfile)

	replacement := "version = 1\nwhitelist = []\nblacklist = [\"cover\"]\nregex = []\n"
	writeTestFile(t, source, replacement, 0o600)
	if _, err := ImportKeywordProfile(paths, source, "", false); !IsKeywordProfileInputError(err) {
		t.Fatalf("collision error = %v", err)
	}
	assertFileContent(t, profile.Path, minimalKeywordProfile)

	writeTestFile(t, source, "version = [\n", 0o600)
	if _, err := ImportKeywordProfile(paths, source, "", true); !IsKeywordProfileInputError(err) {
		t.Fatalf("grammar error = %v", err)
	}
	assertFileContent(t, profile.Path, minimalKeywordProfile)

	writeTestFile(t, source, replacement, 0o600)
	if _, err := ImportKeywordProfile(paths, source, "", true); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, profile.Path, replacement)
}

func TestImportKeywordProfileNameOverrideAndSourceValidation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	paths := Paths{ProfilesDir: filepath.Join(root, "profiles")}
	source := filepath.Join(root, "download.toml")
	writeTestFile(t, source, minimalKeywordProfile, 0o644)

	profile, err := ImportKeywordProfile(paths, source, "我的-profile", false)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Name != "我的-profile" {
		t.Fatalf("name = %q", profile.Name)
	}
	if _, err := ImportKeywordProfile(paths, filepath.Join(root, "profile.txt"), "", false); !IsKeywordProfileInputError(err) {
		t.Fatalf("extension error = %v", err)
	}
	if _, err := ImportKeywordProfile(paths, filepath.Join(root, "missing.toml"), "", false); !IsKeywordProfileInputError(err) {
		t.Fatalf("missing source error = %v", err)
	}
}

func TestExportKeywordProfileValidatesAndPreservesExactBytes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	paths := Paths{ProfilesDir: filepath.Join(root, "profiles")}
	source := filepath.Join(paths.ProfilesDir, "custom.toml")
	writeTestFile(t, source, minimalKeywordProfile, 0o644)
	destination := filepath.Join(root, "Downloads", "custom.toml")

	profile, err := ExportKeywordProfile(paths, "custom", destination, false)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Path != destination {
		t.Fatalf("path = %q, want %q", profile.Path, destination)
	}
	assertFileContent(t, destination, minimalKeywordProfile)
	if _, err := ExportKeywordProfile(paths, "custom", destination, false); !IsKeywordProfileInputError(err) {
		t.Fatalf("collision error = %v", err)
	}

	replacement := "version = 1\nwhitelist = [\"music\"]\nblacklist = []\nregex = []\n"
	writeTestFile(t, source, replacement, 0o644)
	if _, err := ExportKeywordProfile(paths, "custom", destination, true); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, destination, replacement)

	writeTestFile(t, source, "version = [\n", 0o644)
	other := filepath.Join(root, "Downloads", "invalid.toml")
	if _, err := ExportKeywordProfile(paths, "custom", other, false); !IsKeywordProfileInputError(err) {
		t.Fatalf("invalid source error = %v", err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("invalid export destination exists: %v", err)
	}
}
