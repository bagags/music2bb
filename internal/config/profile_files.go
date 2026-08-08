package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// KeywordProfileFile describes one TOML file found in the profile directory.
type KeywordProfileFile struct {
	Name            string
	Path            string
	Default         bool
	Valid           bool
	ValidationError string
}

type keywordProfileInputError struct {
	err error
}

func (e *keywordProfileInputError) Error() string { return e.err.Error() }
func (e *keywordProfileInputError) Unwrap() error { return e.err }

// IsKeywordProfileInputError reports whether an operation failed because of
// user-supplied profile content, a name, a source path, or a collision.
func IsKeywordProfileInputError(err error) bool {
	var inputError *keywordProfileInputError
	return errors.As(err, &inputError)
}

func profileInputErrorf(format string, args ...any) error {
	return &keywordProfileInputError{err: fmt.Errorf(format, args...)}
}

// ListKeywordProfileFiles returns every TOML-shaped file in deterministic
// name order. Invalid files remain visible with their validation error.
func ListKeywordProfileFiles(paths Paths) ([]KeywordProfileFile, error) {
	entries, err := os.ReadDir(paths.ProfilesDir)
	if err != nil {
		return nil, fmt.Errorf("read keyword profile directory: %w", err)
	}
	profiles := make([]KeywordProfileFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".toml") {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil, fmt.Errorf("inspect keyword profile %q: %w", entry.Name(), infoErr)
		}
		if !info.Mode().IsRegular() {
			continue
		}

		name := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		path := filepath.Join(paths.ProfilesDir, entry.Name())
		item := KeywordProfileFile{Name: name, Path: path, Default: name == DefaultKeywordProfile}
		if filepath.Ext(entry.Name()) != ".toml" {
			item.ValidationError = "profile filename must use the .toml suffix"
		} else if payload, readErr := os.ReadFile(path); readErr != nil {
			item.ValidationError = fmt.Sprintf("read profile: %v", readErr)
		} else if _, parseErr := ParseKeywordProfile(name, string(payload)); parseErr != nil {
			item.ValidationError = parseErr.Error()
		} else {
			item.Valid = true
		}
		profiles = append(profiles, item)
	}
	sort.Slice(profiles, func(i, j int) bool {
		left := strings.ToLower(profiles[i].Name)
		right := strings.ToLower(profiles[j].Name)
		if left == right {
			return profiles[i].Name < profiles[j].Name
		}
		return left < right
	})
	return profiles, nil
}

// ImportKeywordProfile validates and atomically copies one TOML profile into
// the resolved profile directory. An empty name uses the source filename stem.
func ImportKeywordProfile(paths Paths, sourcePath, name string, force bool) (KeywordProfileFile, error) {
	extension := filepath.Ext(sourcePath)
	if !strings.EqualFold(extension, ".toml") {
		return KeywordProfileFile{}, profileInputErrorf("profile source must have a .toml suffix")
	}
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(sourcePath), extension)
	}
	canonical, err := CanonicalKeywordProfileName(name)
	if err != nil {
		return KeywordProfileFile{}, profileInputErrorf("%w", err)
	}
	sourcePath, err = filepath.Abs(sourcePath)
	if err != nil {
		return KeywordProfileFile{}, profileInputErrorf("resolve profile source: %v", err)
	}
	payload, err := os.ReadFile(sourcePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return KeywordProfileFile{}, profileInputErrorf("profile source does not exist: %s", sourcePath)
		}
		return KeywordProfileFile{}, fmt.Errorf("read profile source: %w", err)
	}
	if _, err := ParseKeywordProfile(canonical, string(payload)); err != nil {
		return KeywordProfileFile{}, profileInputErrorf("invalid profile: %v", err)
	}

	destination := filepath.Join(paths.ProfilesDir, canonical+".toml")
	if err := writeKeywordProfileFile(destination, payload, force); err != nil {
		return KeywordProfileFile{}, err
	}
	return KeywordProfileFile{Name: canonical, Path: destination, Default: canonical == DefaultKeywordProfile, Valid: true}, nil
}

// ExportKeywordProfile validates a stored profile and atomically copies its
// exact TOML bytes to destination.
func ExportKeywordProfile(paths Paths, name, destination string, force bool) (KeywordProfileFile, error) {
	canonical, err := CanonicalKeywordProfileName(name)
	if err != nil {
		return KeywordProfileFile{}, profileInputErrorf("%w", err)
	}
	payload, err := os.ReadFile(filepath.Join(paths.ProfilesDir, canonical+".toml"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return KeywordProfileFile{}, profileInputErrorf("keyword profile %q does not exist", canonical)
		}
		return KeywordProfileFile{}, fmt.Errorf("read keyword profile %q: %w", canonical, err)
	}
	if _, err := ParseKeywordProfile(canonical, string(payload)); err != nil {
		return KeywordProfileFile{}, profileInputErrorf("invalid profile: %v", err)
	}
	if strings.TrimSpace(destination) == "" {
		return KeywordProfileFile{}, profileInputErrorf("export destination is required")
	}
	destination, err = filepath.Abs(destination)
	if err != nil {
		return KeywordProfileFile{}, profileInputErrorf("resolve export destination: %v", err)
	}
	if err := writeKeywordProfileFile(destination, payload, force); err != nil {
		return KeywordProfileFile{}, err
	}
	return KeywordProfileFile{Name: canonical, Path: destination, Default: canonical == DefaultKeywordProfile, Valid: true}, nil
}

func writeKeywordProfileFile(path string, payload []byte, force bool) error {
	if info, err := os.Stat(path); err == nil {
		if info.IsDir() {
			return profileInputErrorf("destination is a directory: %s", path)
		}
		if !force {
			return profileInputErrorf("destination already exists: %s (use --force to replace it)", path)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect profile destination: %w", err)
	}
	if err := atomicWriteFileMode(path, payload, 0o644, force); err != nil {
		if errors.Is(err, errAtomicDestinationExists) {
			return profileInputErrorf("destination already exists: %s (use --force to replace it)", path)
		}
		return fmt.Errorf("write profile destination: %w", err)
	}
	return nil
}
