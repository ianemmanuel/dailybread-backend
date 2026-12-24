// Package notices tells merchants about their documents and inspections: an
// in-app notice written with the change itself, and the same words by email
// from the outbox after the commit.
package notices

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Notice is one message to a merchant. Path is the page of the merchant app it
// is about.
type Notice struct {
	Type       string // MerchantNotificationType
	MerchantID string
	OutletID   string
	Title      string
	Message    string
	Path       string
	Metadata   map[string]any
}

// Send records the notice in the write's transaction and queues its email.
func Send(ctx context.Context, tx *store.Tx, n Notice, now time.Time) error {
	meta := map[string]any{"path": n.Path}
	if n.OutletID != "" {
		meta["outletId"] = n.OutletID
	}
	for k, v := range n.Metadata {
		meta[k] = v
	}
	m, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	id, err := tx.Q.InsertMerchantNotification(ctx, sqlc.InsertMerchantNotificationParams{MerchantID: n.MerchantID, Type: sqlc.MerchantNotificationType(n.Type),
		Title: n.Title, Message: n.Message, Metadata: m, CreatedAt: store.TS(now)})
	if err != nil {
		return err
	}
	return tx.Enqueue(ctx, events.TopicMerchantNotice, n.MerchantID, events.MerchantNotice{NotificationID: id})
}

// Mailer emails the notices.
type Mailer struct {
	Merchants ports.Merchants
	Mail      mail.Sender
	AppURL    string
}

// Handle implements the topic's outbox handler. A failed send is retried.
func (m *Mailer) Handle(ctx context.Context, tx pgx.Tx, d outbox.Delivery) error {
	var p events.MerchantNotice
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		return outbox.Permanent(err)
	}
	n, err := sqlc.New(tx).NotificationToEmail(ctx, p.NotificationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // the merchant deleted it, or is gone
	}
	if err != nil {
		return err
	}
	if m.Mail == nil {
		return nil
	}
	to, err := m.Merchants.Merchant(ctx, tx, n.MerchantId)
	if errors.Is(err, ports.ErrMerchantNotFound) || err == nil && to.Email == "" {
		return nil
	}
	if err != nil {
		return err
	}
	var meta struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(n.Metadata, &meta)
	url := strings.TrimSuffix(m.AppURL, "/") + meta.Path
	_, err = m.Mail.Send(ctx, mail.Message{To: to.Email, Subject: n.Title,
		Text: n.Message + "\n\nOpen DailyBread: " + url,
		HTML: "<p>" + strings.ReplaceAll(html.EscapeString(n.Message), "\n", "<br>") + `</p><p><a href="` + html.EscapeString(url) + `">Open DailyBread</a></p>`})
	return err
}
