// Package osm previews a boundary from OpenStreetMap's Nominatim, for an
// admin drawing a marketplace area (geography slice 5; G-20). It writes
// nothing. The caller checks scope before calling (the country must be in
// the admin's scope); this package only searches.
//
// Nominatim's usage policy allows at most one request per second and
// requires an identifying User-Agent: every Client spaces its requests by
// at least Interval, process-wide, whatever the number of admins.
package osm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// DefaultBaseURL is the public Nominatim instance.
const DefaultBaseURL = "https://nominatim.openstreetmap.org"

// Result is one previewed boundary.
type Result struct {
	OsmID       string          `json:"osmId"`
	OsmType     string          `json:"osmType"`
	DisplayName string          `json:"displayName"`
	Boundary    json.RawMessage `json:"boundary"` // GeoJSON Polygon or MultiPolygon
}

// ErrUnavailable: Nominatim did not answer usefully (network, status, body).
var ErrUnavailable = errors.New("osm: boundary search unavailable")

// Client searches Nominatim.
type Client struct {
	BaseURL   string
	UserAgent string
	HTTP      *http.Client
	Interval  time.Duration // minimum spacing between requests; 0 = 1 s

	mu   sync.Mutex
	next time.Time
}

// New returns a client for the public instance.
func New(userAgent string) *Client {
	return &Client{BaseURL: DefaultBaseURL, UserAgent: userAgent, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// wait reserves the next request slot and sleeps until it (or ctx ends).
func (c *Client) wait(ctx context.Context) error {
	iv := c.Interval
	if iv <= 0 {
		iv = time.Second
	}
	c.mu.Lock()
	now := time.Now()
	at := c.next
	if at.Before(now) {
		at = now
	}
	c.next = at.Add(iv)
	c.mu.Unlock()
	if d := time.Until(at); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// Search looks q up within countryCode (ISO 3166-1 alpha-2) and returns the
// best polygon result: an administrative relation first, else any polygon.
// nil when nothing usable was found.
func (c *Client) Search(ctx context.Context, q, countryCode string) (*Result, error) {
	if err := c.wait(ctx); err != nil {
		return nil, err
	}
	v := url.Values{
		"q": {q}, "countrycodes": {countryCode}, "format": {"geojson"}, "limit": {"5"},
		"polygon_geojson": {"1"}, "addressdetails": {"0"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/search?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept-Language", "en")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	var body struct {
		Features []struct {
			Properties struct {
				OsmType     string      `json:"osm_type"`
				OsmID       json.Number `json:"osm_id"`
				DisplayName string      `json:"display_name"`
			} `json:"properties"`
			Geometry json.RawMessage `json:"geometry"`
		} `json:"features"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 16<<20))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	pick := -1
	for pass := 0; pass < 2 && pick < 0; pass++ {
		for i, f := range body.Features {
			var g struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(f.Geometry, &g) != nil || (g.Type != "Polygon" && g.Type != "MultiPolygon") {
				continue
			}
			if pass == 0 && f.Properties.OsmType != "relation" {
				continue
			}
			pick = i
			break
		}
	}
	if pick < 0 {
		return nil, nil
	}
	f := body.Features[pick]
	id := f.Properties.OsmID.String()
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		id = ""
	}
	return &Result{OsmID: id, OsmType: f.Properties.OsmType, DisplayName: f.Properties.DisplayName, Boundary: f.Geometry}, nil
}
