package main

import (
	"github.com/bagags/music2bb-go/internal/cli"
	"github.com/bagags/music2bb-go/internal/config"
)

type cliProfileStore struct {
	paths config.Paths
}

func newCLIProfileStore(configDir, cacheDir string) (*cliProfileStore, error) {
	paths, err := config.Resolve(config.Options{Dir: configDir, CacheDir: cacheDir})
	if err != nil {
		return nil, err
	}
	return &cliProfileStore{paths: paths}, nil
}

func (s *cliProfileStore) List() ([]cli.ProfileRecord, error) {
	profiles, err := config.ListKeywordProfileFiles(s.paths)
	if err != nil {
		return nil, err
	}
	result := make([]cli.ProfileRecord, len(profiles))
	for index, profile := range profiles {
		result[index] = profileRecord(profile)
	}
	return result, nil
}

func (s *cliProfileStore) Import(sourcePath, name string, force bool) (cli.ProfileRecord, error) {
	profile, err := config.ImportKeywordProfile(s.paths, sourcePath, name, force)
	if err != nil {
		return cli.ProfileRecord{}, profileStoreError(err)
	}
	return profileRecord(profile), nil
}

func (s *cliProfileStore) Export(name, destination string, force bool) (cli.ProfileRecord, error) {
	profile, err := config.ExportKeywordProfile(s.paths, name, destination, force)
	if err != nil {
		return cli.ProfileRecord{}, profileStoreError(err)
	}
	return profileRecord(profile), nil
}

func profileRecord(profile config.KeywordProfileFile) cli.ProfileRecord {
	return cli.ProfileRecord{
		Name: profile.Name, Path: profile.Path, Default: profile.Default,
		Valid: profile.Valid, ValidationError: profile.ValidationError,
	}
}

func profileStoreError(err error) error {
	return &cli.ProfileStoreError{InvalidInput: config.IsKeywordProfileInputError(err), Err: err}
}
