package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMaterializesDefaultProfileAndIgnoresLegacyTXT(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	destination := filepath.Join(root, "config")
	legacy := filepath.Join(root, "legacy")
	for _, name := range []string{"b.txt", "w.txt", "w-up.txt"} {
		writeTestFile(t, filepath.Join(destination, name), "local-"+name+"\n", 0o644)
		writeTestFile(t, filepath.Join(legacy, name), "legacy-"+name+"\n", 0o644)
	}

	cfg, err := Load(Options{
		Dir: destination, CacheDir: filepath.Join(root, "cache"),
		WorkingDir: legacy, ExecutableDir: legacy,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ReadKeywordProfile(cfg.Paths, DefaultKeywordProfile)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := ParseKeywordProfile(DefaultKeywordProfile, raw)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Boost["官方"] != 15 || profile.Uploader["HOYO-MiX"] != 60 || len(profile.Whitelist) != 0 || len(profile.RegexRules) != 0 {
		t.Fatalf("default profile = %#v", profile)
	}
	if _, duplicate := profile.Boost["mv"]; duplicate {
		t.Fatal("case-equivalent default boost was retained")
	}
	if _, duplicate := findLiteralFold(profile.Blacklist, "top", "Top"); duplicate {
		t.Fatal("case-equivalent default blacklist was retained")
	}
	for _, name := range []string{"b.txt", "w.txt", "w-up.txt"} {
		assertFileContent(t, filepath.Join(destination, name), "local-"+name+"\n")
	}
	if len(cfg.Migration.Copied) != 0 {
		t.Fatalf("legacy TXT files migrated: %#v", cfg.Migration.Copied)
	}
}

func TestLoadDoesNotOverwriteExistingDefaultProfile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	target := filepath.Join(root, "profiles", "default.toml")
	custom := "version = 1\nwhitelist = []\nblacklist = []\nregex = []\n"
	writeTestFile(t, target, custom, 0o644)
	cfg, err := Load(Options{Dir: root, CacheDir: filepath.Join(root, "cache"), SkipMigration: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ReadKeywordProfile(cfg.Paths, "default")
	if err != nil {
		t.Fatal(err)
	}
	if raw != custom {
		t.Fatalf("existing default overwritten: %q", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "profiles", "custom.toml")); !os.IsNotExist(err) {
		t.Fatalf("custom profile was unexpectedly generated: %v", err)
	}
}

func TestMigrateCopiesOnlyLegacyCookie(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	legacy := filepath.Join(root, "legacy")
	destination := filepath.Join(root, "config")
	writeTestFile(t, filepath.Join(legacy, ".cookies", "bilibili.json"), `[{"name":"bili_jct","value":"secret"}]`, 0o644)
	writeTestFile(t, filepath.Join(legacy, "b.txt"), "ignored\n", 0o644)
	cfg, err := Load(Options{Dir: destination, CacheDir: filepath.Join(root, "cache"), WorkingDir: legacy, ExecutableDir: legacy})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Migration.Copied) != 1 || cfg.Migration.Copied[0] != "bilibili.json" {
		t.Fatalf("copied = %#v", cfg.Migration.Copied)
	}
	if _, err := os.Stat(filepath.Join(destination, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("legacy b.txt was migrated: %v", err)
	}
}

func TestParseKeywordProfileStrictSchemaAndWeights(t *testing.T) {
	t.Parallel()
	valid := `
version = 1
whitelist = ["music"]
blacklist = ["cover"]
[boost]
official = 15
audio = 12.5
[penalty]
live = 20
[uploader]
Exact = 60
[[regex]]
pattern = '(?i)official\\s+audio'
action = "boost"
weight = 20
[[regex]]
pattern = '合集|排行榜'
action = "blacklist"
`
	profile, err := ParseKeywordProfile("custom", valid)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Boost["official"] != 15 || profile.Boost["audio"] != 12.5 || profile.RegexRules[0].Weight != 20 {
		t.Fatalf("numeric weights = %#v", profile)
	}
	if profile.SHA256 == "" || profile.Raw != valid {
		t.Fatal("raw text digest was not retained")
	}

	tests := map[string]string{
		"unknown top-level":    "version = 1\nunknown = true\n",
		"unknown regex field":  "version = 1\n[[regex]]\npattern='x'\naction='blacklist'\nextra=1\n",
		"wrong version":        "version = 2\n",
		"zero weight":          "version = 1\n[boost]\nx = 0\n",
		"negative weight":      "version = 1\n[boost]\nx = -1\n",
		"large weight":         "version = 1\n[boost]\nx = 100.1\n",
		"non-finite weight":    "version = 1\n[boost]\nx = nan\n",
		"boost missing weight": "version = 1\n[[regex]]\npattern='x'\naction='boost'\n",
		"blacklist has weight": "version = 1\n[[regex]]\npattern='x'\naction='blacklist'\nweight=1\n",
		"unknown action":       "version = 1\n[[regex]]\npattern='x'\naction='drop'\n",
		"missing pattern":      "version = 1\n[[regex]]\naction='whitelist'\n",
		"invalid regex":        "version = 1\n[[regex]]\npattern='['\naction='whitelist'\n",
	}
	for name, raw := range tests {
		name, raw := name, raw
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseKeywordProfile("test", raw); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestCanonicalKeywordProfileName(t *testing.T) {
	t.Parallel()
	for _, invalid := range []string{
		".", "..", "../x", `x\\y`, "x.toml", "two words", "x:bad", "trailing.", "CON",
		" custom", "custom ", "\tcustom", "custom\n", "   ",
		"COM¹", "com².profile", "CoM³.data", "LPT¹", "lpt².profile", "LpT³.data",
	} {
		if _, err := CanonicalKeywordProfileName(invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	if got, err := CanonicalKeywordProfileName("我的-profile_1"); err != nil || got != "我的-profile_1" {
		t.Fatalf("canonical name = %q, %v", got, err)
	}
	if got, err := CanonicalKeywordProfileName(""); err != nil || got != DefaultKeywordProfile {
		t.Fatalf("default name = %q, %v", got, err)
	}
}

func TestResolveExplicitPaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	paths, err := Resolve(Options{Dir: filepath.Join(root, "state"), CacheDir: filepath.Join(root, "cache")})
	if err != nil {
		t.Fatal(err)
	}
	if paths.ProfilesDir != filepath.Join(root, "state", "profiles") || paths.SearchCacheDir != filepath.Join(root, "cache", "search", "v1") {
		t.Fatalf("paths = %#v", paths)
	}
}

func findLiteralFold(values []string, target, canonical string) (string, bool) {
	seen := false
	for _, value := range values {
		if strings.EqualFold(value, target) {
			if seen || value != canonical {
				return value, true
			}
			seen = true
		}
	}
	return "", false
}

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != want {
		t.Errorf("%s = %q, want %q", path, got, want)
	}
}
