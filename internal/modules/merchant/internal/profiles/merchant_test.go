package profiles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type liveStub struct{ st session.GoLiveStatus }

func (l liveStub) GoLive(context.Context, string) (session.GoLiveStatus, error) { return l.st, nil }

type resp struct {
	Status int
	Code   string `json:"code"`
	Data   struct {
		ID           string   `json:"id"`
		DisplayName  string   `json:"displayName"`
		ReviewStatus string   `json:"reviewStatus"`
		FlagReasons  []string `json:"flagReasons"`
		IsPublished  bool     `json:"isPublished"`
		UpdatedAt    string   `json:"updatedAt"`
		Cuisines     []Tag    `json:"cuisines"`
	} `json:"data"`
}

func (f *fx) call(h *MerchantHandlers, fn func(http.ResponseWriter, *http.Request) error, body string) resp {
	f.t.Helper()
	req := httptest.NewRequest("POST", "/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(merchanttest.WithMerchant(req.Context(), f.user, f.merchant))
	rec := httptest.NewRecorder()
	if err := fn(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var o resp
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	o.Status = rec.Code
	return o
}

func (f *fx) merchantHandlers(live session.GoLiveStatus) *MerchantHandlers {
	return &MerchantHandlers{Store: f.h.Store, Live: liveStub{live}, Now: func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }}
}

func TestProfileSaveModerationAndPublish(t *testing.T) {
	f := newFx(t)
	h := f.merchantHandlers(session.GoLiveStatus{CanGoLive: true, HasVerifiedPayoutAccount: true, HasActiveOutlet: true})

	// A clean save is auto-approved; it is an edit of the fixture's profile.
	got := f.call(h, h.Put, `{"displayName":"Mama Pot Kitchen","tagline":"Home cooking"}`)
	if got.Status != 200 || got.Data.ReviewStatus != "AUTO_APPROVED" || got.Data.DisplayName != "Mama Pot Kitchen" {
		t.Fatalf("clean save: %+v", got)
	}

	// A stale version is refused, not silently overwritten.
	if got := f.call(h, h.Put, `{"displayName":"Mama Pot Kitchen","updatedAt":"2020-01-01T00:00:00.000Z"}`); got.Status != 409 {
		t.Fatalf("stale: %+v", got)
	}

	// Profanity sends it to review; the response says why, and publishing is refused.
	got = f.call(h, h.Put, `{"displayName":"Mama Pot Kitchen","tagline":"fuck this"}`)
	if got.Data.ReviewStatus != "FLAGGED" || len(got.Data.FlagReasons) == 0 || got.Data.FlagReasons[0] != "INAPPROPRIATE_CONTENT" {
		t.Fatalf("flag: %+v", got)
	}
	if got := f.call(h, h.Publish, `{}`); got.Status != 400 || got.Code != "PROFILE_UNDER_REVIEW" {
		t.Fatalf("publish while flagged: %+v", got)
	}

	// A fresh clean edit supersedes the flag; the merchant can go live.
	got = f.call(h, h.Put, `{"displayName":"Mama Pot Kitchen","tagline":"Home cooking"}`)
	if got.Data.ReviewStatus != "AUTO_APPROVED" || len(got.Data.FlagReasons) != 0 {
		t.Fatalf("cleared: %+v", got)
	}
	if got := f.call(h, h.Publish, `{}`); got.Status != 200 || !got.Data.IsPublished {
		t.Fatalf("publish: %+v", got)
	}
	if got := f.call(h, h.Unpublish, `{}`); got.Status != 200 || got.Data.IsPublished {
		t.Fatalf("unpublish: %+v", got)
	}
	if got := f.call(h, h.Unpublish, `{}`); got.Status != 400 || got.Code != "ALREADY_UNPUBLISHED" {
		t.Fatalf("again: %+v", got)
	}
}

func TestProfilePublishNeedsGoLive(t *testing.T) {
	f := newFx(t)
	h := f.merchantHandlers(session.GoLiveStatus{HasActiveOutlet: true, Blockers: []string{"VERIFIED_PAYOUT_ACCOUNT"}})
	if got := f.call(h, h.Publish, `{}`); got.Status != 400 || got.Code != "PAYOUT_ACCOUNT_REQUIRED" {
		t.Fatalf("%+v", got)
	}
}

func TestProfileMediaAndTags(t *testing.T) {
	f := newFx(t)
	h := f.merchantHandlers(session.GoLiveStatus{})

	// Another merchant's key, and a malformed one, never reach the row.
	if got := f.call(h, h.Put, `{"displayName":"X Brand","logoStorageKey":"profile-media/logo/someone-else/f.png"}`); got.Status != 403 {
		t.Fatalf("foreign key: %+v", got)
	}
	if got := f.call(h, h.Put, `{"displayName":"X Brand","logoStorageKey":"profile-media/logo/x/../y"}`); got.Status != 400 || got.Code != "INVALID_STORAGE_KEY" {
		t.Fatalf("bad key: %+v", got)
	}

	// Presign validates the request before it asks for storage; with no
	// storage configured a valid request is a 503.
	for body, code := range map[string]string{
		`{"kind":"banner","contentType":"image/png","fileSize":10}`:     "INVALID_MEDIA_KIND",
		`{"kind":"logo","contentType":"application/pdf","fileSize":10}`: "UNSUPPORTED_MEDIA_TYPE",
		`{"kind":"logo","contentType":"image/png","fileSize":0}`:        "MISSING_FIELDS",
		`{"kind":"logo","contentType":"image/png","fileSize":6000000}`:  "FILE_TOO_LARGE",
		`{"kind":"logo","contentType":"image/png","fileSize":1000}`:     "STORAGE_NOT_CONFIGURED",
	} {
		if got := f.call(h, h.PresignMedia, body); got.Code != code {
			t.Errorf("%s: got %q want %q", body, got.Code, code)
		}
	}

	// A tag the country has not switched on is a specific 400, never dropped.
	cuisine := f.one(`INSERT INTO "Cuisine" ("name","slug","code") VALUES ('ZZ Prof Cuisine','zz-prof-cuisine','zz-prof-cuisine') RETURNING "id"`)
	if got := f.call(h, h.Put, `{"displayName":"X Brand","cuisineIds":["`+cuisine+`"]}`); got.Status != 400 || got.Code != "TAG_NOT_AVAILABLE" {
		t.Fatalf("unavailable: %+v", got)
	}
	f.one(`INSERT INTO "CuisineCountry" ("countryId","cuisineId") VALUES ($1,$2) RETURNING "id"`, f.country, cuisine)
	if got := f.call(h, h.Put, `{"displayName":"X Brand","cuisineIds":["`+cuisine+`"]}`); got.Status != 200 || len(got.Data.Cuisines) != 1 {
		t.Fatalf("available: %+v", got)
	}
	if got := f.call(h, h.Put, `{"displayName":"X Brand","cuisineIds":"nope"}`); got.Code != "INVALID_SELECTION" {
		t.Fatalf("not a list: %+v", got)
	}
	if got := f.call(h, h.Put, `{"displayName":"X Brand","cuisineIds":["a","b","c","d","e","f"]}`); got.Code != "TOO_MANY_SELECTED" {
		t.Fatalf("too many: %+v", got)
	}
	if got := f.call(h, h.Put, `{"tagline":"no name"}`); got.Code != "MISSING_FIELDS" {
		t.Fatalf("missing name: %+v", got)
	}
}
