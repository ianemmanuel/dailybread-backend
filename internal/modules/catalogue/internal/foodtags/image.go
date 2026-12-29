package foodtags

import (
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/storefront"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// A cuisine's picture is a global admin's. The new one is public before the
// cuisine points at it, and the old one's files go only once it does: whatever
// fails, the cuisine has a picture that is there.

// Upload: POST /api/admin/v1/catalogue/cuisines/{tagId}/image/uploads
func (h *Handlers) Upload(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		ContentType string `json:"contentType"`
		FileSize    int64  `json:"fileSize"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if !actorOf(r).scope.IsGlobal() {
		return errGlobal
	}
	if err := h.exists(r); err != nil {
		return err
	}
	id, url, err := h.Images.Stage(r.Context(), images.CuisineOwner(r.PathValue("tagId")), b.ContentType, b.FileSize)
	if err != nil {
		return err
	}
	return httpx.Created(w, map[string]string{"uploadId": id, "uploadUrl": url})
}

func (h *Handlers) exists(r *http.Request) error {
	rows, err := h.Store.Q.Tags(r.Context(), sqlc.TagsParams{Kind: string(Cuisine), ID: r.PathValue("tagId"), PageSize: 1})
	if err == nil && len(rows) == 0 {
		return errNotFound
	}
	return err
}

type picture struct {
	// UploadID is a new picture; without one only the description changes.
	UploadID string `json:"uploadId"`
	// Alt describes the picture to who cannot see it.
	Alt               *string     `json:"alt"`
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
}

func (b *picture) Validate() []httpx.FieldError {
	if b.Alt != nil {
		if *b.Alt = strings.TrimSpace(*b.Alt); len([]rune(*b.Alt)) > 200 {
			return []httpx.FieldError{{Field: "alt", Message: "must be at most 200 characters"}}
		}
	}
	return nil
}

// SetImage: PUT /api/admin/v1/catalogue/cuisines/{tagId}/image
func (h *Handlers) SetImage(w http.ResponseWriter, r *http.Request) error {
	var b picture
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if !actorOf(r).scope.IsGlobal() {
		return errGlobal
	}
	ctx, id := r.Context(), r.PathValue("tagId")
	if b.UploadID == "" {
		return h.picture(w, r, b, nil)
	}
	// Whether the save would stand is asked before the photo is worked on.
	if err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := h.lock(ctx, tx, id, b.ExpectedUpdatedAt); err != nil {
			return err
		}
		return core.ErrPreview
	}); core.Done(err) != nil {
		return err
	}
	owner := images.CuisineOwner(id)
	ps, err := h.Images.Publish(ctx, owner, []string{b.UploadID}, images.Cuisine)
	if err != nil {
		return err
	}
	if err := h.picture(w, r, b, &ps[0]); err != nil {
		return err
	}
	h.Images.Unstage(ctx, owner, b.UploadID)
	return nil
}

// RemoveImage: DELETE /api/admin/v1/catalogue/cuisines/{tagId}/image {expectedUpdatedAt}
func (h *Handlers) RemoveImage(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	if !actorOf(r).scope.IsGlobal() {
		return errGlobal
	}
	return h.picture(w, r, picture{ExpectedUpdatedAt: b.ExpectedUpdatedAt}, &images.Published{})
}

// picture saves a cuisine's picture: nil keeps the one it has, and an empty one is
// none.
func (h *Handlers) picture(w http.ResponseWriter, r *http.Request, b picture, p *images.Published) error {
	ctx, a, now, id := r.Context(), actorOf(r), h.Now(), r.PathValue("tagId")
	var old sqlc.Cuisine
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		was, err := h.lock(ctx, tx, id, b.ExpectedUpdatedAt)
		if err != nil {
			return err
		}
		set := sqlc.SetCuisineImageParams{ID: id, ImageKey: was.ImageKey, OriginalImageKey: was.OriginalImageKey, Width: was.ImageWidth, Height: was.ImageHeight,
			Blur: was.ImageBlurDataUrl, Alt: was.ImageAlt, Now: store.TS(now)}
		verb := "cuisine.image.alt-updated"
		switch {
		case p == nil && !was.ImageKey.Valid:
			return refuse(http.StatusBadRequest, "NO_IMAGE", "This cuisine has no picture to describe")
		case p != nil && p.ImageKey == "":
			if !was.ImageKey.Valid {
				return core.ErrSame
			}
			verb = "cuisine.image.removed"
			set = sqlc.SetCuisineImageParams{ID: id, Now: store.TS(now)}
		case p != nil:
			verb = "cuisine.image.updated"
			set.ImageKey, set.OriginalImageKey, set.Blur = store.Text(p.ImageKey), store.Text(p.OriginalKey), store.Text(p.Blur)
			set.Width, set.Height = int4(p.Width), int4(p.Height)
		}
		if b.Alt != nil {
			set.Alt = store.Text(*b.Alt)
		}
		changes := core.Diff(map[string]any{"imageKey": was.ImageKey.String, "imageAlt": was.ImageAlt.String}, map[string]any{"imageKey": set.ImageKey.String, "imageAlt": set.Alt.String})
		if changes == nil {
			return core.ErrSame
		}
		if err := tx.Q.SetCuisineImage(ctx, set); err != nil {
			return err
		}
		if p != nil {
			old = was
		}
		if err := tx.Audit(ctx, store.Admin(a.id), verb, "Cuisine", id, changes, nil, now); err != nil {
			return err
		}
		return storefront.PurgeTags(ctx, tx, id)
	})
	if core.Done(err) != nil {
		if p != nil && p.ImageKey != "" {
			h.Images.Withdraw(ctx, []images.Published{*p})
		}
		return err
	}
	if old.ImageKey.Valid {
		h.Images.Remove(ctx, old.OriginalImageKey.String, old.ImageKey.String)
	}
	return h.show(w, r, http.StatusOK, id)
}

func int4(n int) pgtype.Int4 {
	return pgtype.Int4{Int32: int32(n), Valid: true} //nolint:gosec // a picture is at most 512 pixels
}
