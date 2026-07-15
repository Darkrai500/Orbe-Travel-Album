package storage

import (
	"context"
	"errors"
)

// ErrNotFound is returned when a requested object does not exist in the store.
var ErrNotFound = errors.New("storage: not found")

// Store is the interface that wraps basic object storage operations.
type Store interface {
	// Put stores the file at srcPath under key and returns the URL clients
	// use to fetch it.
	Put(ctx context.Context, key, srcPath string) (string, error)

	// Delete removes the stored object. It is idempotent: if the key is not
	// found the call returns nil.
	Delete(ctx context.Context, key string) error
}
