package objectstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// What the sealing of evidence needs (Go ADR-0006): what an object really is,
// its bytes, and a copy that only happens while it is still that object.

var (
	// ErrObjectNotFound: nothing is stored under the key.
	ErrObjectNotFound = errors.New("objectstore: no such object")
	// ErrObjectChanged: the object is no longer the one that was read (its ETag
	// differs).
	ErrObjectChanged = errors.New("objectstore: the object changed")
	// ErrObjectTooLarge: the object is larger than the caller accepts.
	ErrObjectTooLarge = errors.New("objectstore: the object is too large")
)

// Object is what storage says an object is.
type Object struct {
	ETag        string
	Size        int64
	ContentType string
}

func objectErr(op string, err error) error {
	var missing *types.NotFound
	var noKey *types.NoSuchKey
	var api smithy.APIError
	var resp *smithyhttp.ResponseError
	switch {
	case errors.As(err, &missing) || errors.As(err, &noKey):
		return ErrObjectNotFound
	case errors.As(err, &api) && api.ErrorCode() == "PreconditionFailed":
		return ErrObjectChanged
	case errors.As(err, &resp) && resp.HTTPStatusCode() == http.StatusPreconditionFailed:
		return ErrObjectChanged
	case errors.As(err, &resp) && resp.HTTPStatusCode() == http.StatusNotFound:
		return ErrObjectNotFound
	}
	return fmt.Errorf("objectstore: %s: %w", op, err)
}

// Head reads what an object is, without its bytes.
func (s *Store) Head(ctx context.Context, key string) (Object, error) {
	if !s.Enabled() {
		return Object{}, ErrNotConfigured
	}
	r, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return Object{}, objectErr("head", err)
	}
	return Object{ETag: aws.ToString(r.ETag), Size: aws.ToInt64(r.ContentLength), ContentType: aws.ToString(r.ContentType)}, nil
}

// Get reads an object of at most limit bytes, only while its ETag is etag
// ("" reads whatever is there).
func (s *Store) Get(ctx context.Context, key, etag string, limit int64) ([]byte, error) {
	if !s.Enabled() {
		return nil, ErrNotConfigured
	}
	in := &s3.GetObjectInput{Bucket: &s.bucket, Key: &key}
	if etag != "" {
		in.IfMatch = &etag
	}
	r, err := s.client.GetObject(ctx, in)
	if err != nil {
		return nil, objectErr("read", err)
	}
	defer func() { _ = r.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("objectstore: read: %w", err)
	}
	if int64(len(b)) > limit {
		return nil, ErrObjectTooLarge
	}
	return b, nil
}

// CopyIfMatch copies from to to inside the bucket, only while from's ETag is
// etag, and gives the copy contentType. It returns the copy's ETag.
func (s *Store) CopyIfMatch(ctx context.Context, from, etag, to, contentType string) (string, error) {
	if !s.Enabled() {
		return "", ErrNotConfigured
	}
	r, err := s.client.CopyObject(ctx, &s3.CopyObjectInput{Bucket: &s.bucket, Key: &to, CopySource: aws.String(s.bucket + "/" + escapeKey(from)),
		CopySourceIfMatch: &etag, ContentType: &contentType, MetadataDirective: types.MetadataDirectiveReplace})
	if err != nil {
		return "", objectErr("copy", err)
	}
	if r.CopyObjectResult == nil || aws.ToString(r.CopyObjectResult.ETag) == "" {
		return "", errors.New("objectstore: copy: no ETag in the answer")
	}
	return aws.ToString(r.CopyObjectResult.ETag), nil
}

func escapeKey(key string) string {
	p := strings.Split(key, "/")
	for i := range p {
		p[i] = url.PathEscape(p[i])
	}
	return strings.Join(p, "/")
}

// PresignView is a URL to read an object for ttl.
func (s *Store) PresignView(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if !s.Enabled() {
		return "", ErrNotConfigured
	}
	r, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("objectstore: sign download: %w", err)
	}
	return r.URL, nil
}

// The evidence keys. An upload URL is only ever signed for a staging key; the
// permanent key of a sealed file is never signed for writing. The lifecycle
// rule that empties staging/ is the backstop for uploads never registered.
const (
	stagingRoot  = "staging"
	evidenceRoot = "evidence"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// NewUploadID names one upload.
func NewUploadID() string { return newID() }

// IsUploadID reports whether id has the shape NewUploadID gives.
func IsUploadID(id string) bool { return uuidRe.MatchString(id) }

// StagingKey is where an upload waits: staging/<owner>/<uploadId>. owner is
// server-chosen path segments; the caller never sends a key.
func StagingKey(owner, uploadID string) string { return stagingRoot + "/" + owner + "/" + uploadID }

// EvidenceKey is a fresh permanent key: evidence/<owner>/<uuid>.
func EvidenceKey(owner string) string { return evidenceRoot + "/" + owner + "/" + newID() }
