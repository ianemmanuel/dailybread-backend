// Package objectstore is the platform's private object storage: signed
// uploads, signed downloads and deletes against the Cloudflare R2 bucket the
// Express backend already uses (S3-compatible; ADR-0005). The bucket is
// private and the database holds only keys; a browser uploads straight to a
// signed URL, so the backend never sees the bytes.
package objectstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Config is the R2 connection, from the same variables as the Express backend
// (R2_ENDPOINT, R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY, R2_BUCKET_NAME,
// R2_UPLOAD_EXPIRY_SECONDS, R2_VIEW_EXPIRY_SECONDS).
type Config struct {
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	Bucket          string
	UploadExpiry    time.Duration
	ViewExpiry      time.Duration
}

// ErrNotConfigured: storage is not set up in this environment.
var ErrNotConfigured = errors.New("objectstore: not configured")

// Store signs and deletes. The zero value and a nil *Store are "not
// configured": every call answers ErrNotConfigured.
type Store struct {
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
	upload  time.Duration
	view    time.Duration
}

// New builds the store. It makes no network call.
func New(cfg Config) *Store {
	client := s3.New(s3.Options{
		Region:       "auto",
		BaseEndpoint: aws.String(cfg.Endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		UsePathStyle: true,
		// A presigned PUT must carry only what the browser will send: the SDK's
		// default checksum parameters would be signed into the URL and break it.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return &Store{client: client, presign: s3.NewPresignClient(client), bucket: cfg.Bucket, upload: cfg.UploadExpiry, view: cfg.ViewExpiry}
}

// Enabled reports whether storage is configured.
func (s *Store) Enabled() bool { return s != nil && s.client != nil }

// PresignPut returns a URL a browser PUTs the file to; the content type is
// part of the signature, so the upload must send the same one.
func (s *Store) PresignPut(ctx context.Context, key, contentType string) (string, error) {
	return s.presignPut(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: &key, ContentType: &contentType})
}

// PresignPutSized is PresignPut for a file of exactly size bytes: the length
// is part of the signature too, so storage refuses any other. A browser sends
// a file's length by itself.
func (s *Store) PresignPutSized(ctx context.Context, key, contentType string, size int64) (string, error) {
	if size <= 0 {
		return "", errors.New("objectstore: sign upload: no size")
	}
	return s.presignPut(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: &key, ContentType: &contentType, ContentLength: &size})
}

func (s *Store) presignPut(ctx context.Context, in *s3.PutObjectInput) (string, error) {
	if !s.Enabled() {
		return "", ErrNotConfigured
	}
	r, err := s.presign.PresignPutObject(ctx, in, s3.WithPresignExpires(s.upload))
	if err != nil {
		return "", fmt.Errorf("objectstore: sign upload: %w", err)
	}
	return r.URL, nil
}

// PresignGet returns a short-lived URL to read the object.
func (s *Store) PresignGet(ctx context.Context, key string) (string, error) {
	if !s.Enabled() {
		return "", ErrNotConfigured
	}
	r, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key}, s3.WithPresignExpires(s.view))
	if err != nil {
		return "", fmt.Errorf("objectstore: sign download: %w", err)
	}
	return r.URL, nil
}

// Delete removes the object (deleting a missing key is not an error in S3).
func (s *Store) Delete(ctx context.Context, key string) error {
	if !s.Enabled() {
		return ErrNotConfigured
	}
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}); err != nil {
		return fmt.Errorf("objectstore: delete: %w", err)
	}
	return nil
}
