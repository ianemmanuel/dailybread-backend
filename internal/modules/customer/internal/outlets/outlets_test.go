package outlets

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type fake struct {
	got Query
	at  time.Time
	err error
}

func (f *fake) CustomerOutlets(_ context.Context, q Query, at time.Time) ([]Outlet, bool, error) {
	f.got, f.at = q, at
	return nil, true, f.err
}

func ask(h *Handlers, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/internal/v1/customer/outlets/trading", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	if err := h.Trading(w, r); err != nil {
		httpx.WriteError(w, r, err)
	}
	return w
}

func TestTradingAsksOneQuestion(t *testing.T) {
	f := &fake{}
	h := &Handlers{Merchants: f}
	for body, want := range map[string]int{
		`{}`: 400, `{"outletIds":["a"],"market":{"id":"m","countryId":"c"}}`: 400, `{"market":{"id":"m"}}`: 400,
		`{"outletIds":[` + strings.Repeat(`"x",`, MaxIDs) + `"x"]}`:                   400,
		`{"box":{"minLatitude":2,"maxLatitude":1,"minLongitude":0,"maxLongitude":1}}`: 400,
		`{"outletIds":[]}`: 200, `{"market":{"id":"m","countryId":"c"},"at":"2027-01-01T08:00:00Z"}`: 200,
	} {
		if w := ask(h, body); w.Code != want {
			t.Errorf("%.60s: %d %s", body, w.Code, w.Body)
		}
	}
	w := ask(h, `{"market":{"id":"m","countryId":"c"},"at":"2027-01-01T08:00:00Z"}`)
	if !strings.Contains(w.Body.String(), `"outlets":[],"truncated":true`) || f.at.Hour() != 8 || f.got.Market.ID != "m" {
		t.Fatalf("%s %+v", w.Body, f)
	}
}

func TestTradingFailsClosed(t *testing.T) {
	for name, h := range map[string]*Handlers{"not wired": {}, "an error": {Merchants: &fake{err: errors.New("down")}}} {
		if w := ask(h, `{"outletIds":["a"]}`); w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "down") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}
