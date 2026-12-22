// Package notify emails an applicant what happened to their application
// (merchant PLAN 2.3, 2.5). It is an outbox handler: the message holds ids
// only, and the address and words are read when it is sent. A failed send is
// retried by the outbox, and never affects the decision.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Notices sends the application emails.
type Notices struct {
	Mail   mail.Sender
	AppURL string
}

// words are the subject and body of each event; {name} is the business or outlet.
var words = map[string]map[string][2]string{
	events.NoticeMerchant: {
		review.EventSubmitted: {"We received your merchant application", "We received the application for {name}. We'll email you when it has been reviewed."},
		review.EventRevision:  {"Your merchant application needs changes", "The application for {name} needs some changes before we can approve it."},
		review.EventApproved:  {"Your merchant application is approved", "{name} is now a merchant on DailyBread. Next, add your profile and apply for your first outlet."},
		review.EventRejected:  {"Your merchant application was not approved", "We could not approve the application for {name}."},
	},
	events.NoticeOutlet: {
		review.EventSubmitted: {"We received your outlet application", "We received the application for the outlet {name}. We'll email you when it has been reviewed."},
		review.EventRevision:  {"Your outlet application needs changes", "The application for the outlet {name} needs some changes before we can approve it."},
		review.EventApproved:  {"Your outlet application is approved", "The outlet {name} is approved. It starts trading once it has been activated."},
		review.EventRejected:  {"Your outlet application was not approved", "We could not approve the application for the outlet {name}."},
	},
}

// Handle implements the topic's outbox handler.
func (n *Notices) Handle(ctx context.Context, tx pgx.Tx, d outbox.Delivery) error {
	var m events.ApplicationNotice
	if err := json.Unmarshal(d.Payload, &m); err != nil {
		return outbox.Permanent(err)
	}
	w, ok := words[m.Kind][m.Event]
	if !ok {
		return outbox.Permanent(errors.New("unknown application notice " + m.Kind + "/" + m.Event))
	}
	q := sqlc.New(tx)
	var to []string
	var name, message, path string
	if m.Kind == events.NoticeMerchant {
		row, err := q.ApplicationNotice(ctx, m.ApplicationID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // the login is gone
		}
		if err != nil {
			return err
		}
		to, name, message, path = []string{row.Email}, row.Name, row.Message, "/application/status"
	} else {
		rows, err := q.OutletApplicationNotice(ctx, m.ApplicationID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			to, name, message = append(to, r.Email), r.Name, r.Message
		}
		path = "/outlets/applications/" + m.ApplicationID
	}
	if n.Mail == nil {
		return nil
	}
	body := strings.ReplaceAll(w[1], "{name}", name)
	text, htm := body, "<p>"+html.EscapeString(body)+"</p>"
	if message != "" && (m.Event == review.EventRevision || m.Event == review.EventRejected) {
		text += "\n\n" + message
		htm += "<p>" + html.EscapeString(message) + "</p>"
	}
	url := strings.TrimSuffix(n.AppURL, "/") + path
	text += "\n\nSee your application: " + url
	htm += `<p><a href="` + html.EscapeString(url) + `">See your application</a></p>`
	for _, a := range to {
		if _, err := n.Mail.Send(ctx, mail.Message{To: a, Subject: w[0], HTML: htm, Text: text}); err != nil {
			return err
		}
	}
	return nil
}
