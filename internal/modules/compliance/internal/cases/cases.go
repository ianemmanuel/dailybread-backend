// Package cases is the ERP's handling of compliance issues: who takes a case,
// hands it on or up, reminds the merchant, and waives a requirement for a
// time. The cases themselves are opened, updated and resolved by package
// state, from the documents; nothing here can make an issue go away except a
// waiver, and that only holds off its consequence.
package cases

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/directory"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/notices"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/requirements"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Handlers serve /api/admin/v1/merchants/compliance.
type Handlers struct {
	Store  *store.Store
	State  *state.Service
	Admins ports.Admins
	Now    func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

const entity = "MerchantComplianceCase"

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errCase         = refuse(404, "NOT_FOUND", "Compliance case not found")
	errMerchant     = refuse(404, "NOT_FOUND", "Merchant account not found")
	errWaiver       = refuse(404, "NOT_FOUND", "Waiver not found")
	errReason       = refuse(400, "MISSING_FIELDS", "reason is required")
	errTarget       = refuse(400, "MISSING_FIELDS", "targetAdminId is required")
	errEscalatedBy  = refuse(403, "ESCALATED_BY_YOU", "You escalated this case and can no longer act on it")
	errReceiver     = refuse(403, "ESCALATION_RECEIVER_ONLY", "This case was escalated and is only actionable by admins who receive escalations")
	errGlobal       = refuse(403, "GLOBAL_CANNOT_CLAIM_ESCALATION", "Escalated compliance cases can only be claimed by country-scoped admins for that country")
	errClaimed      = refuse(409, "ALREADY_CLAIMED", "Case is already claimed")
	errClaimedNow   = refuse(409, "ALREADY_CLAIMED", "Case was claimed by another admin just now")
	errUnavailable  = refuse(403, "REVIEWER_UNAVAILABLE", "You are unavailable and cannot claim new cases")
	errNotClaimed   = refuse(403, "NOT_CLAIMED", "Claim this compliance issue before you act on it")
	errNotYours     = refuse(403, "NOT_ASSIGNED_REVIEWER", "This case is assigned to another admin")
	errTerminal     = refuse(403, "TERMINAL_ESCALATION", "This case reached you via escalation: it must be resolved directly, not escalated again")
	errNoReceiver   = refuse(400, "NO_ESCALATION_RECEIVER", "No admin can currently receive escalations for this country. Reassign the case directly, or ask a supervisor to grant the receive-escalation permission.")
	errToSelf       = refuse(400, "TARGET_IS_SELF", "Cannot escalate to yourself")
	errToEscalator  = refuse(400, "TARGET_IS_ESCALATOR", "Cannot reassign to the admin who escalated this case")
	errNoChange     = refuse(400, "NO_CHANGE", "Case is already assigned to this admin")
	errStale        = refuse(409, "CASE_CHANGED", "This case changed in the meantime. Reload and try again.")
	errLegal        = refuse(409, "LEGALLY_MANDATORY", "The law requires this document: it cannot be waived")
	errNotRequired  = refuse(409, "NOT_REQUIRED", "This document is not required any more")
	errExpiring     = refuse(409, "STILL_VALID", "The document is still valid: there is nothing to waive yet")
	errWaived       = refuse(409, "ALREADY_WAIVED", "This requirement is already waived")
	errRevoked      = refuse(409, "ALREADY_REVOKED", "This waiver has already been revoked")
	errWaiverPeriod = refuse(400, "INVALID_EXPIRY", "expiresAt must be in the future, and at most one year away")
	errNotifySoon   = refuse(409, "NOTIFIED_RECENTLY", "The merchant was reminded less than an hour ago")
)

func badStatus(s string) error {
	return refuse(400, "INVALID_STATUS", "This issue is already "+strings.ToLower(s))
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func tm(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

// ─── Reading ─────────────────────────────────────────────────────────────────

type waiverInfo struct {
	ID        string      `json:"id"`
	Reason    string      `json:"reason"`
	ExpiresAt *httpx.Time `json:"expiresAt"`
	GrantedBy string      `json:"grantedByAdminId"`
	Name      *string     `json:"grantedByAdminName"`
}

type caseInfo struct {
	ID                    string      `json:"id"`
	Status                string      `json:"status"`
	CreatedAt             httpx.Time  `json:"createdAt"`
	AssignedReviewerID    *string     `json:"assignedReviewerId"`
	AssignedReviewerName  *string     `json:"assignedReviewerName"`
	AssignedAt            *httpx.Time `json:"assignedAt"`
	EscalatedByID         *string     `json:"escalatedByAdminId"`
	EscalatedByName       *string     `json:"escalatedByAdminName"`
	EscalatedAt           *httpx.Time `json:"escalatedAt"`
	EscalationReason      *string     `json:"escalationReason"`
	ClaimedFromEscalation bool        `json:"claimedFromEscalation"`
	NotifiedCount         int         `json:"notifiedCount"`
	LastNotifiedAt        *httpx.Time `json:"lastNotifiedAt"`
}

// Issue is a case with where its requirement stands now.
type Issue struct {
	ID               string         `json:"id"`
	IssueStatus      string         `json:"issueStatus"`
	CaseKind         string         `json:"caseKind"`
	Severity         string         `json:"severity"`
	InGrace          bool           `json:"inGracePeriod"`
	Protected        bool           `json:"protectedByReview"`
	Blocking         bool           `json:"blocking"`
	Deadline         *httpx.Time    `json:"deadline"`
	ReplacementReady bool           `json:"replacementPending"`
	DocumentID       *string        `json:"documentId"`
	Action           string         `json:"enforcementAction"`
	LegallyMandatory bool           `json:"legallyMandatory"`
	ExpiryDate       *httpx.Time    `json:"expiryDate"`
	DocumentType     map[string]any `json:"documentType"`
	Merchant         map[string]any `json:"merchant"`
	Outlet           map[string]any `json:"outlet"`
	Waiver           *waiverInfo    `json:"waiver,omitempty"`
	Case             *caseInfo      `json:"case"`
	// Capabilities is what the viewer may do with it now.
	Capabilities map[string]bool `json:"capabilities"`
}

// custody is what the case rules read.
type custody struct {
	Status, Assignee, EscalatedBy string
	Escalated, FromEscalation     bool
}

func (c custody) closed() bool { return c.Status == "RESOLVED" || c.Status == "WAIVED" }

// claimable is who may take a case nobody holds.
func claimable(a ports.Admin, c custody) error {
	switch {
	case c.closed():
		return badStatus(c.Status)
	case c.Assignee != "":
		return errClaimed
	case c.EscalatedBy == a.ID:
		return errEscalatedBy
	case c.Status == "ESCALATED":
		if !a.Perms.Has(iam.PermMerchantsComplianceReceiveEscalation) {
			return errReceiver
		}
		if a.Scope.IsGlobal() {
			return errGlobal
		}
	}
	return nil
}

// holds requires the case to be the admin's.
func holds(a ports.Admin, c custody) error {
	switch {
	case c.EscalatedBy == a.ID && c.Assignee != a.ID:
		return errEscalatedBy
	case c.Assignee == "":
		return errNotClaimed
	case c.Assignee != a.ID:
		return errNotYours
	}
	return nil
}

func escalatable(a ports.Admin, c custody) error {
	if c.closed() {
		return badStatus(c.Status)
	}
	if err := holds(a, c); err != nil {
		return err
	}
	if c.FromEscalation {
		return errTerminal
	}
	return nil
}

func capabilities(a ports.Admin, c custody, i *state.Item) map[string]bool {
	p := a.Perms
	mine := holds(a, c) == nil
	return map[string]bool{
		"canClaim":    p.Has(iam.PermMerchantsComplianceClaim) && claimable(a, c) == nil,
		"canEscalate": p.Has(iam.PermMerchantsComplianceEscalate) && escalatable(a, c) == nil,
		"canReassign": p.Has(iam.PermMerchantsComplianceReassign) && !c.closed(),
		"canNotify":   p.Has(iam.PermMerchantsComplianceManage) && mine && !c.closed(),
		"canWaive": p.Has(iam.PermMerchantsComplianceManage) && mine && !c.closed() && i != nil && i.Requirement.Required && !i.Requirement.LegallyMandatory &&
			i.Issue != "" && i.Issue != rules.IssueExpiring,
		"canRevokeWaiver": p.Has(iam.PermMerchantsComplianceManage) && c.Status == "WAIVED",
	}
}

func rowCustody(c row) custody {
	return custody{Status: c.Status, Assignee: c.AssignedReviewerId.String, EscalatedBy: c.EscalatedByAdminId.String, Escalated: c.EscalatedAt.Valid, FromEscalation: c.ClaimedFromEscalation}
}

func (h *Handlers) present(ctx context.Context, a ports.Admin, cs []row, now time.Time) ([]Issue, error) {
	var admins []string
	for _, c := range cs {
		for _, id := range []string{c.AssignedReviewerId.String, c.EscalatedByAdminId.String, c.WaiverGrantedBy} {
			if id != "" && !slices.Contains(admins, id) {
				admins = append(admins, id)
			}
		}
	}
	names, err := h.Admins.AdminNames(ctx, admins)
	if err != nil {
		return nil, err
	}
	states := map[string]*state.State{}
	out := make([]Issue, len(cs))
	for i, c := range cs {
		key := c.MerchantId + "/" + c.OutletId.String
		s, ok := states[key]
		if !ok {
			if c.OutletId.Valid {
				s, err = h.State.Outlet(ctx, h.Store.DB(), c.OutletId.String, now)
			} else {
				s, err = h.State.Merchant(ctx, h.Store.DB(), c.MerchantId, now)
			}
			if err != nil && !errors.Is(err, state.ErrMerchantNotFound) && !errors.Is(err, state.ErrOutletNotFound) {
				return nil, err
			}
			states[key] = s
		}
		is := Issue{ID: c.ID, IssueStatus: c.IssueType, CaseKind: c.IssueType, Severity: c.Severity, Action: rules.Warn,
			DocumentType: map[string]any{"id": c.DocumentTypeId, "name": c.DocumentTypeName},
			Merchant:     map[string]any{"id": c.MerchantId, "legalBusinessName": c.LegalBusinessName, "countryId": c.CountryId, "countryName": c.CountryName, "status": c.MerchantStatus},
			Case: &caseInfo{ID: c.ID, Status: c.Status, CreatedAt: httpx.Time(c.CreatedAt.Time), AssignedReviewerID: store.Ptr(c.AssignedReviewerId), AssignedReviewerName: orNil(names[c.AssignedReviewerId.String]),
				AssignedAt: tm(store.Time(c.AssignedAt)), EscalatedByID: store.Ptr(c.EscalatedByAdminId), EscalatedByName: orNil(names[c.EscalatedByAdminId.String]),
				EscalatedAt: tm(store.Time(c.EscalatedAt)), EscalationReason: store.Ptr(c.EscalationReason), ClaimedFromEscalation: c.ClaimedFromEscalation,
				NotifiedCount: int(c.NotifiedCount), LastNotifiedAt: tm(store.Time(c.LastNotifiedAt))}}
		if c.Status == "WAIVED" {
			is.IssueStatus = "WAIVED"
		}
		if c.OutletId.Valid {
			is.Outlet = map[string]any{"id": c.OutletId.String, "name": c.OutletName}
		}
		if c.WaiverId != "" {
			is.Waiver = &waiverInfo{ID: c.WaiverId, Reason: c.WaiverReason, ExpiresAt: tm(store.Time(c.WaiverExpiresAt)), GrantedBy: c.WaiverGrantedBy, Name: orNil(names[c.WaiverGrantedBy])}
		}
		var item *state.Item
		if s != nil {
			for j := range s.Items {
				if s.Items[j].Requirement.DocumentTypeID == c.DocumentTypeId {
					item = &s.Items[j]
				}
			}
		}
		if item != nil {
			is.InGrace, is.Protected, is.Blocking, is.ExpiryDate = item.InGrace, item.Protected, item.Gates(), tm(item.Expiry)
			is.Action, is.LegallyMandatory = item.Requirement.Action, item.Requirement.LegallyMandatory
			is.ReplacementReady = item.Pending != nil && item.Pending.Status == store.Pending
			if item.ConsequenceAt != nil && !item.Enforced && !item.Waived && is.Action != rules.Warn {
				is.Deadline = tm(item.ConsequenceAt)
			}
			switch {
			case is.ReplacementReady:
				is.DocumentID = &item.Pending.ID
			case item.Current != nil:
				is.DocumentID = &item.Current.ID
			}
		}
		is.Capabilities = capabilities(a, rowCustody(c), item)
		out[i] = is
	}
	return out, nil
}

// row is a case with whose it is.
type row struct {
	sqlc.CasesRow
	LegalBusinessName, CountryId, CountryName, MerchantStatus, OutletName string //nolint:revive // as the columns beside them
}

// filter is what a list asks for. The merchants and outlets it covers, and
// their names, are looked up once (package directory).
type filter struct {
	sqlc.CaseCountsParams
	book       directory.Book
	countryID  string
	page, size int
}

// open looks up the merchants and outlets whose cases these are, among those
// the admin may see.
func (h *Handlers) open(ctx context.Context, p sqlc.CaseSubjectsParams, countries []string) (directory.Book, error) {
	subjects, err := h.Store.Q.CaseSubjects(ctx, p)
	if err != nil {
		return directory.Book{}, err
	}
	q := ports.Lookup{CountryIDs: countries}
	for _, s := range subjects {
		if !slices.Contains(q.MerchantIDs, s.MerchantId) {
			q.MerchantIDs = append(q.MerchantIDs, s.MerchantId)
		}
		if s.OutletId.Valid {
			q.OutletIDs = append(q.OutletIDs, s.OutletId.String)
		}
	}
	return directory.Open(ctx, h.Store.DB(), h.State.Merchants, h.State.Countries, q)
}

// cases reads the cases of the book's subjects.
func (h *Handlers) cases(ctx context.Context, b directory.Book, p sqlc.CasesParams) ([]row, error) {
	c := b.Columns()
	p.MerchantIds, p.MerchantNames, p.OutletIds, p.OutletNames = c.MerchantIDs, c.MerchantNames, c.OutletIDs, c.OutletNames
	rows, err := h.Store.Q.Cases(ctx, p)
	out := make([]row, len(rows))
	for i, r := range rows {
		m := b.Merchants[r.MerchantId]
		out[i] = row{CasesRow: r, LegalBusinessName: m.Name, CountryId: m.CountryID, CountryName: b.Countries[m.CountryID], MerchantStatus: m.Status,
			OutletName: b.Outlets[r.OutletId.String].Name}
	}
	return out, err
}

func (h *Handlers) filter(r *http.Request, a ports.Admin) (filter, error) {
	q := r.URL.Query()
	f := filter{CaseCountsParams: sqlc.CaseCountsParams{DocumentTypeID: store.Text(q.Get("documentTypeId")), Issue: store.Text(q.Get("status")),
		Queue: store.Text(q.Get("queue")), ActorID: a.ID, Search: store.Text(strings.TrimSpace(q.Get("search")))}}
	if f.Queue.String == "all" {
		f.Queue = store.Text("")
	}
	f.page, f.size = requirements.Paging(r, 20)
	if slug := q.Get("countrySlug"); slug != "" {
		id, err := h.State.Countries.CountryIDBySlug(r.Context(), h.Store.DB(), slug)
		if errors.Is(err, ports.ErrCountryNotFound) || err == nil && !a.Covers(id) {
			return f, refuse(404, "NOT_FOUND", "Country not found")
		}
		if err != nil {
			return f, err
		}
		f.countryID = id
	}
	var err error
	if f.book, err = h.open(r.Context(), sqlc.CaseSubjectsParams{DocumentTypeID: f.DocumentTypeID}, directory.Within(a.Countries(), f.countryID)); err != nil {
		return f, err
	}
	c := f.book.Columns()
	f.MerchantIds, f.MerchantNames, f.OutletIds, f.OutletNames = c.MerchantIDs, c.MerchantNames, c.OutletIDs, c.OutletNames
	return f, nil
}

func (f filter) rows(limit, offset int, now time.Time) sqlc.CasesParams {
	return sqlc.CasesParams{Now: store.TS(now), DocumentTypeID: f.DocumentTypeID, Issue: f.Issue, Queue: f.Queue,
		ActorID: f.ActorID, Search: f.Search, RowLimit: int32(limit), RowOffset: int32(offset)} //nolint:gosec // bounded by Paging
}

func (f filter) envelope(name string, rows any, total int, c sqlc.CaseCountsRow) map[string]any {
	return map[string]any{name: rows, "total": total, "page": f.page, "pageSize": f.size, "totalPages": max(1, (total+f.size-1)/f.size), "missingCount": c.Missing,
		"expiredCount": c.Expired, "expiringCount": c.Expiring, "invalidatedCount": c.Invalidated, "waivedCount": c.Waived, "affectedMerchantCount": c.Merchants}
}

// Overview: GET …/overview: the open cases, worst first.
func (h *Handlers) Overview(w http.ResponseWriter, r *http.Request) error {
	a, now := ports.AdminOf(r), h.now()
	f, err := h.filter(r, a)
	if err != nil {
		return err
	}
	counts, total, err := h.counts(r.Context(), f)
	if err != nil {
		return err
	}
	rows, err := h.cases(r.Context(), f.book, f.rows(f.size, (f.page-1)*f.size, now))
	if err != nil {
		return err
	}
	out, err := h.present(r.Context(), a, rows, now)
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Compliance overview fetched", f.envelope("issues", out, int(total.Total), counts))
}

// counts are the cards' totals (without the status filter) and the page's own.
func (h *Handlers) counts(ctx context.Context, f filter) (cards, page sqlc.CaseCountsRow, err error) {
	if page, err = h.Store.Q.CaseCounts(ctx, f.CaseCountsParams); err != nil || !f.Issue.Valid {
		return page, page, err
	}
	p := f.CaseCountsParams
	p.Issue = store.Text("")
	cards, err = h.Store.Q.CaseCounts(ctx, p)
	return cards, page, err
}

// ByMerchant: GET …/by-merchant.
func (h *Handlers) ByMerchant(w http.ResponseWriter, r *http.Request) error {
	a := ports.AdminOf(r)
	f, err := h.filter(r, a)
	if err != nil {
		return err
	}
	counts, page, err := h.counts(r.Context(), f)
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.CaseMerchants(r.Context(), sqlc.CaseMerchantsParams{MerchantIds: f.MerchantIds, MerchantNames: f.MerchantNames,
		OutletIds: f.OutletIds, OutletNames: f.OutletNames, DocumentTypeID: f.DocumentTypeID, Issue: f.Issue,
		Queue: f.Queue, ActorID: f.ActorID, Search: f.Search, RowLimit: int32(f.size), RowOffset: int32((f.page - 1) * f.size)}) //nolint:gosec // bounded by Paging
	if err != nil {
		return err
	}
	severity := []string{"CRITICAL", "MEDIUM", "LOW"}
	out := make([]map[string]any, len(rows))
	for i, m := range rows {
		who := f.book.Merchants[m.ID]
		out[i] = map[string]any{"merchant": map[string]any{"id": m.ID, "legalBusinessName": who.Name, "countryId": who.CountryID, "countryName": f.book.Countries[who.CountryID], "status": who.Status},
			"issueCount": m.Issues, "worstSeverity": severity[min(max(int(m.Worst), 1), 3)-1], "hasEscalated": m.HasEscalated, "hasUnclaimed": m.HasUnclaimed}
	}
	return httpx.Success(w, 200, "Compliance by merchant fetched", f.envelope("groups", out, int(page.Merchants), counts))
}

func (h *Handlers) merchantIn(ctx context.Context, a ports.Admin, id string) (ports.Merchant, error) {
	m, err := h.State.Merchants.Merchant(ctx, h.Store.DB(), id)
	if errors.Is(err, ports.ErrMerchantNotFound) || err == nil && !a.Covers(m.CountryID) {
		return m, errMerchant
	}
	return m, err
}

// Merchant: GET …/merchant/{merchantId}: a merchant's and its outlets' open
// cases, the resolved ones, and the waivers.
func (h *Handlers) Merchant(w http.ResponseWriter, r *http.Request) error {
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	m, err := h.merchantIn(ctx, a, r.PathValue("merchantId"))
	if err != nil {
		return err
	}
	rows, err := h.ofMerchant(ctx, a, m.ID, true, now)
	if err != nil {
		return err
	}
	open, resolved := []row{}, []map[string]any{}
	for _, c := range rows {
		if c.Status != "RESOLVED" {
			open = append(open, c)
			continue
		}
		var outlet any
		if c.OutletId.Valid {
			outlet = map[string]any{"id": c.OutletId.String, "name": c.OutletName}
		}
		resolved = append(resolved, map[string]any{"id": c.ID, "caseKind": c.IssueType, "documentType": map[string]any{"id": c.DocumentTypeId, "name": c.DocumentTypeName},
			"outlet": outlet, "createdAt": httpx.Time(c.CreatedAt.Time), "resolvedAt": tm(store.Time(c.ResolvedAt)), "resolutionNote": store.Ptr(c.ResolutionNote)})
	}
	issues, err := h.present(ctx, a, open, now)
	if err != nil {
		return err
	}
	ws, err := h.waivers(ctx, m.ID)
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Merchant compliance fetched", map[string]any{
		"merchant": map[string]any{"id": m.ID, "legalBusinessName": m.Name, "countryId": m.CountryID, "status": m.Status},
		"issues":   issues, "resolved": resolved, "waivers": ws})
}

// ofMerchant are a merchant's and its outlets' cases.
func (h *Handlers) ofMerchant(ctx context.Context, a ports.Admin, merchantID string, resolved bool, now time.Time) ([]row, error) {
	b, err := h.open(ctx, sqlc.CaseSubjectsParams{MerchantID: store.Text(merchantID), Resolved: resolved}, a.Countries())
	if err != nil {
		return nil, err
	}
	return h.cases(ctx, b, sqlc.CasesParams{Now: store.TS(now), MerchantID: store.Text(merchantID), ActorID: a.ID, Resolved: resolved, RowLimit: 200})
}

func (h *Handlers) waivers(ctx context.Context, merchantID string) ([]map[string]any, error) {
	rows, err := h.Store.Q.MerchantWaivers(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	var admins, outlets []string
	for _, w := range rows {
		if w.OutletId.Valid {
			outlets = append(outlets, w.OutletId.String)
		}
		admins = append(admins, w.GrantedByAdminId)
		if w.RevokedByAdminId.Valid {
			admins = append(admins, w.RevokedByAdminId.String)
		}
	}
	names, err := h.Admins.AdminNames(ctx, admins)
	if err != nil {
		return nil, err
	}
	book, err := directory.Open(ctx, h.Store.DB(), h.State.Merchants, h.State.Countries, ports.Lookup{OutletIDs: outlets})
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, len(rows))
	for i, w := range rows {
		var outlet any
		if w.OutletId.Valid {
			outlet = map[string]any{"id": w.OutletId.String, "name": book.Outlets[w.OutletId.String].Name}
		}
		out[i] = map[string]any{"id": w.ID, "outlet": outlet, "documentType": map[string]any{"id": w.DocumentTypeId, "name": w.DocumentTypeName}, "reason": w.Reason,
			"expiresAt": httpx.Time(w.ExpiresAt.Time), "grantedByName": orNil(names[w.GrantedByAdminId]), "createdAt": httpx.Time(w.CreatedAt.Time),
			"revokedAt": tm(store.Time(w.RevokedAt)), "revokedByName": orNil(names[w.RevokedByAdminId.String]), "revokedReason": store.Ptr(w.RevokedReason)}
	}
	return out, nil
}

// History: GET …/cases/{id}/history: everything recorded about a case.
func (h *Handlers) History(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), ports.AdminOf(r)
	c, err := h.find(ctx, a, r.PathValue("id"))
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.AuditTrail(ctx, sqlc.AuditTrailParams{EntityType: entity, EntityID: c.ID})
	if err != nil {
		return err
	}
	var admins []string
	for _, x := range rows {
		if x.AdminUserId.Valid {
			admins = append(admins, x.AdminUserId.String)
		}
	}
	names, err := h.Admins.AdminNames(ctx, admins)
	if err != nil {
		return err
	}
	out := make([]map[string]any, len(rows))
	for i, x := range rows {
		out[i] = map[string]any{"id": x.ID, "action": x.Action, "byName": orNil(names[x.AdminUserId.String]), "bySystem": !x.AdminUserId.Valid, "at": httpx.Time(x.CreatedAt.Time),
			"changes": raw(x.Changes), "metadata": raw(x.Metadata)}
	}
	return httpx.Success(w, 200, "Case history fetched", out)
}

// ─── Acting ──────────────────────────────────────────────────────────────────

func (h *Handlers) find(ctx context.Context, a ports.Admin, id string) (row, error) {
	if id == "" {
		return row{}, refuse(400, "MISSING_FIELDS", "caseId is required")
	}
	b, err := h.open(ctx, sqlc.CaseSubjectsParams{ID: store.Text(id), Resolved: true}, a.Countries())
	if err != nil {
		return row{}, err
	}
	rows, err := h.cases(ctx, b, sqlc.CasesParams{Now: store.TS(h.now()), ID: store.Text(id), ActorID: a.ID, Resolved: true, RowLimit: 1})
	if err != nil {
		return row{}, err
	}
	if len(rows) == 0 {
		return row{}, errCase
	}
	return rows[0], nil
}

func lockCase(ctx context.Context, tx *store.Tx, id string) (sqlc.MerchantComplianceCase, custody, error) {
	c, err := tx.Q.CaseForUpdate(ctx, id)
	return c, custody{Status: string(c.Status), Assignee: c.AssignedReviewerId.String, EscalatedBy: c.EscalatedByAdminId.String, Escalated: c.EscalatedAt.Valid,
		FromEscalation: c.ClaimedFromEscalation}, err
}

type caseBody struct {
	CaseID        string    `json:"caseId"`
	TargetAdminID string    `json:"targetAdminId"`
	Reason        string    `json:"reason"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

// Validate implements httpx.Validator.
func (b *caseBody) Validate() []httpx.FieldError {
	b.CaseID, b.TargetAdminID, b.Reason = strings.TrimSpace(b.CaseID), strings.TrimSpace(b.TargetAdminID), strings.TrimSpace(b.Reason)
	if len(b.Reason) > 2000 {
		return []httpx.FieldError{{Field: "reason", Message: "is too long"}}
	}
	return nil
}

func changed(before, after map[string]any) map[string]any {
	return map[string]any{"before": before, "after": after}
}

func (h *Handlers) respond(w http.ResponseWriter, r *http.Request, a ports.Admin, id, msg string) error {
	c, err := h.find(r.Context(), a, id)
	if err != nil {
		return err
	}
	out, err := h.present(r.Context(), a, []row{c}, h.now())
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, msg, out[0])
}

func (h *Handlers) available(ctx context.Context, a ports.Admin, countryID string) error {
	_, st, err := h.Admins.AdminStandingFor(ctx, a.ID, iam.PermMerchantsComplianceClaim, countryID)
	if err == nil && st == iam.AdminUnavailable {
		return errUnavailable
	}
	return err
}

func (h *Handlers) claim(ctx context.Context, a ports.Admin, id string, now time.Time) error {
	return h.Store.Write(ctx, func(tx *store.Tx) error {
		c, cu, err := lockCase(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := claimable(a, cu); err != nil {
			return err
		}
		n, err := tx.Q.AssignCase(ctx, sqlc.AssignCaseParams{ID: c.ID, AdminID: a.ID, FromEscalation: cu.Status == "ESCALATED", Was: cu.Status, WasAssignee: c.AssignedReviewerId, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errClaimedNow
		}
		return tx.Audit(ctx, a.By(), "compliance_case.claimed", entity, c.ID,
			changed(map[string]any{"status": cu.Status}, map[string]any{"status": "CLAIMED", "assignedReviewerId": a.ID}), nil, now)
	})
}

// Claim: POST …/cases/claim {caseId}.
func (h *Handlers) Claim(w http.ResponseWriter, r *http.Request) error {
	var b caseBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	a := ports.AdminOf(r)
	c, err := h.find(r.Context(), a, b.CaseID)
	if err != nil {
		return err
	}
	if err := h.available(r.Context(), a, c.CountryId); err != nil {
		return err
	}
	if err := h.claim(r.Context(), a, c.ID, h.now()); err != nil {
		return err
	}
	return h.respond(w, r, a, c.ID, "Case claimed")
}

// ClaimAll: POST …/merchant/{merchantId}/claim-all.
func (h *Handlers) ClaimAll(w http.ResponseWriter, r *http.Request) error {
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	m, err := h.merchantIn(ctx, a, r.PathValue("merchantId"))
	if err != nil {
		return err
	}
	if err := h.available(ctx, a, m.CountryID); err != nil {
		return err
	}
	rows, err := h.ofMerchant(ctx, a, m.ID, false, now)
	if err != nil {
		return err
	}
	claimed, already, skipped := []string{}, []string{}, []map[string]any{}
	for _, c := range rows {
		switch {
		case c.Status == "WAIVED":
			continue
		case c.AssignedReviewerId.String == a.ID:
			already = append(already, c.ID)
			continue
		}
		err := h.claim(ctx, a, c.ID, now)
		var e *httpx.Error
		switch {
		case err == nil:
			claimed = append(claimed, c.ID)
		case errors.As(err, &e):
			skipped = append(skipped, map[string]any{"documentTypeId": c.DocumentTypeId, "documentTypeName": c.DocumentTypeName, "reason": e.Message})
		default:
			return err
		}
	}
	return httpx.Success(w, 200, "Cases claimed", map[string]any{"claimed": claimed, "alreadyMine": already, "skipped": skipped})
}

func standingErr(st iam.AdminStanding) error {
	switch st {
	case iam.AdminEligible:
		return nil
	case iam.AdminNotFound:
		return refuse(404, "TARGET_NOT_FOUND", "Target admin not found")
	case iam.AdminInactive:
		return refuse(400, "TARGET_INACTIVE", "Target admin is not an active admin")
	case iam.AdminUnavailable:
		return refuse(400, "TARGET_UNAVAILABLE", "Target admin is unavailable")
	case iam.AdminOutOfScope:
		return refuse(400, "TARGET_OUT_OF_SCOPE", "Target admin does not have scope over this merchant's country")
	}
	return refuse(400, "TARGET_NOT_CAPABLE", "Target admin does not have the required capability")
}

// needs is the key an admin must hold to be handed the case.
func needs(c custody) iam.PermissionKey {
	if c.Escalated {
		return iam.PermMerchantsComplianceReceiveEscalation
	}
	return iam.PermMerchantsComplianceClaim
}

// Escalate: POST …/cases/escalate {caseId, reason, targetAdminId?}: up to a
// named receiver, or to the country's pool. Whoever escalates is done with it.
func (h *Handlers) Escalate(w http.ResponseWriter, r *http.Request) error {
	var b caseBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.Reason == "" {
		return errReason
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	c, err := h.find(ctx, a, b.CaseID)
	if err != nil {
		return err
	}
	if err := escalatable(a, rowCustody(c)); err != nil {
		return err
	}
	switch b.TargetAdminID {
	case a.ID:
		return errToSelf
	case "":
		hs, err := h.Admins.AdminsHolding(ctx, iam.PermMerchantsComplianceReceiveEscalation, c.CountryId)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(hs, func(x iam.AdminRef) bool { return !x.Global && x.ID != a.ID }) {
			return errNoReceiver
		}
	default:
		_, st, err := h.Admins.AdminStandingFor(ctx, b.TargetAdminID, iam.PermMerchantsComplianceReceiveEscalation, c.CountryId)
		if err != nil {
			return err
		}
		if err := standingErr(st); err != nil {
			return err
		}
	}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		k, cu, err := lockCase(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		if err := escalatable(a, cu); err != nil {
			return err
		}
		return escalate(ctx, tx, k, a.By(), b.TargetAdminID, b.Reason, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, a, c.ID, "Case escalated")
}

func escalate(ctx context.Context, tx *store.Tx, c sqlc.MerchantComplianceCase, by store.Actor, target, reason string, now time.Time) error {
	n, err := tx.Q.EscalateCase(ctx, sqlc.EscalateCaseParams{ID: c.ID, TargetID: store.Text(target), ByID: store.Text(by.AdminID), Reason: reason, Was: string(c.Status),
		WasAssignee: c.AssignedReviewerId, Now: store.TS(now)})
	if err != nil {
		return err
	}
	if n == 0 {
		return errStale
	}
	return tx.Audit(ctx, by, "compliance_case.escalated", entity, c.ID,
		changed(map[string]any{"status": string(c.Status), "assignedReviewerId": store.Ptr(c.AssignedReviewerId)}, map[string]any{"assignedReviewerId": orNil(target)}),
		map[string]any{"reason": reason, "openPool": target == ""}, now)
}

// Reassign: POST …/cases/reassign {caseId, targetAdminId, reason}.
func (h *Handlers) Reassign(w http.ResponseWriter, r *http.Request) error {
	var b caseBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.TargetAdminID == "" {
		return errTarget
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	c, err := h.find(ctx, a, b.CaseID)
	if err != nil {
		return err
	}
	check := func(cu custody) error {
		switch {
		case cu.closed():
			return badStatus(cu.Status)
		case cu.Assignee == b.TargetAdminID:
			return errNoChange
		case cu.EscalatedBy == b.TargetAdminID:
			return errToEscalator
		}
		return nil
	}
	seen := rowCustody(c)
	if err := check(seen); err != nil {
		return err
	}
	_, st, err := h.Admins.AdminStandingFor(ctx, b.TargetAdminID, needs(seen), c.CountryId)
	if err != nil {
		return err
	}
	if err := standingErr(st); err != nil {
		return err
	}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		k, cu, err := lockCase(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		if err := check(cu); err != nil {
			return err
		}
		if needs(cu) != needs(seen) {
			return errStale // who it may go to changed since the target was checked
		}
		n, err := tx.Q.AssignCase(ctx, sqlc.AssignCaseParams{ID: k.ID, AdminID: b.TargetAdminID, FromEscalation: cu.Escalated, Was: cu.Status, WasAssignee: k.AssignedReviewerId, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errStale
		}
		return tx.Audit(ctx, a.By(), "compliance_case.reassigned", entity, k.ID,
			changed(map[string]any{"status": cu.Status, "assignedReviewerId": orNil(cu.Assignee)}, map[string]any{"status": "CLAIMED", "assignedReviewerId": b.TargetAdminID}),
			map[string]any{"reason": orNil(b.Reason)}, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, a, c.ID, "Case reassigned")
}

// Targets: GET …/cases/eligible-targets?caseId=…&for=escalate|reassign.
func (h *Handlers) Targets(w http.ResponseWriter, r *http.Request) error {
	a := ports.AdminOf(r)
	c, err := h.find(r.Context(), a, r.URL.Query().Get("caseId"))
	if err != nil {
		return err
	}
	cu := rowCustody(c)
	key, skip := needs(cu), []string{cu.Assignee, cu.EscalatedBy}
	if r.URL.Query().Get("for") == "escalate" {
		key, skip = iam.PermMerchantsComplianceReceiveEscalation, append(skip, a.ID)
	}
	all, err := h.Admins.AdminsHolding(r.Context(), key, c.CountryId)
	if err != nil {
		return err
	}
	out := []iam.AdminRef{}
	for _, x := range all {
		if !slices.Contains(skip, x.ID) {
			out = append(out, x)
		}
	}
	return httpx.Success(w, 200, "Eligible admins fetched", out)
}

// Notify: POST …/notify {caseId}: reminds the merchant of the issue.
func (h *Handlers) Notify(w http.ResponseWriter, r *http.Request) error {
	var b caseBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	c, err := h.find(ctx, a, b.CaseID)
	if err != nil {
		return err
	}
	kind, subject := store.Merchant, c.MerchantId
	if c.OutletId.Valid {
		kind, subject = store.Outlet, c.OutletId.String
	}
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		// The notification refers to the merchant, so it locks it. The case comes
		// after its subject here as everywhere (state/settle.go), or a settlement
		// of the merchant and this would each wait for what the other holds.
		if err := h.State.Lock(ctx, tx.Tx, kind, subject); err != nil {
			return err
		}
		k, cu, err := lockCase(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		if cu.closed() {
			return badStatus(cu.Status)
		}
		if err := holds(a, cu); err != nil {
			return err
		}
		if k.LastNotifiedAt.Valid && now.Sub(k.LastNotifiedAt.Time) < time.Hour {
			return errNotifySoon
		}
		if err := tx.Q.MarkCaseNotified(ctx, sqlc.MarkCaseNotifiedParams{ID: k.ID, Now: store.TS(now)}); err != nil {
			return err
		}
		name, path := c.LegalBusinessName, "/settings/documents"
		if c.OutletId.Valid {
			name, path = c.OutletName, "/outlets/"+c.OutletId.String
		}
		typ, msg := "COMPLIANCE_MISSING_DOCUMENT", c.DocumentTypeName+" for "+name+" is missing. Upload it now."
		switch string(k.IssueType) {
		case rules.IssueExpired:
			typ, msg = "COMPLIANCE_EXPIRED_DOCUMENT", c.DocumentTypeName+" for "+name+" has expired. Upload a current version now."
		case rules.IssueExpiring:
			typ, msg = "COMPLIANCE_EXPIRING_DOCUMENT", c.DocumentTypeName+" for "+name+" expires soon. Upload the new version now."
		case rules.IssueInvalidated:
			typ, msg = "DOCUMENT_INVALIDATED", c.DocumentTypeName+" for "+name+" is no longer accepted. Upload a new one now."
		}
		if err := notices.Send(ctx, tx, notices.Notice{Type: typ, MerchantID: c.MerchantId, OutletID: c.OutletId.String, Title: "Action needed: " + c.DocumentTypeName, Message: msg, Path: path,
			Metadata: map[string]any{"documentTypeId": c.DocumentTypeId}}, now); err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "compliance_case.merchant_notified", entity, k.ID, nil, map[string]any{"issueType": string(k.IssueType)}, now)
	})
	if errors.Is(err, state.ErrMerchantNotFound) || errors.Is(err, state.ErrOutletNotFound) {
		return errCase
	}
	if err != nil {
		return err
	}
	return h.respond(w, r, a, c.ID, "Merchant notified")
}

// settle locks a case's subject, runs fn, then settles the subject: a waiver
// takes effect by recalculation, never by writing the outcome.
func (h *Handlers) settle(ctx context.Context, a ports.Admin, merchantID, outletID string, now time.Time, fn func(tx *store.Tx) error) error {
	k, id := store.Merchant, merchantID
	if outletID != "" {
		k, id = store.Outlet, outletID
	}
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if err := h.State.Lock(ctx, tx.Tx, k, id); err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		_, err := h.State.Settle(ctx, tx, k, id, a.By(), now)
		return err
	})
	if errors.Is(err, state.ErrMerchantNotFound) || errors.Is(err, state.ErrOutletNotFound) {
		return errCase
	}
	return err
}

// Waive: POST …/waivers {caseId, reason, expiresAt}: holds off the consequence
// of a requirement for a time. The document is still asked for, and the
// issue still counts as one.
func (h *Handlers) Waive(w http.ResponseWriter, r *http.Request) error {
	var b caseBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	if len([]rune(b.Reason)) < 10 {
		return httpx.Validation(httpx.FieldError{Field: "reason", Message: "must be at least 10 characters"})
	}
	if !b.ExpiresAt.After(now) || b.ExpiresAt.After(now.AddDate(1, 0, 1)) {
		return errWaiverPeriod
	}
	c, err := h.find(ctx, a, b.CaseID)
	if err != nil {
		return err
	}
	err = h.settle(ctx, a, c.MerchantId, c.OutletId.String, now, func(tx *store.Tx) error {
		_, cu, err := lockCase(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		if cu.Status == "WAIVED" {
			return errWaived
		}
		if cu.closed() {
			return badStatus(cu.Status)
		}
		if err := holds(a, cu); err != nil {
			return err
		}
		var s *state.State
		if c.OutletId.Valid {
			s, err = h.State.Outlet(ctx, tx.Tx, c.OutletId.String, now)
		} else {
			s, err = h.State.Merchant(ctx, tx.Tx, c.MerchantId, now)
		}
		if err != nil {
			return err
		}
		i := slices.IndexFunc(s.Items, func(i state.Item) bool { return i.Requirement.DocumentTypeID == c.DocumentTypeId })
		switch {
		case i < 0 || !s.Items[i].Requirement.Required:
			return errNotRequired
		case s.Items[i].Requirement.LegallyMandatory:
			return errLegal
		case s.Items[i].Issue == rules.IssueExpiring:
			return errExpiring
		}
		id, err := tx.Q.InsertWaiver(ctx, sqlc.InsertWaiverParams{MerchantID: c.MerchantId, OutletID: c.OutletId, DocumentTypeID: c.DocumentTypeId, Reason: b.Reason,
			ExpiresAt: store.TS(b.ExpiresAt), AdminID: a.ID, Now: store.TS(now)})
		if err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "compliance_waiver.granted", "MerchantComplianceWaiver", id, nil, map[string]any{"caseId": c.ID, "merchantId": c.MerchantId,
			"outletId": store.Ptr(c.OutletId), "documentTypeId": c.DocumentTypeId, "reason": b.Reason, "expiresAt": b.ExpiresAt.UTC()}, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, a, c.ID, "Requirement waived")
}

// Revoke: POST …/waivers/{waiverId}/revoke {reason}.
func (h *Handlers) Revoke(w http.ResponseWriter, r *http.Request) error {
	var b caseBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.Reason == "" {
		return errReason
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	v, err := h.Store.Q.WaiverByID(ctx, r.PathValue("waiverId"))
	if errors.Is(err, pgx.ErrNoRows) {
		return errWaiver
	}
	if err != nil {
		return err
	}
	if _, err := h.merchantIn(ctx, a, v.MerchantId); errors.Is(err, errMerchant) {
		return errWaiver
	} else if err != nil {
		return err
	}
	err = h.settle(ctx, a, v.MerchantId, v.OutletId.String, now, func(tx *store.Tx) error {
		n, err := tx.Q.RevokeWaiver(ctx, sqlc.RevokeWaiverParams{ID: v.ID, AdminID: a.ID, Reason: b.Reason, Now: store.TS(now)})
		if err != nil {
			return err
		}
		if n == 0 {
			return errRevoked
		}
		return tx.Audit(ctx, a.By(), "compliance_waiver.revoked", "MerchantComplianceWaiver", v.ID, nil, map[string]any{"merchantId": v.MerchantId,
			"outletId": store.Ptr(v.OutletId), "documentTypeId": v.DocumentTypeId, "reason": b.Reason}, now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Waiver revoked", map[string]any{"id": v.ID, "revokedAt": httpx.Time(now)})
}

// ─── The scheduled part ──────────────────────────────────────────────────────

// How long a case may wait unclaimed: then its country's alert receivers are
// told (once), and later it goes to the escalation pool.
const (
	staleAfter    = 24 * time.Hour
	escalateAfter = 7 * 24 * time.Hour
	staleJob      = "job:compliance-stale-cases"
)

// Chase alerts about, then escalates, the cases nobody has claimed.
func (h *Handlers) Chase(ctx context.Context, now time.Time) (int, error) {
	n := 0
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if ok, err := tx.Q.TryJobLock(ctx, staleJob); err != nil || !ok {
			return err
		}
		before, escalateBefore := store.TS(now.Add(-staleAfter)), store.TS(now.Add(-escalateAfter))
		whose, err := tx.Q.StaleCaseMerchants(ctx, sqlc.StaleCaseMerchantsParams{Before: before, EscalateBefore: escalateBefore})
		if err != nil {
			return err
		}
		live, _, err := h.State.Merchants.Lookup(ctx, tx.Tx, ports.Lookup{MerchantIDs: whose, Live: true})
		if err != nil {
			return err
		}
		merchants, ids := map[string]ports.Merchant{}, []string{}
		for _, m := range live {
			merchants[m.ID], ids = m, append(ids, m.ID)
		}
		rows, err := tx.Q.StaleCases(ctx, sqlc.StaleCasesParams{Before: before, EscalateBefore: escalateBefore, MerchantIds: ids})
		if err != nil {
			return err
		}
		receivers := map[string][]iam.AdminRef{}
		for _, c := range rows {
			m := merchants[c.MerchantId]
			if !c.StaleNotifiedAt.Valid {
				to, ok := receivers[m.CountryID]
				if !ok {
					if to, err = h.Admins.AdminsHoldingIn(ctx, tx.Tx, iam.PermMerchantsComplianceReceiveStaleAlert, m.CountryID); err != nil {
						return err
					}
					receivers[m.CountryID] = to
				}
				for _, x := range to {
					if x.Global {
						continue
					}
					if err := state.AdminNotice(ctx, tx, x.ID, "COMPLIANCE_CASE_STALE", "Unclaimed compliance issue: "+m.Name,
						c.DocumentTypeName+" for "+m.Name+" has waited for more than a day and nobody has claimed it.",
						map[string]any{"caseId": c.ID, "merchantId": c.MerchantId, "outletId": store.Ptr(c.OutletId)}, now); err != nil {
						return err
					}
				}
				if err := tx.Q.MarkCaseStale(ctx, sqlc.MarkCaseStaleParams{ID: c.ID, Now: store.TS(now)}); err != nil {
					return err
				}
				n++
			}
			if !c.CreatedAt.Time.After(now.Add(-escalateAfter)) {
				k, cu, err := lockCase(ctx, tx, c.ID)
				if err != nil {
					return err
				}
				if cu.Status != "OPEN" {
					continue
				}
				if err := escalate(ctx, tx, k, store.System, "", "Unclaimed for 7 days", now); err != nil {
					return err
				}
				n++
			}
		}
		return nil
	})
	return n, err
}

// Run chases every interval until ctx ends.
func (h *Handlers) Run(ctx context.Context, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := h.Chase(ctx, h.now()); err != nil {
				log.Error("chasing stale compliance cases failed", "err", err.Error())
			} else if n > 0 {
				log.Info("stale compliance cases chased", "actions", n)
			}
		}
	}
}
