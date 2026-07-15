package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Local is a Store that persists objects on the local filesystem and serves
// them under a configurable base URL.
type Local struct {
	BaseDir string
	BaseURL string
}

// NewLocal creates a Local store rooted at baseDir. The directory is created
// if it does not exist. baseURL is the HTTP prefix used to build the URLs
// returned by Put.
func NewLocal(baseDir, baseURL string) (*Local, error) {
	if err := os.MkdirAll(baseDir, 0750); err != nil {
		return nil, fmt.Errorf("storage: create base dir: %w", err)
	}
	return &Local{
		BaseDir: baseDir,
		BaseURL: strings.TrimRight(baseURL, "/"),
	}, nil
}

// Put copies the file at srcPath to BaseDir/key and returns the public URL.
func (l *Local) Put(ctx context.Context, key, srcPath string) (string, error) {
	dst := filepath.Join(l.BaseDir, key)
	if err := os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
		return "", fmt.Errorf("storage: create key dir: %w", err)
	}

	src, err := os.Open(srcPath)
	if err != nil {
		return "", fmt.Errorf("storage: open source: %w", err)
	}
	defer src.Close()

	out, err := os.Create(dst)
	if err != nil {
		return "", fmt.Errorf("storage: create dest: %w", err)
	}
	defer out.Close()

	if _, err := io.Copy(out, src); err != nil {
		return "", fmt.Errorf("storage: copy: %w", err)
	}

	return l.BaseURL + "/" + key, nil
}

// Delete removes BaseDir/key. It is idempotent: a missing key returns nil.
func (l *Local) Delete(ctx context.Context, key string) error {
	err := os.Remove(filepath.Join(l.BaseDir, key))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
