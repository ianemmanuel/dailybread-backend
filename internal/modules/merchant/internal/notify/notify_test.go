package notify

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/reviewtest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

type outboxMail struct {
	sent []mail.Message
	err  error
}

func (m *outboxMail) Send(_ context.Context, x mail.Message) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	m.sent = append(m.sent, x)
	return true, nil
}

func TestNotices(t *testing.T) {
	tx := testdb.Tx(t)
	f := reviewtest.New(t, tx)
	user := f.User()
	email := f.One(`SELECT "email" FROM "MerchantUser" WHERE "id" = $1`, user)
	app := f.One(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status","legalBusinessName") VALUES ($1,$2,$3,'NEEDS_REVISION','<b>ZZ</b>') RETURNING "id"`, f.Country, f.Type, user)
	c := f.One(`INSERT INTO "ReviewCase" ("merchantApplicationId","countryId") VALUES ($1,$2) RETURNING "id"`, app, f.Country)
	a := f.Admin(iam.NoScope)
	f.Exec(`INSERT INTO "ReviewDecision" ("caseId","kind","decidedByAdminId","decidedAt","message","internalNote","riskLevel","migrated") VALUES ($1,'REVISION_REQUESTED',$2,now(),'Fix the tax number','INTERNAL','STANDARD',true)`, c, a.ID)
	m := &outboxMail{}
	n := &Notices{Mail: m, AppURL: "https://merchant.example.test/"}
	send := func(kind, id, event string) error {
		b, _ := json.Marshal(events.ApplicationNotice{Kind: kind, ApplicationID: id, Event: event})
		return n.Handle(context.Background(), tx, outbox.Delivery{Payload: b})
	}
	if err := send(events.NoticeMerchant, app, "revision_requested"); err != nil {
		t.Fatal(err)
	}
	if len(m.sent) != 1 || m.sent[0].To != email || !strings.Contains(m.sent[0].Text, "Fix the tax number") || !strings.Contains(m.sent[0].Text, "https://merchant.example.test/application/status") {
		t.Fatalf("%+v", m.sent)
	}
	if s := m.sent[0].HTML + m.sent[0].Text; strings.Contains(m.sent[0].HTML, "<b>") || strings.Contains(s, "INTERNAL") {
		t.Fatalf("unescaped or internal text: %s", s)
	}
	if err := send(events.NoticeMerchant, "gone", "approved"); err != nil || len(m.sent) != 1 {
		t.Fatalf("a missing application: %v", err)
	}
	if err := send("other", app, "approved"); err == nil {
		t.Fatal("an unknown kind was accepted")
	}
	// An outlet notice goes to the merchant's administrators.
	mid, owner := f.Merchant(f.Country)
	oa := f.One(`INSERT INTO "OutletApplication" ("merchantId","countryId","kind","status","name") VALUES ($1,$2,'NEW_OUTLET','DRAFT','Karen') RETURNING "id"`, mid, f.Country)
	if err := send(events.NoticeOutlet, oa, "submitted"); err != nil {
		t.Fatal(err)
	}
	if x := m.sent[len(m.sent)-1]; len(m.sent) != 2 || x.To != f.One(`SELECT "email" FROM "MerchantUser" WHERE "id" = $1`, owner) || !strings.Contains(x.Text, "/outlets/applications/"+oa) {
		t.Fatalf("%+v", m.sent)
	}
	// A failed send is an error, so the outbox retries it.
	m.err = errors.New("smtp down")
	if err := send(events.NoticeMerchant, app, "submitted"); err == nil {
		t.Fatal("a failed send was swallowed")
	}
}
