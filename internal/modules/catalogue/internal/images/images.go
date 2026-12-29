// Package images is the catalogue's photos: a menu item's, a menu's and a
// cuisine's (menu PLAN §7.4; Go ADR-0007): an
// upload is staged privately, checked and re-encoded, and only the result is
// public. Re-encoding is what makes it safe: it drops the location a phone
// writes into a photo, and anything hidden behind the pixels.
//
// Storage is reached outside the database transaction: a photo is published
// first, and taken down again if the save fails. What is left behind by a crash
// is a file nobody refers to, never a broken item.
package images

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/objectstore"
)

// Private is the bucket uploads and originals are kept in (objectstore.Store).
type Private interface {
	Enabled() bool
	PresignPutSized(ctx context.Context, key, contentType string, size int64) (string, error)
	Head(ctx context.Context, key string) (objectstore.Object, error)
	Get(ctx context.Context, key, etag string, limit int64) ([]byte, error)
	CopyIfMatch(ctx context.Context, from, etag, to, contentType string) (string, error)
	Delete(ctx context.Context, key string) error
}

// Public is the bucket customers are served from (objectstore.Public).
type Public interface {
	Enabled() bool
	URL(key string) string
	Put(ctx context.Context, key, contentType string, body []byte) error
	Delete(ctx context.Context, key string) error
}

// Service stages, publishes and removes photos. Either bucket may be unset:
// then an upload answers 503 and everything else works.
type Service struct {
	Private Private
	Public  Public
	// decoding bounds the memory photos take: one of 40 megapixels is about 160 MB.
	decoding chan struct{}
}

// New returns a service with no storage yet.
func New() *Service { return &Service{decoding: make(chan struct{}, 2)} }

const (
	maxBytes = 5 << 20
)

// Shape is what a photo is made into, and where it is kept: the places the
// Express backend kept them in, which go on.
type Shape struct {
	// minEdge is the least its shorter side may be. square: it is cut to its middle,
	// at most that many pixels a side; 0 keeps the whole photo.
	minEdge, square    int
	originals, masters string
}

var (
	// Item is sold by its photo.
	Item = Shape{minEdge: 600, originals: "meal-images/", masters: "meals/"}
	// Menu may be shown by a small logo, as it could be when Express kept them.
	Menu = Shape{minEdge: 256, originals: "meal-images/", masters: "meals/"}
	// Cuisine is a tile of the platform's own.
	Cuisine = Shape{minEdge: 900, square: 512, originals: "catalog/cuisine-originals/", masters: "catalog/cuisine/"}
)

// CuisineOwner owns the uploads of a cuisine's picture, as a merchant's id owns
// its photos'.
func CuisineOwner(cuisineID string) string { return "cuisines/" + cuisineID }

func bad(code, msg string) error { return httpx.NewError(http.StatusBadRequest, code, msg) }

var (
	errStorage  = httpx.NewError(http.StatusServiceUnavailable, "STORAGE_NOT_CONFIGURED", "Photo uploads are not available right now.")
	errMissing  = bad("UPLOAD_NOT_FOUND", "That upload could not be found. Try adding the photo again.")
	errTooLarge = bad("FILE_TOO_LARGE", "That photo is too large. The most is 5 MB.")
	errKind     = bad("UNSUPPORTED_MEDIA_TYPE", "Use a JPEG, PNG or WebP photo.")
	errEmpty    = bad("EMPTY_FILE", "That file is empty.")
)

var extensions = map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp"}

func (s *Service) ready() bool {
	return s.Private != nil && s.Private.Enabled() && s.Public != nil && s.Public.Enabled()
}

func staged(merchantID, uploadID string) string {
	return objectstore.StagingKey("catalogue/"+merchantID, uploadID)
}

// Stage is where a browser puts one photo: its type and exact size are signed.
func (s *Service) Stage(ctx context.Context, merchantID, contentType string, size int64) (uploadID, url string, err error) {
	switch {
	case extensions[contentType] == "":
		return "", "", errKind
	case size <= 0:
		return "", "", errEmpty
	case size > maxBytes:
		return "", "", errTooLarge
	case !s.ready():
		return "", "", errStorage
	}
	uploadID = objectstore.NewUploadID()
	url, err = s.Private.PresignPutSized(ctx, staged(merchantID, uploadID), contentType, size)
	return uploadID, url, err
}

// Unstage drops uploads that will not be used, or were. The key holds the
// merchant, so another's is never touched. Best effort: storage empties the
// staging area by itself.
func (s *Service) Unstage(ctx context.Context, merchantID string, uploadIDs ...string) {
	for _, id := range uploadIDs {
		if s.ready() && objectstore.IsUploadID(id) {
			s.drop(ctx, s.Private, staged(merchantID, id))
		}
	}
}

// Published is a photo that is public but not yet on an item.
type Published struct {
	UploadID, OriginalKey, ImageKey, Blur string
	Width, Height                         int
}

// Publish turns staged uploads into public photos of a shape, all or none.
func (s *Service) Publish(ctx context.Context, merchantID string, uploadIDs []string, as Shape) ([]Published, error) {
	out := []Published{}
	for _, id := range uploadIDs {
		p, err := s.publish(ctx, merchantID, id, as)
		if err != nil {
			s.Withdraw(ctx, out)
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *Service) publish(ctx context.Context, merchantID, uploadID string, as Shape) (Published, error) {
	if !objectstore.IsUploadID(uploadID) {
		return Published{}, errMissing
	}
	if !s.ready() {
		return Published{}, errStorage
	}
	from := staged(merchantID, uploadID)
	is, err := s.Private.Head(ctx, from)
	if errors.Is(err, objectstore.ErrObjectNotFound) {
		return Published{}, errMissing
	}
	if err != nil {
		return Published{}, err
	}
	m, err := s.encode(ctx, from, is, as)
	if err != nil {
		var refused *httpx.Error
		if errors.As(err, &refused) { // useless as it is: nothing to try again with
			s.Unstage(ctx, merchantID, uploadID)
		}
		return Published{}, err
	}
	p := Published{UploadID: uploadID, ImageKey: as.masters + objectstore.NewUploadID() + ".jpg", Blur: m.blur, Width: m.width, Height: m.height,
		OriginalKey: as.originals + merchantID + "/" + objectstore.NewUploadID() + "." + extensions[m.source]}
	if err := s.Public.Put(ctx, p.ImageKey, "image/jpeg", m.jpeg); err != nil {
		return Published{}, err
	}
	// The original is kept, privately, so that another size can be made one day.
	if _, err := s.Private.CopyIfMatch(ctx, from, is.ETag, p.OriginalKey, m.source); err != nil {
		s.drop(ctx, s.Public, p.ImageKey)
		if errors.Is(err, objectstore.ErrObjectChanged) || errors.Is(err, objectstore.ErrObjectNotFound) {
			return Published{}, errMissing
		}
		return Published{}, err
	}
	return p, nil
}

// encode reads one upload and makes its public form.
func (s *Service) encode(ctx context.Context, key string, is objectstore.Object, as Shape) (master, error) {
	switch {
	case is.Size == 0:
		return master{}, errEmpty
	case is.Size > maxBytes:
		return master{}, errTooLarge
	}
	select {
	case s.decoding <- struct{}{}:
		defer func() { <-s.decoding }()
	case <-ctx.Done():
		return master{}, ctx.Err()
	}
	b, err := s.Private.Get(ctx, key, is.ETag, maxBytes)
	switch {
	case errors.Is(err, objectstore.ErrObjectNotFound), errors.Is(err, objectstore.ErrObjectChanged):
		return master{}, errMissing
	case errors.Is(err, objectstore.ErrObjectTooLarge):
		return master{}, errTooLarge
	case err != nil:
		return master{}, err
	}
	return transform(b, as)
}

// Withdraw takes published photos down again: the save they were for failed.
func (s *Service) Withdraw(ctx context.Context, ps []Published) {
	for _, p := range ps {
		s.Remove(ctx, p.OriginalKey, p.ImageKey)
	}
}

// Remove deletes the files of a photo no item has any more. Best effort.
func (s *Service) Remove(ctx context.Context, originalKey, imageKey string) {
	if s.ready() {
		s.drop(ctx, s.Public, imageKey)
		s.drop(ctx, s.Private, originalKey)
	}
}

func (s *Service) drop(ctx context.Context, from interface {
	Delete(context.Context, string) error
}, key string) {
	// The save stands, or has failed, whatever happens here.
	if err := from.Delete(context.WithoutCancel(ctx), key); err != nil {
		logger.FromContext(ctx).Warn("a menu photo file was not deleted", "key", key, "err", err.Error())
	}
}

// View is a photo as the apps show it. The id says "keep this one" in a save.
type View struct {
	ID          string  `json:"id"`
	URL         *string `json:"url"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	BlurDataURL string  `json:"blurDataUrl"`
}

// View renders a photo; its URL is null while no public bucket is configured.
func (s *Service) View(i sqlc.MenuItemImage) View {
	return View{ID: i.ID, URL: s.url(i.ImageKey), Width: int(i.Width), Height: int(i.Height), BlurDataURL: i.BlurDataUrl}
}

func (s *Service) url(key string) *string {
	if s.Public != nil {
		if u := s.Public.URL(key); u != "" {
			return &u
		}
	}
	return nil
}

// CuisineView renders a cuisine's picture as the platform's own apps get it: nil
// when it has none, or while no public bucket is configured.
func (s *Service) CuisineView(key, blur, alt pgtype.Text, width, height pgtype.Int4) *Picture {
	u := s.url(key.String)
	if !key.Valid || u == nil {
		return nil
	}
	p := &Picture{URL: *u, Width: width.Int32, Height: height.Int32}
	if blur.Valid {
		p.BlurDataURL = &blur.String
	}
	if alt.Valid {
		p.Alt = &alt.String
	}
	return p
}

// Picture is a cuisine's.
type Picture struct {
	URL         string  `json:"url"`
	Width       int32   `json:"width"`
	Height      int32   `json:"height"`
	BlurDataURL *string `json:"blurDataUrl"`
	Alt         *string `json:"alt"`
}

// MenuView renders a menu's picture, nil when it has none. It has no id of its own.
func (s *Service) MenuView(m sqlc.CatalogueMenu) *View {
	if !m.ImageKey.Valid {
		return nil
	}
	return &View{ID: m.ID, URL: s.url(m.ImageKey.String), Width: int(m.ImageWidth.Int32), Height: int(m.ImageHeight.Int32), BlurDataURL: m.ImageBlurDataUrl.String}
}
