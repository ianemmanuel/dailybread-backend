// Package storefront tells the customer app that something it may be showing was
// taken down (menu PLAN §7.6). A merchant's ordinary edits are not told: the
// customer app reads again within a minute.
package storefront

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Topic is the event: what customers are shown changed.
const Topic = "catalogue.storefront.purge"

// What the customer app keeps under a tag (its /api/revalidate lists them).
const (
	// feeds are a city's places and dishes.
	feeds = "city-inventory"
	// cuisines are the platform's list of them, and each one's page.
	cuisines = "cuisines"
)

type message struct {
	Tag string `json:"tag"`
}

// Purge asks for the customer app to read a merchant again, once this write is
// committed.
func Purge(ctx context.Context, tx *store.Tx, merchantID string) error {
	return tx.Enqueue(ctx, Topic, merchantID, message{feeds})
}

// PurgeIn is Purge in another module's transaction. The outbox worker delivers it,
// within seconds.
func PurgeIn(ctx context.Context, tx store.DB, merchantID string) error {
	_, err := outbox.Enqueue(ctx, tx, outbox.Message{Topic: Topic, Key: merchantID, Payload: message{feeds}})
	return err
}

// PurgeTags asks for the platform's lists to be read again: the cuisines
// themselves, and the feeds, which name them.
func PurgeTags(ctx context.Context, tx *store.Tx, id string) error {
	if err := tx.Enqueue(ctx, Topic, id, message{cuisines}); err != nil {
		return err
	}
	return tx.Enqueue(ctx, Topic, id, message{feeds})
}

// Purger delivers the event to the customer app's /api/revalidate.
type Purger struct {
	URL, Secret string
	Client      *http.Client // nil: one with a short timeout
	unset       sync.Once
}

// Handle implements outbox.Handler. Purging twice is harmless.
func (p *Purger) Handle(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
	if p.URL == "" || p.Secret == "" {
		p.unset.Do(func() {
			logger.FromContext(ctx).Info("the storefront is not told of catalogue changes: CUSTOMER_APP_URL or STOREFRONT_REVALIDATE_SECRET is not set")
		})
		return nil
	}
	var m message
	if err := json.Unmarshal(d.Payload, &m); err != nil || m.Tag == "" {
		return outbox.Permanent(errors.New("storefront: a purge that names no tag"))
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/api/revalidate", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-revalidate-secret", p.Secret)
	c := p.Client
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("storefront: revalidate answered %d", res.StatusCode)
	}
	return nil
}
