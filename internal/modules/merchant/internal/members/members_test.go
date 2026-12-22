package members

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/merchanttest"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/testdb"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	mailer "github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
)

// Database tests of the team routes against the migrated dev database. All
// rows live in one transaction that is always rolled back.

type db interface {
	store.TxDB
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type fixture struct {
	t         *testing.T
	db        db
	h         *Handlers
	tenants   *access.Tenants
	verifier  *fakeVerifier
	mail      *fakeMail
	clock     time.Time
	merchant  string
	other     string // another merchant (another country)
	outlets   []string
	foreign   string // the other merchant's outlet
	applicant string // MerchantUser id of the applicant
	users     map[string]string
}

type verifiedEmail struct {
	email string
	ok    bool
}

type fakeVerifier struct{ emails map[string]verifiedEmail }

func (f *fakeVerifier) VerifiedMerchantEmail(_ context.Context, id string) (string, bool, error) {
	e, found := f.emails[id]
	if !found {
		return "", false, fmt.Errorf("no such user %s", id)
	}
	return e.email, e.ok, nil
}

type fakeMail struct{ sent []mailer.Message }

func (f *fakeMail) Send(_ context.Context, m mailer.Message) (bool, error) {
	f.sent = append(f.sent, m)
	return true, nil
}

func (f *fixture) one(sql string, args ...any) string {
	f.t.Helper()
	var v string
	if err := f.db.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		f.t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

func newFixture(t *testing.T, conn db) *fixture {
	t.Helper()
	f := &fixture{t: t, db: conn, clock: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), users: map[string]string{},
		verifier: &fakeVerifier{emails: map[string]verifiedEmail{}}, mail: &fakeMail{}}
	now := func() time.Time { f.clock = f.clock.Add(time.Second); return f.clock }
	st := store.New(conn, nil)
	f.h = &Handlers{Store: st, Mail: f.mail, Verifier: f.verifier, AppURL: "https://merchant.test", Now: now}
	f.tenants = &access.Tenants{Store: st, Now: now}
	countryA := f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Members A','ZZMA','KES','+99981','zz-members-a') RETURNING "id"`)
	countryB := f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug") VALUES ('ZZ Members B','ZZMB','KES','+99982','zz-members-b') RETURNING "id"`)
	city := f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Members City',$1,'ACTIVE') RETURNING "id"`, countryA)
	cityB := f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ('ZZ Members City B',$1,'ACTIVE') RETURNING "id"`, countryB)
	mtype := f.one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Members Type','zz-members-type') RETURNING "id"`)
	for _, n := range []string{"applicant", "manager", "staff", "admin2", "stranger", "otherowner", "applying"} {
		email := "zz-members-" + n + "@example.test"
		f.users[n] = f.one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ($1,$2) RETURNING "id"`, "user_zz_members_"+n, email)
		f.verifier.emails[f.users[n]] = verifiedEmail{email, true}
	}
	f.applicant = f.users["applicant"]
	account := func(user, country, name string) string {
		app := f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'APPROVED') RETURNING "id"`, country, mtype, user)
		return f.one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail",
			"businessPhone","ownerFirstName","ownerLastName","businessAddress","userId")
			VALUES ($1,$2,$3,$4,$5,'+99900','Z','Z','Somewhere',$6) RETURNING "id"`, mtype, app, country, name, strings.ToLower(strings.ReplaceAll(name, " ", "-"))+"@example.test", user)
	}
	f.merchant = account(f.applicant, countryA, "ZZ Members Ltd")
	f.other = account(f.users["otherowner"], countryB, "ZZ Other Ltd")
	f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status") VALUES ($1,$2,$3,'DRAFT') RETURNING "id"`, countryA, mtype, f.users["applying"])
	outlet := func(merchant, city, name string) string {
		return f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status")
			VALUES ($1,$2,$3,'1 Road',-1.28,36.82,'ACTIVE') RETURNING "id"`, merchant, city, name)
	}
	f.outlets = []string{outlet(f.merchant, city, "ZZ Outlet One"), outlet(f.merchant, city, "ZZ Outlet Two")}
	f.foreign = outlet(f.other, cityB, "ZZ Foreign Outlet")
	// The applicant becomes MERCHANT_ADMIN by reconciliation.
	if got, err := f.tenants.MerchantsFor(context.Background(), f.applicant); err != nil || len(got) != 1 {
		t.Fatalf("reconcile: %+v %v", got, err)
	}
	return f
}

type result struct {
	Status  int
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// as runs hf as user acting with its resolved access (nil access = no merchant).
func (f *fixture) as(user string, hf httpx.HandlerFunc, method, target, body string, path map[string]string) result {
	f.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range path {
		req.SetPathValue(k, v)
	}
	acc, err := f.tenants.MerchantsFor(context.Background(), user)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(acc) == 1 {
		req = req.WithContext(merchanttest.WithMember(req.Context(), user, acc[0].MerchantID, acc[0].Role, scopeIDs(acc[0].Outlets)))
	} else {
		req = req.WithContext(merchanttest.WithMerchant(req.Context(), user, ""))
	}
	rec := httptest.NewRecorder()
	if err := hf(rec, req); err != nil {
		httpx.WriteError(rec, req, err)
	}
	var r result
	_ = json.Unmarshal(rec.Body.Bytes(), &r)
	r.Status = rec.Code
	return r
}

func scopeIDs(s iam.OutletScope) []string {
	if s.All {
		return nil
	}
	return append([]string{}, s.IDs...)
}

func (f *fixture) invite(as, email, role, scope string, outlets ...string) (result, string, string) {
	f.t.Helper()
	b, _ := json.Marshal(map[string]any{"email": email, "role": role, "outletScope": scope, "outletIds": outlets})
	r := f.as(as, f.h.Invite, "POST", "/api/merchant/v1/members/invitations", string(b), nil)
	var d struct {
		Member    Member `json:"member"`
		InviteURL string `json:"inviteUrl"`
	}
	_ = json.Unmarshal(r.Data, &d)
	token := ""
	if u, err := url.Parse(d.InviteURL); err == nil {
		token = u.Query().Get("token")
	}
	return r, d.Member.ID, token
}

func (f *fixture) accept(user, token string) result {
	f.t.Helper()
	return f.as(user, f.h.Accept, "POST", "/api/merchant/v1/invitations/accept", `{"token":"`+token+`"}`, nil)
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func want(t *testing.T, r result, status int, code string) {
	t.Helper()
	if r.Status != status || (code != "" && r.Code != code) {
		t.Fatalf("got %d %s %q, want %d %s", r.Status, r.Code, r.Message, status, code)
	}
}

func TestReconciliationMakesTheApplicantMerchantAdmin(t *testing.T) {
	f := newFixture(t, testdb.Tx(t))
	got, err := f.tenants.MerchantsFor(context.Background(), f.applicant)
	if err != nil || len(got) != 1 || got[0].MerchantID != f.merchant || got[0].Role != access.MerchantAdmin || !got[0].Outlets.All {
		t.Fatalf("applicant: %+v %v", got, err)
	}
	if n := f.count(`SELECT count(*) FROM "MerchantMember" WHERE "merchantId" = $1`, f.merchant); n != 1 {
		t.Fatalf("members: %d (reconciliation must not repeat)", n)
	}
	if n := f.count(`SELECT count(*) FROM "AuditLog" WHERE "action" = 'merchant_member.reconciled' AND "entityType" = 'MerchantMember'
		AND "adminUserId" IS NULL AND "merchantUserId" IS NULL AND "metadata"->>'merchantId' = $1`, f.merchant); n != 1 {
		t.Fatalf("reconciliation audit rows: %d", n)
	}
	if n := f.count(`SELECT count(*) FROM "OutboxMessage" WHERE "topic" = 'merchant.member.changed' AND "payload"->>'merchantId' = $1`, f.merchant); n != 1 {
		t.Fatalf("reconciliation events: %d", n)
	}
	// A login with no account and no membership acts for nobody.
	if got, err := f.tenants.MerchantsFor(context.Background(), f.users["stranger"]); err != nil || len(got) != 0 {
		t.Fatalf("stranger: %+v %v", got, err)
	}
}

func TestInviteAndAcceptARestrictedOutletManager(t *testing.T) {
	f := newFixture(t, testdb.Tx(t))
	r, memberID, token := f.invite(f.applicant, "ZZ-Members-Manager@Example.test", "OUTLET_MANAGER", "RESTRICTED", f.outlets[0])
	want(t, r, http.StatusCreated, "")
	if token == "" || len(f.mail.sent) != 1 || f.mail.sent[0].To != "zz-members-manager@example.test" {
		t.Fatalf("invitation email: token=%q sent=%+v", token, f.mail.sent)
	}
	if n := f.count(`SELECT count(*) FROM "MerchantInvitation" WHERE "memberId" = $1 AND "tokenHash" = $2 AND "status" = 'PENDING'`, memberID, hashToken(token)); n != 1 {
		t.Fatalf("only the token's hash is stored: %d", n)
	}
	// Preview names the merchant and the offer.
	p := f.as(f.users["manager"], f.h.Preview, "POST", "/x", `{"token":"`+token+`"}`, nil)
	want(t, p, http.StatusOK, "")
	if !strings.Contains(string(p.Data), `"role":"OUTLET_MANAGER"`) || !strings.Contains(string(p.Data), `"status":"PENDING"`) {
		t.Fatalf("preview: %s", p.Data)
	}
	want(t, f.accept(f.users["manager"], token), http.StatusOK, "")
	got, err := f.tenants.MerchantsFor(context.Background(), f.users["manager"])
	if err != nil || len(got) != 1 || got[0].Role != access.OutletManager || got[0].Outlets.All ||
		len(got[0].Outlets.IDs) != 1 || got[0].Outlets.IDs[0] != f.outlets[0] {
		t.Fatalf("manager access: %+v %v", got, err)
	}
	// The same token cannot be used again.
	want(t, f.accept(f.users["staff"], token), http.StatusGone, "INVITATION_NO_LONGER_VALID")
	for _, a := range []string{"merchant_member.invited", "merchant_member.joined"} {
		if n := f.count(`SELECT count(*) FROM "AuditLog" WHERE "action" = $1 AND "entityId" = $2`, a, memberID); n != 1 {
			t.Fatalf("%s audit rows: %d", a, n)
		}
	}
	if n := f.count(`SELECT count(*) FROM "AuditLog" WHERE "action" = 'merchant_member.joined' AND "merchantUserId" = $1`, f.users["manager"]); n != 1 {
		t.Fatal("the joiner is the audit actor")
	}
	// A manager cannot manage members (the gate) and sees no team routes.
	c := access.Caller{Role: access.OutletManager}
	if c.Can(access.MembersManage) {
		t.Fatal("OUTLET_MANAGER must not manage members")
	}
}

func TestAcceptRefusals(t *testing.T) {
	f := newFixture(t, testdb.Tx(t))
	_, _, token := f.invite(f.applicant, "zz-members-staff@example.test", "STAFF", "ALL")
	// Another login, whatever its email, cannot take it.
	want(t, f.accept(f.users["stranger"], token), http.StatusForbidden, "INVITATION_EMAIL_MISMATCH")
	// The right email, unverified.
	f.verifier.emails[f.users["staff"]] = verifiedEmail{"zz-members-staff@example.test", false}
	want(t, f.accept(f.users["staff"], token), http.StatusForbidden, "EMAIL_NOT_VERIFIED")
	f.verifier.emails[f.users["staff"]] = verifiedEmail{"zz-members-staff@example.test", true}
	// An unknown token.
	want(t, f.accept(f.users["staff"], strings.Repeat("x", 43)), http.StatusNotFound, "INVITATION_NOT_FOUND")
	// A login with an active membership elsewhere.
	_, _, t2 := f.invite(f.applicant, "zz-members-otherowner@example.test", "STAFF", "ALL")
	if _, err := f.tenants.MerchantsFor(context.Background(), f.users["otherowner"]); err != nil {
		t.Fatal(err)
	}
	want(t, f.accept(f.users["otherowner"], t2), http.StatusConflict, "ALREADY_A_MEMBER")
	// A login with an application in progress.
	_, _, t3 := f.invite(f.applicant, "zz-members-applying@example.test", "STAFF", "ALL")
	want(t, f.accept(f.users["applying"], t3), http.StatusConflict, "APPLICATION_IN_PROGRESS")
	// Expired.
	f.clock = f.clock.Add(InvitationTTL + time.Hour)
	want(t, f.accept(f.users["staff"], token), http.StatusGone, "INVITATION_EXPIRED")
}

func TestInviteValidationAndScope(t *testing.T) {
	f := newFixture(t, testdb.Tx(t))
	r, _, _ := f.invite(f.applicant, "zz-a@example.test", "OWNER", "ALL")
	want(t, r, http.StatusBadRequest, "VALIDATION_ERROR")
	r, _, _ = f.invite(f.applicant, "zz-a@example.test", "MERCHANT_ADMIN", "RESTRICTED", f.outlets[0])
	want(t, r, http.StatusBadRequest, "VALIDATION_ERROR")
	r, _, _ = f.invite(f.applicant, "zz-a@example.test", "STAFF", "RESTRICTED")
	want(t, r, http.StatusBadRequest, "VALIDATION_ERROR")
	// Another merchant's outlet reads as missing.
	r, _, _ = f.invite(f.applicant, "zz-a@example.test", "STAFF", "RESTRICTED", f.foreign)
	want(t, r, http.StatusNotFound, "NOT_FOUND")
	// One open invitation per email.
	r, _, _ = f.invite(f.applicant, "zz-b@example.test", "STAFF", "ALL")
	want(t, r, http.StatusCreated, "")
	r, _, _ = f.invite(f.applicant, "zz-b@example.test", "STAFF", "ALL")
	want(t, r, http.StatusConflict, "ALREADY_INVITED")
}

func TestResendRevokesAndReissues(t *testing.T) {
	f := newFixture(t, testdb.Tx(t))
	_, memberID, old := f.invite(f.applicant, "zz-members-staff@example.test", "STAFF", "RESTRICTED", f.outlets[1])
	r := f.as(f.applicant, f.h.Resend, "POST", "/x", "", map[string]string{"memberId": memberID})
	want(t, r, http.StatusOK, "")
	var d struct {
		InviteURL string `json:"inviteUrl"`
	}
	_ = json.Unmarshal(r.Data, &d)
	u, _ := url.Parse(d.InviteURL)
	fresh := u.Query().Get("token")
	want(t, f.accept(f.users["staff"], old), http.StatusGone, "INVITATION_NO_LONGER_VALID")
	want(t, f.accept(f.users["staff"], fresh), http.StatusOK, "")
	got, _ := f.tenants.MerchantsFor(context.Background(), f.users["staff"])
	if len(got) != 1 || got[0].Outlets.All || len(got[0].Outlets.IDs) != 1 || got[0].Outlets.IDs[0] != f.outlets[1] {
		t.Fatalf("the reissued invitation offers the same scope: %+v", got)
	}
}

func TestRevokeRemovesTheInvitedMember(t *testing.T) {
	f := newFixture(t, testdb.Tx(t))
	_, memberID, token := f.invite(f.applicant, "zz-members-staff@example.test", "STAFF", "ALL")
	want(t, f.as(f.applicant, f.h.Revoke, "DELETE", "/x", "", map[string]string{"memberId": memberID}), http.StatusOK, "")
	want(t, f.accept(f.users["staff"], token), http.StatusGone, "INVITATION_NO_LONGER_VALID")
	if n := f.count(`SELECT count(*) FROM "MerchantMember" WHERE "id" = $1 AND "status" = 'REMOVED'`, memberID); n != 1 {
		t.Fatal("revoked invitation's member must be REMOVED")
	}
}

func TestTheLastMerchantAdminIsProtected(t *testing.T) {
	f := newFixture(t, testdb.Tx(t))
	adminMember := f.one(`SELECT "id" FROM "MerchantMember" WHERE "merchantId" = $1 AND "merchantUserId" = $2`, f.merchant, f.applicant)
	// Removing yourself is leaving; leaving as the last admin is refused.
	want(t, f.as(f.applicant, f.h.Remove, "DELETE", "/x", "", map[string]string{"memberId": adminMember}), http.StatusConflict, "USE_LEAVE")
	want(t, f.as(f.applicant, f.h.Leave, "POST", "/x", "", nil), http.StatusConflict, "LAST_MERCHANT_ADMIN")
	// Demoting the last admin is refused.
	change := func(as, member, role, scope string, outlets ...string) result {
		b, _ := json.Marshal(map[string]any{"role": role, "outletScope": scope, "outletIds": outlets})
		return f.as(as, f.h.Change, "PATCH", "/x", string(b), map[string]string{"memberId": member})
	}
	want(t, change(f.applicant, adminMember, "STAFF", "ALL"), http.StatusConflict, "LAST_MERCHANT_ADMIN")
	// With a second admin, the first may step down, and then leave.
	_, second, token := f.invite(f.applicant, "zz-members-admin2@example.test", "MERCHANT_ADMIN", "ALL")
	want(t, f.accept(f.users["admin2"], token), http.StatusOK, "")
	want(t, change(f.applicant, adminMember, "OUTLET_MANAGER", "RESTRICTED", f.outlets[0]), http.StatusOK, "")
	if n := f.count(`SELECT count(*) FROM "AuditLog" WHERE "action" = 'merchant_member.role_changed' AND "entityId" = $1`, adminMember); n != 1 {
		t.Fatal("role change audit")
	}
	// The remaining admin cannot be removed by the demoted one (no
	// permission) and cannot leave while alone.
	if (access.Caller{Role: access.OutletManager}).Can(access.MembersManage) {
		t.Fatal("manager manages members")
	}
	want(t, f.as(f.users["admin2"], f.h.Leave, "POST", "/x", "", nil), http.StatusConflict, "LAST_MERCHANT_ADMIN")
	want(t, f.as(f.users["admin2"], f.h.Remove, "DELETE", "/x", "", map[string]string{"memberId": adminMember}), http.StatusOK, "")
	if got, _ := f.tenants.MerchantsFor(context.Background(), f.applicant); len(got) != 0 {
		t.Fatalf("a removed member acts for nobody: %+v", got)
	}
	_ = second
}

func TestOneActiveMembershipPerLoginIsAConstraint(t *testing.T) {
	f := newFixture(t, testdb.Tx(t))
	_, err := f.db.Exec(context.Background(), `INSERT INTO "MerchantMember" ("merchantId","merchantUserId","role","status","outletScope","joinedAt")
		VALUES ($1,$2,'STAFF','ACTIVE','ALL',now())`, f.other, f.applicant)
	if err == nil || !strings.Contains(err.Error(), "MerchantMember_merchantUserId_active_key") {
		t.Fatalf("second ACTIVE membership: %v", err)
	}
}
