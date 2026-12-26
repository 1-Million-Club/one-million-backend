package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"sync"
	"time"
)

// Fake is an in-memory Store for tests. Put stands in for the app's upload.
type Fake struct {
	mu      sync.Mutex
	objects map[string][]byte
}

// Put stores an object, as if the app had uploaded it.
func (f *Fake) Put(key string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.objects == nil {
		f.objects = map[string][]byte{}
	}
	f.objects[key] = append([]byte(nil), data...)
}

// PresignPut returns a fake link.
func (f *Fake) PresignPut(_ context.Context, key, contentType string, _ int64, _ []byte, ttl time.Duration) (Presigned, error) {
	return Presigned{URL: "https://bucket.test/" + key + "?upload", Method: "PUT",
		Headers: map[string]string{"Content-Type": contentType}, ExpiresAt: time.Now().Add(ttl)}, nil
}

// PresignGet returns a fake link.
func (f *Fake) PresignGet(_ context.Context, key string, ttl time.Duration) (Presigned, error) {
	return Presigned{URL: "https://bucket.test/" + key + "?view", Method: "GET", ExpiresAt: time.Now().Add(ttl)}, nil
}

// Head reports a stored object.
func (f *Fake) Head(_ context.Context, key string) (Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.objects[key]
	if !ok {
		return Object{}, ErrNotFound
	}
	sum := sha256.Sum256(data)
	return Object{Size: int64(len(data)), SHA256: sum[:]}, nil
}

// Open reads a stored object.
func (f *Fake) Open(_ context.Context, key string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.objects[key]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

// Save stores an object.
func (f *Fake) Save(_ context.Context, key, _ string, data []byte) error {
	f.Put(key, data)
	return nil
}

// Delete removes a stored object.
func (f *Fake) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
	return nil
}
