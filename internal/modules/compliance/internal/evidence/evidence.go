// Package evidence turns an upload into evidence, and lets it be read
// (Go ADR-0006). A browser only ever gets to write to a staging key. When the
// upload is registered, this package reads what is really there, checks it,
// hashes it, and copies exactly those bytes (the copy is conditional on the
// ETag that was read) to a permanent key no URL is ever signed for writing.
// What was hashed is what was copied is what a reviewer opens.
package evidence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/objectstore"
)

// MaxBytes is the largest file accepted.
const MaxBytes = 10 << 20

// ViewFor is how long a link to a file works.
const ViewFor = 5 * time.Minute

// The types accepted: documents, and an inspection's photos.
var (
	DocumentTypes = []string{"application/pdf", "image/jpeg", "image/png", "image/webp"}
	PhotoTypes    = []string{"image/jpeg", "image/png", "image/webp"}
)

var (
	errStorage  = httpx.NewError(503, "STORAGE_NOT_CONFIGURED", "File storage is not available right now")
	errType     = httpx.NewError(400, "UNSUPPORTED_FILE_TYPE", "This file type is not accepted")
	errUploadID = httpx.NewError(400, "INVALID_UPLOAD", "uploadId is not one of ours. Start the upload again.")
	errMissing  = httpx.NewError(400, "UPLOAD_NOT_FOUND", "The file did not arrive. Upload it again.")
	errEmpty    = httpx.NewError(400, "FILE_EMPTY", "The file is empty")
	errSize     = httpx.NewError(400, "FILE_SIZE_REQUIRED", "fileSize is required: the size of the file in bytes")
	errLarge    = httpx.NewError(400, "FILE_TOO_LARGE", "The file is larger than 10 MB")
	errContent  = httpx.NewError(400, "FILE_CONTENT_MISMATCH", "The file is not what it says it is. Upload a PDF or an image.")
	errTaken    = httpx.NewError(409, "UPLOAD_ALREADY_USED", "This upload was already registered")
	errChanged  = httpx.NewError(409, "UPLOAD_CHANGED", "The file changed while it was being checked. Upload it again.")
)

// Files is the evidence store.
type Files struct {
	Objects ports.Objects // nil or disabled: 503
	Log     *slog.Logger
}

func (f *Files) ready() error {
	if f == nil || f.Objects == nil || !f.Objects.Enabled() {
		return errStorage
	}
	return nil
}

// Owner is the server-chosen path of an owner's files, part of both keys.
func Owner(parts ...string) string { return strings.Join(parts, "/") }

// Upload is what a client needs to send a file.
type Upload struct {
	UploadURL string `json:"uploadUrl"`
	UploadID  string `json:"uploadId"`
}

// Begin gives a client a URL to put one file of one of the types and of
// exactly size bytes: the length is signed, so storage itself refuses more
// than was accepted here. Seal still measures what arrived.
func (f *Files) Begin(ctx context.Context, owner, contentType string, size int64, types []string) (Upload, error) {
	if !slices.Contains(types, contentType) {
		return Upload{}, errType
	}
	if size <= 0 {
		return Upload{}, errSize
	}
	if size > MaxBytes {
		return Upload{}, errLarge
	}
	if err := f.ready(); err != nil {
		return Upload{}, err
	}
	id := objectstore.NewUploadID()
	url, err := f.Objects.PresignPutSized(ctx, objectstore.StagingKey(owner, id), contentType, size)
	if err != nil {
		return Upload{}, err
	}
	return Upload{UploadURL: url, UploadID: id}, nil
}

// Sealed is a file that became evidence.
type Sealed struct {
	Key, SHA256, ETag, MimeType, UploadID string
	Size                                  int

	staging string
}

func sniff(b []byte) string {
	t := http.DetectContentType(b)
	if i := strings.IndexByte(t, ';'); i > 0 {
		t = t[:i]
	}
	return t
}

func storageErr(err error) error {
	switch {
	case errors.Is(err, objectstore.ErrNotConfigured):
		return errStorage
	case errors.Is(err, objectstore.ErrObjectNotFound):
		return errMissing
	case errors.Is(err, objectstore.ErrObjectChanged):
		return errChanged
	case errors.Is(err, objectstore.ErrObjectTooLarge):
		return errLarge
	}
	return err
}

// Seal checks the upload and makes its permanent copy. Nothing about the file
// is taken from the client: the key is rebuilt from the owner and the upload
// id, and the size and type are read from the bytes. The caller records the
// result, then calls Keep, or Drop when it could not.
func (f *Files) Seal(ctx context.Context, owner, uploadID string, types []string) (*Sealed, error) {
	if err := f.ready(); err != nil {
		return nil, err
	}
	if !objectstore.IsUploadID(uploadID) {
		return nil, errUploadID
	}
	from := objectstore.StagingKey(owner, uploadID)
	o, err := f.Objects.Head(ctx, from)
	if err != nil {
		return nil, storageErr(err)
	}
	if o.Size == 0 {
		return nil, errEmpty
	}
	if o.Size > MaxBytes {
		return nil, errLarge
	}
	body, err := f.Objects.Get(ctx, from, o.ETag, MaxBytes)
	if err != nil {
		return nil, storageErr(err)
	}
	if len(body) == 0 {
		return nil, errEmpty
	}
	mime := sniff(body)
	if !slices.Contains(types, mime) {
		return nil, errContent
	}
	sum := sha256.Sum256(body)
	s := &Sealed{Key: objectstore.EvidenceKey(owner), SHA256: hex.EncodeToString(sum[:]), MimeType: mime, UploadID: uploadID, Size: len(body), staging: from}
	if s.ETag, err = f.Objects.CopyIfMatch(ctx, from, o.ETag, s.Key, mime); err != nil {
		return nil, storageErr(err)
	}
	return s, nil
}

func (f *Files) remove(ctx context.Context, what, key string) {
	if err := f.Objects.Delete(context.WithoutCancel(ctx), key); err != nil && f.Log != nil {
		f.Log.Warn("evidence: could not delete "+what, "err", err.Error())
	}
}

// Keep ends a recorded upload: the staging object goes (the bucket's lifecycle
// rule for staging/ is the backstop).
func (f *Files) Keep(ctx context.Context, s *Sealed) { f.remove(ctx, "a staging object", s.staging) }

// Drop undoes a seal that cause kept from being recorded. The staging object
// stays, so the same upload can be registered again. When cause does not say
// for certain that nothing was recorded (the connection broke at the commit),
// the copy stays too: an orphan is harmless, a record without its file is not.
func (f *Files) Drop(ctx context.Context, s *Sealed, cause error) {
	var refused *httpx.Error
	var failed *pgconn.PgError
	if errors.As(cause, &refused) || errors.As(cause, &failed) || errors.Is(cause, store.ErrStale) {
		f.remove(ctx, "an unrecorded copy", s.Key)
	}
}

// Taken names the refusal when an upload was registered twice.
func Taken(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && strings.HasSuffix(pg.ConstraintName, "_uploadId_key") {
		return errTaken
	}
	return err
}

// Discard deletes a file whose row was deleted: a draft's, never reviewed.
func (f *Files) Discard(ctx context.Context, key string) {
	if f.ready() == nil {
		f.remove(ctx, "a draft's file", key)
	}
}

// Subject is a file being opened, as the audit names it.
type Subject struct {
	Entity, ID string
	Key        string
	MimeType   *string
	Version    int
	SHA256     *string
	// Owner says whose it is: merchantId, outletId, applicationId…
	Owner map[string]any
}

// Link is a short-lived URL to read one file.
type Link struct {
	URL       string     `json:"url"`
	MimeType  *string    `json:"mimeType"`
	ExpiresAt httpx.Time `json:"expiresAt"`
}

// Open gives an actor a link to a file. That it was issued is recorded first:
// no record, no link. The record says a link was issued to this actor, not
// how often it was then used.
func (f *Files) Open(ctx context.Context, s *store.Store, actor store.Actor, d Subject, now time.Time) (Link, error) {
	if err := f.ready(); err != nil {
		return Link{}, err
	}
	meta := map[string]any{"version": d.Version, "contentSha256": d.SHA256, "expiresInSeconds": int(ViewFor.Seconds())}
	for k, v := range d.Owner {
		if v != "" {
			meta[k] = v
		}
	}
	if err := s.Write(ctx, func(tx *store.Tx) error {
		return tx.Audit(ctx, actor, "document.link_issued", d.Entity, d.ID, nil, meta, now)
	}); err != nil {
		return Link{}, err
	}
	url, err := f.Objects.PresignView(ctx, d.Key, ViewFor)
	if err != nil {
		return Link{}, storageErr(err)
	}
	return Link{URL: url, MimeType: d.MimeType, ExpiresAt: httpx.Time(now.Add(ViewFor))}, nil
}

// Hash reads a file stored before files were sealed, for the backfill: its
// integrity is known from now on, not before.
func (f *Files) Hash(ctx context.Context, key string) (sum, etag string, err error) {
	if err := f.ready(); err != nil {
		return "", "", err
	}
	o, err := f.Objects.Head(ctx, key)
	if err != nil {
		return "", "", err
	}
	b, err := f.Objects.Get(ctx, key, o.ETag, 64<<20)
	if err != nil {
		return "", "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), o.ETag, nil
}
