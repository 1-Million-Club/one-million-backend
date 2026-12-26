package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// R2Config points at a bucket. Endpoint defaults to the account's R2
// endpoint; set it to use MinIO or another S3-compatible store locally.
type R2Config struct {
	AccountID       string
	AccessKeyID     string
	SecretAccessKey string
	Bucket          string
	Endpoint        string
}

// R2 is a Store on Cloudflare R2, through its S3 API.
type R2 struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
}

// NewR2 builds the client. It makes no network calls.
func NewR2(c R2Config) (*R2, error) {
	if c.Bucket == "" || c.AccessKeyID == "" || c.SecretAccessKey == "" {
		return nil, errors.New("storage: bucket, access key and secret are required")
	}
	endpoint, custom := c.Endpoint, c.Endpoint != ""
	if !custom {
		if c.AccountID == "" {
			return nil, errors.New("storage: an account ID or endpoint is required")
		}
		endpoint = "https://" + c.AccountID + ".r2.cloudflarestorage.com"
	}
	client := s3.New(s3.Options{
		Region:       "auto",
		BaseEndpoint: aws.String(endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider(c.AccessKeyID, c.SecretAccessKey, ""),
		// R2's own endpoint uses virtual-hosted addresses, as in Cloudflare's
		// Go example. Custom endpoints (local test servers) need path style.
		UsePathStyle: custom,
		// We send our own SHA-256; don't let the SDK add a CRC to presigned links.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return &R2{client: client, presign: s3.NewPresignClient(client), bucket: c.Bucket}, nil
}

func headers(h http.Header) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		if strings.EqualFold(k, "Host") || len(v) == 0 {
			continue
		}
		out[k] = v[0]
	}
	return out
}

// PresignPut signs Content-Type, Content-Length, x-amz-checksum-sha256 and
// If-None-Match: *. R2 documents enforcing the type; the others are signed
// too, and If-None-Match stops a reused link from replacing a file after
// we've checked it. The server still checks size and hash itself before a
// file is attached, since R2 doesn't document enforcing them.
func (r *R2) PresignPut(ctx context.Context, key, contentType string, size int64, sha256 []byte, ttl time.Duration) (Presigned, error) {
	req, err := r.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:            aws.String(r.bucket),
		Key:               aws.String(key),
		ContentType:       aws.String(contentType),
		ContentLength:     aws.Int64(size),
		ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
		ChecksumSHA256:    aws.String(base64.StdEncoding.EncodeToString(sha256)),
		IfNoneMatch:       aws.String("*"),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return Presigned{}, fmt.Errorf("storage: presigning upload: %w", err)
	}
	return Presigned{URL: req.URL, Method: req.Method, Headers: headers(req.SignedHeader), ExpiresAt: time.Now().Add(ttl)}, nil
}

// Save uploads an object directly.
func (r *R2) Save(ctx context.Context, key, contentType string, data []byte) error {
	if _, err := r.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(r.bucket), Key: aws.String(key), ContentType: aws.String(contentType), Body: bytes.NewReader(data),
	}); err != nil {
		return fmt.Errorf("storage: saving: %w", err)
	}
	return nil
}

// PresignGet signs a read link.
func (r *R2) PresignGet(ctx context.Context, key string, ttl time.Duration) (Presigned, error) {
	req, err := r.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)},
		s3.WithPresignExpires(ttl))
	if err != nil {
		return Presigned{}, fmt.Errorf("storage: presigning view: %w", err)
	}
	return Presigned{URL: req.URL, Method: req.Method, Headers: headers(req.SignedHeader), ExpiresAt: time.Now().Add(ttl)}, nil
}

func notFound(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NotFound", "NoSuchKey":
			return true
		}
	}
	var nf *types.NotFound
	var nsk *types.NoSuchKey
	return errors.As(err, &nf) || errors.As(err, &nsk)
}

// Head checks the object, asking for its stored checksum.
func (r *R2) Head(ctx context.Context, key string) (Object, error) {
	out, err := r.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(r.bucket), Key: aws.String(key), ChecksumMode: types.ChecksumModeEnabled,
	})
	if err != nil {
		if notFound(err) {
			return Object{}, ErrNotFound
		}
		return Object{}, fmt.Errorf("storage: head: %w", err)
	}
	o := Object{Size: aws.ToInt64(out.ContentLength)}
	if out.ChecksumSHA256 != nil {
		if sum, err := base64.StdEncoding.DecodeString(*out.ChecksumSHA256); err == nil {
			o.SHA256 = sum
		}
	}
	return o, nil
}

// Open reads the object.
func (r *R2) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := r.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)})
	if err != nil {
		if notFound(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("storage: get: %w", err)
	}
	return out.Body, nil
}

// Delete removes the object. S3 deletes succeed when the key doesn't exist.
func (r *R2) Delete(ctx context.Context, key string) error {
	if _, err := r.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)}); err != nil && !notFound(err) {
		return fmt.Errorf("storage: delete: %w", err)
	}
	return nil
}
