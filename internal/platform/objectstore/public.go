package objectstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Public is the bucket everyone can read (Go ADR-0007). It holds only files this
// server made: nothing a user uploaded is ever put here as it came. A key is
// never reused, so a file is cached for good.
type Public struct {
	store  *Store
	origin string
}

// PublicConfig is the connection (R2_PUBLIC_*). Origin is where the files are
// served, never the storage API.
type PublicConfig struct {
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	Bucket          string
	Origin          string
}

// NewPublic builds the bucket. It makes no network call.
func NewPublic(c PublicConfig) *Public {
	return &Public{origin: strings.TrimRight(c.Origin, "/"),
		store: New(Config{Endpoint: c.Endpoint, AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, Bucket: c.Bucket})}
}

// Enabled reports whether the bucket is configured.
func (p *Public) Enabled() bool { return p != nil && p.store.Enabled() }

// URL is where a key is served; "" without a configured bucket.
func (p *Public) URL(key string) string {
	if !p.Enabled() || key == "" {
		return ""
	}
	return p.origin + "/" + escapeKey(key)
}

const forever = "public, max-age=31536000, immutable"

// Put publishes a file this server made.
func (p *Public) Put(ctx context.Context, key, contentType string, body []byte) error {
	if !p.Enabled() {
		return ErrNotConfigured
	}
	if key == "" || len(body) == 0 {
		return errors.New("objectstore: publish: nothing to publish")
	}
	size, cache := int64(len(body)), forever
	if _, err := p.store.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &p.store.bucket, Key: &key, ContentType: &contentType,
		CacheControl: &cache, ContentLength: &size, Body: bytes.NewReader(body)}); err != nil {
		return fmt.Errorf("objectstore: publish: %w", err)
	}
	return nil
}

// Delete takes a file down; a missing one is no error.
func (p *Public) Delete(ctx context.Context, key string) error {
	if !p.Enabled() {
		return ErrNotConfigured
	}
	return p.store.Delete(ctx, key)
}
