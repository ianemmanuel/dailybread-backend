package applications

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
)

// Kind is the merchant application as the review engine decides on it.
type Kind struct {
	Store     *store.Store
	Documents review.Documents
	Now       func() time.Time
}

var _ review.Kind = (*Kind)(nil)

func (k *Kind) now() time.Time {
	if k.Now != nil {
		return k.Now().UTC()
	}
	return time.Now().UTC()
}

// Names implements review.Kind.
func (*Kind) Names() review.Names {
	return review.Names{Entity: "MerchantApplication", Verb: "merchant_application",
		Perms: review.Perms{Read: iam.PermMerchantsApplicationsRead, Review: iam.PermMerchantsApplicationsReview,
			Approve: iam.PermMerchantsApplicationsApprove, Reject: iam.PermMerchantsApplicationsReject, Claim: iam.PermMerchantsApplicationsClaim,
			Reassign: iam.PermMerchantsApplicationsReassign, Escalate: iam.PermMerchantsApplicationsEscalate,
			Receive: iam.PermMerchantsApplicationsReceiveEscalation, HighRisk: iam.PermMerchantsApplicationsApproveHighRisk,
			Override: iam.PermMerchantsApplicationsOverride},
		Fields: []string{"legalBusinessName", "registrationNumber", "taxId", "businessEmail", "businessPhone", "ownerFirstName", "ownerLastName",
			"ownerPhone", "ownerEmail", "businessAddress", "addressLine2", "postalCode"}}
}

func app(a sqlc.MerchantApplication) review.App {
	return review.App{ID: a.ID, CountryID: a.CountryId, Status: string(a.Status), SubmittedAt: a.SubmittedAt.Time}
}

// Lock implements review.Kind.
func (*Kind) Lock(ctx context.Context, tx *store.Tx, id string) (review.App, error) {
	a, err := tx.Q.ApplicationForUpdate(ctx, id)
	return app(a), err
}

// Peek implements review.Kind.
func (k *Kind) Peek(ctx context.Context, id string) (review.App, error) {
	a, err := k.Store.Q.ApplicationByID(ctx, id)
	return app(a), err
}

// Case implements review.Kind.
func (*Kind) Case(ctx context.Context, q *sqlc.Queries, id string) (sqlc.ReviewCase, error) {
	return q.CaseOfMerchantApplication(ctx, id)
}

// Move implements review.Kind.
func (*Kind) Move(ctx context.Context, tx *store.Tx, id string, d review.Decision) error {
	from := sqlc.MerchantApplicationStatusUNDERREVIEW
	if d.To == review.UnderReview {
		from = sqlc.MerchantApplicationStatusSUBMITTED
	}
	p := sqlc.MoveApplicationParams{ID: id, Status: sqlc.MerchantApplicationStatus(d.To), FromStatus: from, AdminID: d.AdminID,
		ReasonCode: store.Text(d.ReasonCode), Now: store.TS(d.At)}
	switch d.To {
	case review.Rejected:
		p.RejectionReason = store.Text(d.Message)
	case review.NeedsRevision:
		p.RevisionNotes = store.Text(d.Message)
	}
	return store.Stale(tx.Q.MoveApplication(ctx, p))
}

// Notify implements review.Kind.
func (*Kind) Notify(ctx context.Context, tx *store.Tx, id, event string) error {
	return notice(ctx, tx, id, event)
}

func notice(ctx context.Context, tx *store.Tx, id, event string) error {
	return tx.Enqueue(ctx, events.TopicApplicationNotice, id, events.ApplicationNotice{Kind: events.NoticeMerchant, ApplicationID: id, Event: event})
}

// The kinds of match (and risk codes).
const (
	matchBanned    = "BANNED_MERCHANT"
	matchSuspended = "SUSPENDED_MERCHANT"
	matchRejected  = "REJECTED_APPLICATION"
)

func on(reg, tax, email, phone, login bool) (codes []string, strong bool) {
	for _, x := range []struct {
		hit    bool
		code   string
		strong bool
	}{{reg, "REGISTRATION_NUMBER", true}, {tax, "TAX_NUMBER", true}, {login, "LOGIN", true}, {email, "EMAIL", false}, {phone, "PHONE", false}} {
		if x.hit {
			codes = append(codes, x.code)
			strong = strong || x.strong
		}
	}
	return codes, strong
}

// riskMatches are the refused and closed businesses the application has
// something in common with (PLAN G-8). They send it to senior review; none
// rejects it.
func riskMatches(ctx context.Context, q *sqlc.Queries, id string) ([]review.Match, error) {
	out := []review.Match{}
	ms, err := q.RiskMerchants(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		kind := matchBanned
		if m.Status != "BANNED" {
			kind = matchSuspended
		}
		codes, strong := on(m.OnReg, m.OnTax, m.OnEmail, m.OnPhone, m.OnLogin)
		out = append(out, review.Match{Kind: kind, ID: m.ID, Name: m.LegalBusinessName, CountryID: m.CountryId, On: codes, Strong: strong,
			BanOverturned: kind == matchBanned && m.BanOverturned})
	}
	rs, err := q.RiskApplications(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, m := range rs {
		codes, strong := on(m.OnReg, m.OnTax, m.OnEmail, m.OnPhone, m.OnLogin)
		out = append(out, review.Match{Kind: matchRejected, ID: m.ID, Name: m.LegalBusinessName, CountryID: m.CountryId, On: codes, Strong: strong})
	}
	return out, nil
}

// banFindings: the same business as a banned merchant is not approved while
// its ban stands (only an overturned ban appeal lifts it); a shared contact
// must be explained by the approver.
func banFindings(ms []review.Match) []review.Finding {
	strong, weak := false, false
	for _, m := range ms {
		if m.Kind == matchBanned && !m.BanOverturned {
			strong, weak = strong || m.Strong, weak || !m.Strong
		}
	}
	var out []review.Finding
	if strong {
		out = append(out, review.Finding{Code: "BANNED_BUSINESS",
			Message: "This is the same business or login as a banned merchant. It can only be approved after that ban is overturned on appeal."})
	}
	if weak {
		out = append(out, review.Finding{Code: "BAN_MATCH_UNRESOLVED", Overridable: true,
			Message: "This application shares contact details with a banned merchant. Say why it is a different business to approve it."})
	}
	return out
}

func (k *Kind) assess(ctx context.Context, q *sqlc.Queries, db store.DB, a sqlc.MerchantApplication, now time.Time) (review.Assessment, []review.Match, error) {
	var out review.Assessment
	add := func(code, msg string, overridable bool) {
		out.Findings = append(out.Findings, review.Finding{Code: code, Message: msg, Overridable: overridable})
	}
	if fs := missing(a); len(fs) > 0 {
		names := make([]string, len(fs))
		for i, f := range fs {
			names[i] = f.Field
		}
		add("APPLICATION_INCOMPLETE", "The application is missing: "+strings.Join(names, ", "), false)
	}
	rs, err := requirements(ctx, k.Documents, db, a, now)
	if err != nil {
		return out, nil, err
	}
	out.Findings = append(out.Findings, review.DocumentFindings(rs)...)
	u, err := q.Applicant(ctx, a.UserId.String)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && (u.IsDeleted || !u.IsActive || u.IsBanned):
		add("APPLICANT_UNAVAILABLE", "The applicant's login is deleted, inactive or banned", false)
	case err != nil:
		return out, nil, err
	default:
		member, err := q.ActiveMembershipExists(ctx, u.ID)
		if err != nil {
			return out, nil, err
		}
		if member {
			add("APPLICANT_IS_A_MEMBER", "The applicant already belongs to another merchant", false)
		}
	}
	holders, err := q.ContactHolders(ctx, sqlc.ContactHoldersParams{Email: a.BusinessEmail.String, Phone: a.BusinessPhone.String, CountryID: a.CountryId})
	if err != nil {
		return out, nil, err
	}
	if len(holders) > 0 {
		add("BUSINESS_CONTACT_IN_USE", "Another merchant account already uses this business email or phone number", false)
	}
	if _, conflict, err := entityOf(ctx, q, a); err != nil {
		return out, nil, err
	} else if conflict {
		add("LEGAL_ENTITY_CONFLICT", "The registration and tax numbers don't agree with a legal entity already on record. Approving leaves the merchant unlinked.", true)
	}
	ms, err := riskMatches(ctx, q, a.ID)
	if err != nil {
		return out, nil, err
	}
	out.Findings = append(out.Findings, banFindings(ms)...)
	out.RiskReasons = review.RiskCodes(ms)
	return out, ms, nil
}

// Assess implements review.Kind.
func (k *Kind) Assess(ctx context.Context, tx *store.Tx, id string, now time.Time) (review.Assessment, error) {
	a, err := tx.Q.ApplicationByID(ctx, id)
	if err != nil {
		return review.Assessment{}, err
	}
	out, _, err := k.assess(ctx, tx.Q, tx.Tx, a, now)
	return out, err
}

// entityOf is the legal entity the application names: its id when one on
// record agrees, "" when there is none, or a conflict when the two numbers
// point at different entities or disagree with the one found.
func entityOf(ctx context.Context, q *sqlc.Queries, a sqlc.MerchantApplication) (id string, conflict bool, err error) {
	rows, err := q.LegalEntitiesByNumber(ctx, sqlc.LegalEntitiesByNumberParams{CountryID: a.CountryId, RegistrationNumber: a.RegistrationNumber, TaxNumber: a.TaxId})
	if err != nil || len(rows) == 0 {
		return "", false, err
	}
	agree := func(x, y pgtype.Text) bool { return !x.Valid || !y.Valid || x.String == y.String }
	if len(rows) > 1 || !agree(rows[0].RegistrationNumber, a.RegistrationNumber) || !agree(rows[0].TaxRegistrationNumber, a.TaxId) {
		return "", true, nil
	}
	return rows[0].ID, false, nil
}

// Approve implements review.Kind: the merchant (ACTIVE), its first
// MERCHANT_ADMIN, its legal entity, its documents and its profile shell, or
// nothing. The merchant is not cleared to sell: outlets are applied for
// separately, and payouts and the profile's publication stay to be done.
func (k *Kind) Approve(ctx context.Context, tx *store.Tx, id, adminID string, now time.Time) (any, func(context.Context), error) {
	q, at := tx.Q, store.TS(now)
	a, err := q.ApplicationByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	entity, conflict, err := entityOf(ctx, q, a)
	if err != nil {
		return nil, nil, err
	}
	if entity == "" && !conflict {
		if entity, err = q.InsertLegalEntity(ctx, sqlc.InsertLegalEntityParams{LegalName: a.LegalBusinessName.String, CountryID: a.CountryId,
			RegistrationNumber: a.RegistrationNumber, TaxRegistrationNumber: a.TaxId, AdminID: store.Text(adminID), Now: at}); err != nil {
			return nil, nil, err
		}
		if err := tx.Audit(ctx, store.Admin(adminID), "legal_entity.created", "LegalEntity", entity,
			map[string]any{"after": map[string]any{"legalName": a.LegalBusinessName.String}}, map[string]any{"applicationId": id}, now); err != nil {
			return nil, nil, err
		}
	}
	merchantID, err := q.InsertApprovedMerchant(ctx, sqlc.InsertApprovedMerchantParams{ApplicationID: id, LegalEntityID: store.Text(entity), Now: at})
	if err != nil {
		return nil, nil, err
	}
	memberID, err := q.InsertFirstAdmin(ctx, sqlc.InsertFirstAdminParams{MerchantID: merchantID, MerchantUserID: a.UserId, Now: at})
	if err != nil {
		return nil, nil, err
	}
	if k.Documents == nil {
		return nil, nil, errors.New("merchant: no documents source")
	}
	if err := shell(ctx, tx, a, merchantID, now); err != nil {
		return nil, nil, err
	}
	if err := k.Move(ctx, tx, id, review.Decision{To: review.Approved, AdminID: adminID, At: now}); err != nil {
		return nil, nil, err
	}
	if err := tx.Audit(ctx, store.Admin(adminID), "merchant_account.created", "MerchantAccount", merchantID,
		map[string]any{"after": map[string]any{"status": "ACTIVE", "legalBusinessName": a.LegalBusinessName.String, "countryId": a.CountryId}},
		map[string]any{"applicationId": id, "legalEntityId": str(store.Text(entity)), "firstMemberId": memberID}, now); err != nil {
		return nil, nil, err
	}
	// Last: it decides the new merchant's compliance, from everything above.
	if err := k.Documents.Attach(ctx, tx.Tx, Subject(a), merchantID, adminID, now); err != nil {
		return nil, nil, err
	}
	if err := tx.Enqueue(ctx, events.TopicMerchantChanged, merchantID, events.MerchantChanged{MerchantID: merchantID, CountryID: a.CountryId, Action: "approved"}); err != nil {
		return nil, nil, err
	}
	if err := tx.Enqueue(ctx, events.TopicMemberChanged, memberID, events.MemberChanged{MemberID: memberID, MerchantID: merchantID, Action: "joined"}); err != nil {
		return nil, nil, err
	}
	return map[string]any{"merchantId": merchantID, "status": "ACTIVE"}, nil, nil
}

// shell is the merchant's unpublished profile, named after the business. The
// name is screened like any profile save: a flag queues it for moderation.
func shell(ctx context.Context, tx *store.Tx, a sqlc.MerchantApplication, merchantID string, now time.Time) error {
	name := a.LegalBusinessName.String
	if r := []rune(name); len(r) > 150 {
		name = string(r[:150])
	}
	flags := moderation.ScreenText(moderation.Field{Name: "displayName", Value: name})
	if f := moderation.CheckImpersonation(name); f != nil {
		flags = append(flags, *f)
	}
	dup, err := tx.Q.DuplicateDisplayName(ctx, sqlc.DuplicateDisplayNameParams{DisplayName: name, MerchantID: merchantID, CountryID: a.CountryId})
	if err != nil {
		return err
	}
	if dup {
		flags = append(flags, moderation.Flag{Field: "displayName", Reason: moderation.ReasonDuplicateName})
	}
	p := sqlc.InsertMerchantProfileParams{MerchantID: merchantID, DisplayName: name, ReviewStatus: sqlc.ProfileReviewStatusAUTOAPPROVED, FlagReasons: []string{}, Now: store.TS(now)}
	if len(flags) > 0 {
		p.ReviewStatus, p.FlaggedAt = sqlc.ProfileReviewStatusFLAGGED, store.TS(now)
		for _, f := range flags {
			if !slices.Contains(p.FlagReasons, f.Reason) {
				p.FlagReasons = append(p.FlagReasons, f.Reason)
			}
		}
		if p.FlagDetails, err = json.Marshal(flags); err != nil {
			return err
		}
	}
	id, err := tx.Q.InsertMerchantProfile(ctx, p)
	if err != nil {
		return err
	}
	if err := tx.Audit(ctx, store.System, "merchant_profile.created", "MerchantProfile", id,
		map[string]any{"after": map[string]any{"displayName": name, "reviewStatus": string(p.ReviewStatus)}},
		map[string]any{"merchantId": merchantID, "context": "application approved"}, now); err != nil || len(flags) == 0 {
		return err
	}
	return tx.Enqueue(ctx, events.TopicProfileFlagged, id, events.ProfileFlagged{ProfileID: id, MerchantID: merchantID,
		MerchantName: a.LegalBusinessName.String, CountryID: a.CountryId, DisplayName: name, Flags: flags, Context: "created"})
}

// Present implements review.Kind: the ERP's application detail.
func (k *Kind) Present(ctx context.Context, id string, scope iam.Scope) (map[string]any, error) {
	q, now := k.Store.Q, k.now()
	a, err := q.ApplicationByID(ctx, id)
	if err != nil {
		return nil, err
	}
	out := present(a)
	if out["country"], out["merchantType"], err = labels(ctx, q, a); err != nil {
		return nil, err
	}
	rs, err := requirements(ctx, k.Documents, k.Store.DB(), a, now)
	if err != nil {
		return nil, err
	}
	out["documents"], out["requirements"] = documents(rs), rs
	out["user"] = nil
	if u, err := q.Applicant(ctx, a.UserId.String); err == nil {
		out["user"] = map[string]any{"id": u.ID, "email": u.Email, "isBanned": u.IsBanned}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	out["matches"] = []review.Match{}
	if s := string(a.Status); !review.Terminal(s) {
		as, ms, err := k.assess(ctx, q, k.Store.DB(), a, now)
		if err != nil {
			return nil, err
		}
		out["findings"], out["matches"] = append([]review.Finding{}, as.Findings...), review.Mask(ms, scope)
	}
	return out, nil
}

// The queue's filters.
var (
	statuses = []string{review.Submitted, review.UnderReview, review.NeedsRevision, review.Approved, review.Rejected, review.Withdrawn}
	queues   = []string{"mine", "unassigned", "escalated", "high_risk"}
)

type listed struct {
	ID                   string  `json:"id"`
	LegalBusinessName    *string `json:"legalBusinessName"`
	BusinessEmail        *string `json:"businessEmail"`
	OwnerFirstName       *string `json:"ownerFirstName"`
	OwnerLastName        *string `json:"ownerLastName"`
	Status               string  `json:"status"`
	SubmittedAt          any     `json:"submittedAt"`
	CreatedAt            any     `json:"createdAt"`
	RevisionCount        int32   `json:"revisionCount"`
	CountryID            string  `json:"countryId"`
	AssignedReviewerID   *string `json:"assignedReviewerId"`
	AssignedReviewerName *string `json:"assignedReviewerName"`
	AssignedAt           any     `json:"assignedAt"`
	EscalatedByAdminID   *string `json:"escalatedByAdminId"`
	EscalatedAt          any     `json:"escalatedAt"`
	RiskLevel            string  `json:"riskLevel"`
	Country              label   `json:"country"`
	MerchantType         label   `json:"merchantType"`
	Count                struct {
		Documents int `json:"documents"`
	} `json:"_count"`
}

func (h *Handlers) query(r *http.Request) (review.Query, sqlc.ListApplicationsParams, error) {
	a := review.ActorOf(r)
	q, err := review.ParseQuery(r, statuses, queues)
	if err != nil {
		return q, sqlc.ListApplicationsParams{}, err
	}
	scope := review.Countries(a.Scope)
	country, err := q.Country(r.Context(), h.Store.Q, scope)
	p := sqlc.ListApplicationsParams{CountryIds: scope, CountryID: country, Status: store.Text(q.Status), Queue: q.Queue, ActorID: a.ID, Search: store.Text(q.Search)}
	p.RowLimit, p.RowOffset = q.Limits()
	return q, p, err
}

// List: GET /api/admin/v1/merchants/applications
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	q, p, err := h.query(r)
	if err != nil {
		return err
	}
	total, err := h.Store.Q.CountApplications(ctx, sqlc.CountApplicationsParams{CountryIds: p.CountryIds, CountryID: p.CountryID, Status: p.Status,
		Queue: p.Queue, ActorID: p.ActorID, Search: p.Search})
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.ListApplications(ctx, p)
	if err != nil {
		return err
	}
	ids := make([]pgtype.Text, len(rows))
	for i, x := range rows {
		ids[i] = x.AssignedReviewerId
	}
	name, err := review.NamesOf(ctx, h.Admins, ids...)
	if err != nil {
		return err
	}
	apps := make([]string, len(rows))
	for i, x := range rows {
		apps[i] = x.ID
	}
	if h.Documents == nil {
		return errors.New("merchant: no documents source")
	}
	docs, err := h.Documents.Counts(ctx, h.Store.DB(), apps)
	if err != nil {
		return err
	}
	out := make([]listed, len(rows))
	for i, x := range rows {
		out[i] = listed{ID: x.ID, LegalBusinessName: str(x.LegalBusinessName), BusinessEmail: str(x.BusinessEmail), OwnerFirstName: str(x.OwnerFirstName),
			OwnerLastName: str(x.OwnerLastName), Status: x.Status, SubmittedAt: tm(x.SubmittedAt), CreatedAt: tm(x.CreatedAt), RevisionCount: x.RevisionCount,
			CountryID: x.CountryId, AssignedReviewerID: str(x.AssignedReviewerId), AssignedReviewerName: name(x.AssignedReviewerId), AssignedAt: tm(x.AssignedAt),
			EscalatedByAdminID: str(x.EscalatedByAdminId), EscalatedAt: tm(x.EscalatedAt), RiskLevel: x.RiskLevel,
			Country: label{ID: x.CountryId, Name: x.CountryName, Code: x.CountryCode}, MerchantType: label{ID: x.MerchantTypeId, Name: x.MerchantTypeName}}
		out[i].Count.Documents = docs[x.ID]
	}
	return ok(w, "Applications fetched", q.Paged("applications", out, total))
}

// Export: GET /api/admin/v1/merchants/applications/export
func (h *Handlers) Export(w http.ResponseWriter, r *http.Request) error {
	_, p, err := h.query(r)
	if err != nil {
		return err
	}
	p.RowLimit, p.RowOffset = review.ExportLimit, 0
	rows, err := h.Store.Q.ListApplications(r.Context(), p)
	if err != nil {
		return err
	}
	out := make([][]string, len(rows))
	for i, x := range rows {
		out[i] = []string{x.LegalBusinessName.String, x.BusinessEmail.String, x.CountryName, x.MerchantTypeName, x.Status, review.Day(x.SubmittedAt),
			x.AssignedReviewerId.String, x.EscalatedByAdminId.String, review.Day(x.CreatedAt)}
	}
	return review.WriteCSV(w, "merchant-applications", h.now(), []string{"Business Name", "Business Email", "Country", "Category", "Status", "Submitted",
		"Assigned Reviewer Id", "Escalated By Admin Id", "Created"}, out)
}
