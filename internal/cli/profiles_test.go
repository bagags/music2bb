package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type recordingProfileStore struct {
	profiles     []ProfileRecord
	listErr      error
	importResult ProfileRecord
	importErr    error
	importSource string
	importName   string
	importForce  bool
	exportResult ProfileRecord
	exportErr    error
	exportName   string
	exportTarget string
	exportForce  bool
}

func (s *recordingProfileStore) List() ([]ProfileRecord, error) {
	return append([]ProfileRecord(nil), s.profiles...), s.listErr
}

func (s *recordingProfileStore) Import(sourcePath, name string, force bool) (ProfileRecord, error) {
	s.importSource, s.importName, s.importForce = sourcePath, name, force
	return s.importResult, s.importErr
}

func (s *recordingProfileStore) Export(name, destination string, force bool) (ProfileRecord, error) {
	s.exportName, s.exportTarget, s.exportForce = name, destination, force
	return s.exportResult, s.exportErr
}

func TestProfilesListShowsPathsDefaultsAndValidation(t *testing.T) {
	store := &recordingProfileStore{profiles: []ProfileRecord{
		{Name: "broken", Path: `C:\Users\test\AppData\Roaming\music2bb\profiles\broken.toml`, ValidationError: "parse failed"},
		{Name: "default", Path: `C:\Users\test\AppData\Roaming\music2bb\profiles\default.toml`, Default: true, Valid: true},
	}}
	app, out, errOut := testApp(&fakeBackend{})
	app.Profiles = store
	if exit := app.Run(context.Background(), []string{"profiles", "list", "--config-dir", `C:\portable`}); exit != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %q", exit, errOut.String())
	}
	for _, want := range []string{
		"NAME\tSTATUS\tDEFAULT\tPATH\n",
		"broken\tinvalid: parse failed\tno\tC:\\Users\\test",
		"default\tvalid\tyes\tC:\\Users\\test",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("output %q does not contain %q", out.String(), want)
		}
	}
}

func TestProfilesImportPassesNameForceAndMapsInputErrors(t *testing.T) {
	store := &recordingProfileStore{importResult: ProfileRecord{Name: "classical", Path: "/config/profiles/classical.toml", Valid: true}}
	app, out, errOut := testApp(&fakeBackend{})
	app.Profiles = store
	if exit := app.Run(context.Background(), []string{"profiles", "import", "download.toml", "--name", "classical", "--force"}); exit != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %q", exit, errOut.String())
	}
	if store.importSource != "download.toml" || store.importName != "classical" || !store.importForce {
		t.Fatalf("import call = source %q name %q force %v", store.importSource, store.importName, store.importForce)
	}
	if !strings.Contains(out.String(), "imported\tclassical\t/config/profiles/classical.toml") {
		t.Fatalf("output = %q", out.String())
	}

	store.importErr = &ProfileStoreError{InvalidInput: true, Err: errors.New("invalid TOML")}
	if exit := app.Run(context.Background(), []string{"profiles", "import", "bad.toml"}); exit != ExitInvalidInput {
		t.Fatalf("invalid exit = %d, stderr = %q", exit, errOut.String())
	}
}

func TestProfilesExportUsesOutputOrDownloadsAndForce(t *testing.T) {
	store := &recordingProfileStore{exportResult: ProfileRecord{Name: "custom", Path: "/exports/custom.toml", Valid: true}}
	app, out, errOut := testApp(&fakeBackend{})
	app.Profiles = store
	if exit := app.Run(context.Background(), []string{"profiles", "export", "custom", "-o", "/exports/custom.toml", "--force"}); exit != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %q", exit, errOut.String())
	}
	if store.exportName != "custom" || store.exportTarget != "/exports/custom.toml" || !store.exportForce {
		t.Fatalf("export call = name %q target %q force %v", store.exportName, store.exportTarget, store.exportForce)
	}
	if !strings.Contains(out.String(), "exported\tcustom\t/exports/custom.toml") {
		t.Fatalf("output = %q", out.String())
	}

	app.downloadsDir = func() (string, error) { return "/home/test/Downloads", nil }
	store.exportForce = true
	if exit := app.Run(context.Background(), []string{"profiles", "export", "custom"}); exit != ExitSuccess {
		t.Fatalf("downloads exit = %d, stderr = %q", exit, errOut.String())
	}
	if store.exportTarget != "/home/test/Downloads/custom.toml" || store.exportForce {
		t.Fatalf("downloads export = target %q force %v", store.exportTarget, store.exportForce)
	}
}

func TestResolveDownloadsDirUsesNativeConventions(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "test")
	noEnv := func(string) string { return "" }
	missing := func(string) ([]byte, error) { return nil, os.ErrNotExist }
	for _, goos := range []string{"windows", "darwin", "freebsd"} {
		if got := resolveDownloadsDir(goos, home, noEnv, missing); got != filepath.Join(home, "Downloads") {
			t.Fatalf("%s downloads = %q", goos, got)
		}
	}

	env := func(name string) string {
		if name == "XDG_DOWNLOAD_DIR" {
			return "$HOME/Transfers"
		}
		return ""
	}
	if got := resolveDownloadsDir("linux", home, env, missing); got != filepath.Join(home, "Transfers") {
		t.Fatalf("linux env downloads = %q", got)
	}

	readXDG := func(path string) ([]byte, error) {
		if path != filepath.Join(home, ".config", "user-dirs.dirs") {
			t.Fatalf("XDG path = %q", path)
		}
		return []byte("XDG_DOWNLOAD_DIR=\"$HOME/Downloads Local\"\n"), nil
	}
	if got := resolveDownloadsDir("linux", home, noEnv, readXDG); got != filepath.Join(home, "Downloads Local") {
		t.Fatalf("linux configured downloads = %q", got)
	}

	malformed := func(string) ([]byte, error) { return []byte("XDG_DOWNLOAD_DIR=\"$OTHER/Downloads\"\n"), nil }
	if got := resolveDownloadsDir("linux", home, noEnv, malformed); got != filepath.Join(home, "Downloads") {
		t.Fatalf("linux fallback downloads = %q", got)
	}
}
