// Package storage keeps proof files in a private bucket (Cloudflare R2 in
// production). The app never gets bucket credentials: it gets short-lived
// presigned links for one object at a time.
package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

// Presigned is a link the app uses directly against the bucket.
type Presigned struct {
	URL       string
	Method    string
	Headers   map[string]string // must be sent exactly, or the bucket refuses the request
	ExpiresAt time.Time
}

// Object is what the bucket knows about a stored file.
type Object struct {
	Size   int64
	SHA256 []byte // nil if the bucket didn't return a checksum
}

// ErrNotFound means there is no object at that key.
var ErrNotFound = errors.New("storage: object not found")

// Store is the bucket.
type Store interface {
	// PresignPut returns an upload link bound to the exact type, size and
	// SHA-256 of the file. A different file is refused by the bucket.
	PresignPut(ctx context.Context, key, contentType string, size int64, sha256 []byte, ttl time.Duration) (Presigned, error)
	// PresignGet returns a link to read the object.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (Presigned, error)
	// Head reports whether the object exists, and its size.
	Head(ctx context.Context, key string) (Object, error)
	// Open reads the object.
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	// Save stores an object from the server itself.
	Save(ctx context.Context, key, contentType string, data []byte) error
	// Delete removes the object. One that's already gone is not an error.
	Delete(ctx context.Context, key string) error
}
