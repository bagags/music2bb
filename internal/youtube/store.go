package youtube

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

type CredentialStore interface {
	Load(context.Context) ([]byte, bool, error)
	Save(context.Context, []byte) error
	Clear(context.Context) error
}

type fileCredentialStore struct{ path string }

func NewFileCredentialStore(path string) CredentialStore {
	return &fileCredentialStore{path: filepath.Clean(path)}
}

func (s *fileCredentialStore) Load(ctx context.Context) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	payload, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read YouTube credentials: %w", err)
	}
	return append([]byte(nil), payload...), true, nil
}

func (s *fileCredentialStore) Save(ctx context.Context, payload []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return atomicWrite(s.path, append([]byte(nil), payload...), 0o600)
}

func (s *fileCredentialStore) Clear(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.Remove(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("clear YouTube credentials: %w", err)
	}
	return nil
}
