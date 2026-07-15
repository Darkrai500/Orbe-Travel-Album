package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalPut(t *testing.T) {
	baseDir := t.TempDir()
	srcDir := t.TempDir()

	const baseURL = "http://localhost:8080/files"
	const key = "trips/2024/photo.jpg"
	const content = "fake jpeg bytes"

	// Write known bytes to source file.
	srcPath := filepath.Join(srcDir, "photo.jpg")
	if err := os.WriteFile(srcPath, []byte(content), 0600); err != nil {
		t.Fatalf("write source file: %v", err)
	}

	store, err := NewLocal(baseDir, baseURL)
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}

	ctx := context.Background()
	url, err := store.Put(ctx, key, srcPath)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Verify returned URL has the expected prefix.
	if !strings.HasPrefix(url, baseURL) {
		t.Errorf("URL %q does not start with %q", url, baseURL)
	}

	// Verify destination has the same content.
	dstPath := filepath.Join(baseDir, key)
	got, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatalf("read dest file: %v", err)
	}
	if string(got) != content {
		t.Errorf("dest content = %q; want %q", got, content)
	}
}

func TestLocalDelete(t *testing.T) {
	baseDir := t.TempDir()
	srcDir := t.TempDir()

	const baseURL = "http://localhost:8080/files"
	const key = "trips/2024/delete-me.jpg"

	// Write source file.
	srcPath := filepath.Join(srcDir, "delete-me.jpg")
	if err := os.WriteFile(srcPath, []byte("data"), 0600); err != nil {
		t.Fatalf("write source file: %v", err)
	}

	store, err := NewLocal(baseDir, baseURL)
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}

	ctx := context.Background()

	// Put the file.
	if _, err := store.Put(ctx, key, srcPath); err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Delete it and verify it is gone.
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	dstPath := filepath.Join(baseDir, key)
	if _, err := os.Stat(dstPath); !os.IsNotExist(err) {
		t.Errorf("expected file to be removed, stat err = %v", err)
	}

	// Delete again (non-existent) must return nil.
	if err := store.Delete(ctx, key); err != nil {
		t.Errorf("second Delete returned non-nil error: %v", err)
	}
}
