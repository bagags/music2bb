package state

import (
	"path/filepath"

	"github.com/bagags/music2bb-go/internal/config"
)

// ProfileRecord describes one keyword profile shown by the desktop UI.
type ProfileRecord struct {
	Name            string
	Path            string
	Default         bool
	Valid           bool
	ValidationError string
}

// ProfileStore exposes the same validated profile file operations as the CLI.
type ProfileStore struct{ paths config.Paths }

func NewProfileStore(configDir string) (*ProfileStore, error) {
	paths, err := config.Resolve(config.Options{Dir: configDir})
	if err != nil {
		return nil, err
	}
	return &ProfileStore{paths: paths}, nil
}

func (s *ProfileStore) List() ([]ProfileRecord, error) {
	items, err := config.ListKeywordProfileFiles(s.paths)
	if err != nil {
		return nil, err
	}
	result := make([]ProfileRecord, len(items))
	for index, item := range items {
		result[index] = ProfileRecord{Name: item.Name, Path: item.Path, Default: item.Default, Valid: item.Valid, ValidationError: item.ValidationError}
	}
	return result, nil
}

func (s *ProfileStore) Import(sourcePath, name string, force bool) (ProfileRecord, error) {
	item, err := config.ImportKeywordProfile(s.paths, sourcePath, name, force)
	if err != nil {
		return ProfileRecord{}, err
	}
	return ProfileRecord{Name: item.Name, Path: item.Path, Default: item.Default, Valid: item.Valid, ValidationError: item.ValidationError}, nil
}

func (s *ProfileStore) Export(name, destination string, force bool) (ProfileRecord, error) {
	if destination != "" && filepath.Ext(destination) == "" {
		destination += ".toml"
	}
	item, err := config.ExportKeywordProfile(s.paths, name, destination, force)
	if err != nil {
		return ProfileRecord{}, err
	}
	return ProfileRecord{Name: item.Name, Path: item.Path, Default: item.Default, Valid: item.Valid, ValidationError: item.ValidationError}, nil
}
