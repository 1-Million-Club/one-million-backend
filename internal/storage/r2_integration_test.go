package storage_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/storage"
)

// Runs against any S3-compatible server, such as MinIO:
//
//	STORAGE_TEST_ENDPOINT=http://localhost:9000 STORAGE_TEST_BUCKET=onemc-test \
//	STORAGE_TEST_KEY=minioadmin STORAGE_TEST_SECRET=minioadmin go test ./internal/storage/
func TestR2_AgainstS3Server(t *testing.T) {
	endpoint := os.Getenv("STORAGE_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("set STORAGE_TEST_ENDPOINT to run against an S3-compatible server")
	}
	store, err := storage.NewR2(storage.R2Config{
		Endpoint: endpoint, Bucket: os.Getenv("STORAGE_TEST_BUCKET"),
		AccessKeyID: os.Getenv("STORAGE_TEST_KEY"), SecretAccessKey: os.Getenv("STORAGE_TEST_SECRET"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	file := bytes.Repeat([]byte("proof "), 200)
	sum := sha256.Sum256(file)
	key := "evidence/test-" + time.Now().Format("150405.000000")

	put := func(t *testing.T, p storage.Presigned, body []byte) int {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, p.Method, p.URL, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range p.Headers {
			req.Header.Set(k, v)
		}
		req.ContentLength = int64(len(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	p, err := store.PresignPut(ctx, key, "image/jpeg", int64(len(file)), sum[:], 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("signed headers: %v", p.Headers)

	t.Run("the server saves a file itself", func(t *testing.T) {
		saved := key + "-saved"
		if err := store.Save(ctx, saved, "application/pdf", file); err != nil {
			t.Fatal(err)
		}
		if o, err := store.Head(ctx, saved); err != nil || o.Size != int64(len(file)) {
			t.Errorf("saved %+v, %v", o, err)
		}
		if err := store.Delete(ctx, saved); err != nil {
			t.Error(err)
		}
	})

	t.Run("a different file of the same size is refused", func(t *testing.T) {
		other := bytes.Repeat([]byte("forge "), 200)
		if code := put(t, p, other); code < 400 {
			t.Errorf("status %d, want a refusal", code)
		}
	})

	t.Run("a different size is refused", func(t *testing.T) {
		if code := put(t, p, file[:len(file)-1]); code < 400 {
			t.Errorf("status %d, want a refusal", code)
		}
	})

	t.Run("the described file uploads, and head and view see it", func(t *testing.T) {
		if code := put(t, p, file); code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		o, err := store.Head(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if o.Size != int64(len(file)) || (o.SHA256 != nil && !bytes.Equal(o.SHA256, sum[:])) {
			t.Errorf("head = %+v", o)
		}
		r, err := store.Open(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(r)
		_ = r.Close()
		if !bytes.Equal(got, file) {
			t.Error("read back different bytes")
		}
		v, err := store.PresignGet(ctx, key, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.Get(v.URL) //nolint:noctx // test
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("view link status %d", resp.StatusCode)
		}
	})

	t.Run("the link can't replace the file once it's there", func(t *testing.T) {
		if code := put(t, p, file); code < 400 {
			t.Errorf("status %d, want a refusal", code)
		}
	})

	t.Run("a deleted file is gone, and deleting it again is fine", func(t *testing.T) {
		for range 2 {
			if err := store.Delete(ctx, key); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.Head(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("got %v", err)
		}
	})

	t.Run("a missing object is ErrNotFound", func(t *testing.T) {
		if _, err := store.Head(ctx, key+"-missing"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("got %v", err)
		}
	})
}
