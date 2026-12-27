// Package storefront tells the customer app that something it may be showing was
// taken down (menu PLAN §7.6). A merchant's ordinary edits are not told: the
// customer app reads again within a minute.
package storefront

import (
	"bytes"
	"context"
	"encoding/json"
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

// tag is what the customer app's feeds are cached under.
const tag = "city-inventory"

// Purge asks for the customer app to read again, once this write is committed.
func Purge(ctx context.Context, tx *store.Tx, merchantID string) error {
	return tx.Enqueue(ctx, Topic, merchantID, map[string]string{"tag": tag})
}

// Purger delivers the event to the customer app's /api/revalidate.
type Purger struct {
	URL, Secret string
	Client      *http.Client // nil: one with a short timeout
	unset       sync.Once
}

// Handle implements outbox.Handler. Purging twice is harmless.
func (p *Purger) Handle(ctx context.Context, _ pgx.Tx, _ outbox.Delivery) error {
	if p.URL == "" || p.Secret == "" {
		p.unset.Do(func() {
			logger.FromContext(ctx).Info("the storefront is not told of catalogue changes: CUSTOMER_APP_URL or STOREFRONT_REVALIDATE_SECRET is not set")
		})
		return nil
	}
	body, err := json.Marshal(map[string]string{"tag": tag})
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
