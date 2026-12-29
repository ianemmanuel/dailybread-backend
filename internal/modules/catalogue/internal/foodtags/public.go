package foodtags

import (
	"net/http"
	"slices"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Public is a cuisine as customers see it. That one is listed says the platform,
// or a country, has it; whether anyone near sells it is the feeds' to say.
type Public struct {
	ID          string          `json:"id"`
	Slug        string          `json:"slug"`
	Name        string          `json:"name"`
	Description *string         `json:"description"`
	Image       *images.Picture `json:"image"`
}

func (h *Handlers) public(c sqlc.PublicCuisinesRow) Public {
	return Public{c.ID, c.Slug, c.Name, core.Str(c.Description), h.Images.CuisineView(c.ImageKey, c.ImageBlurDataUrl, c.ImageAlt, c.ImageWidth, c.ImageHeight)}
}

// PublicList: GET /api/customer/v1/catalog/cuisines?countryId=&page=&pageSize=|limit=
func (h *Handlers) PublicList(w http.ResponseWriter, r *http.Request) error {
	ctx, country := r.Context(), core.Query(r, "countryId")
	if q := r.URL.Query(); q.Get("pageSize") == "" && q.Get("limit") != "" {
		q.Set("pageSize", q.Get("limit"))
		again := *r.URL
		again.RawQuery = q.Encode()
		r = r.Clone(ctx)
		r.URL = &again
	}
	page, size, err := core.Paging(r, 24, 60)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.PublicCuisines(ctx, sqlc.PublicCuisinesParams{CountryID: country, PageSize: int32(size), PageOffset: int32((page - 1) * size)}) //nolint:gosec // Paging bounds both
	if err != nil {
		return err
	}
	total, err := h.Store.Q.PublicCuisineTotal(ctx, country)
	if err != nil {
		return err
	}
	out := make([]Public, len(rows))
	for i, c := range rows {
		out[i] = h.public(c)
	}
	return httpx.OK(w, map[string]any{"cuisines": out, "total": total, "page": page, "pageSize": size})
}

// PublicGet: GET /api/customer/v1/catalog/cuisines/{slug}: with the countries that
// offer it and that customers can order in.
func (h *Handlers) PublicGet(w http.ResponseWriter, r *http.Request) error {
	ctx, slug := r.Context(), r.PathValue("slug")
	rows, err := h.Store.Q.PublicCuisines(ctx, sqlc.PublicCuisinesParams{Slug: slug, PageSize: 1})
	if err != nil {
		return err
	}
	if slug == "" || len(rows) == 0 {
		return refuse(http.StatusNotFound, "CUISINE_NOT_FOUND", "Cuisine not found")
	}
	offering, err := h.Store.Q.TagCountries(ctx, rows[0].ID)
	if err != nil {
		return err
	}
	open, err := h.Geography.CustomerCountries(ctx, h.Store.DB())
	if err != nil {
		return err
	}
	ids := []string{}
	for _, id := range open {
		if slices.Contains(offering, id) {
			ids = append(ids, id)
		}
	}
	return httpx.OK(w, map[string]any{"cuisine": h.public(rows[0]), "countryIds": ids})
}
