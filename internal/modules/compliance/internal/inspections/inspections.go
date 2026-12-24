// Package inspections is premises inspections (architecture §5.5): a visit is
// scheduled, an authorised inspector carries it out and records what they
// found with photos, or an admin who may waives it. It is apart from the
// document review engine. An outcome is final: it is never edited, and its
// evidence with it. The next visit is a new inspection, linked to the one it
// follows. Whether an outlet needs one is its country's policy; which one
// counts is one rule, state.Inspected.
package inspections

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/directory"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/evidence"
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

// Handlers serve the ERP's inspection routes and the merchant app's list.
type Handlers struct {
	State  *state.Service
	Store  *store.Store
	Files  *evidence.Files
	Admins ports.Admins
	Now    func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

const (
	entity = "OutletInspection"

	scheduled  = "SCHEDULED"
	inProgress = "IN_PROGRESS"
	passed     = "PASSED"
	failed     = "FAILED"
	waived     = "WAIVED"

	maxPhotos = 24
)

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errInspection    = refuse(404, "NOT_FOUND", "Inspection not found")
	errOutlet        = refuse(404, "NOT_FOUND", "Outlet not found")
	errEvidence      = refuse(404, "NOT_FOUND", "Photo not found")
	errActive        = refuse(409, "INSPECTION_ACTIVE", "This outlet already has an inspection under way")
	errClosed        = refuse(409, "OUTLET_DECOMMISSIONED", "This outlet is closed")
	errTransition    = refuse(409, "INVALID_TRANSITION", "The inspection is no longer at the stage this needs. Reload and try again.")
	errNotInspector  = refuse(403, "NOT_THE_INSPECTOR", "This inspection is assigned to another inspector")
	errPhotoLimit    = refuse(400, "PHOTO_LIMIT", "An inspection takes at most 24 photos")
	errOutcome       = refuse(400, "INVALID_OUTCOME", "outcome must be PASS or FAIL")
	errCancelReason  = refuse(400, "REASON_REQUIRED", "Say why another inspector's visit is cancelled, in at least 10 characters")
	errNotCanceller  = refuse(403, "NOT_THE_INSPECTOR", "This visit is another inspector's. Cancelling it needs the permission to waive inspections.")
	errNotReassigner = refuse(403, "NOT_THE_INSPECTOR", "This visit is another inspector's. Giving it to somebody else needs the permission to waive inspections.")
	errTakeReason    = refuse(400, "REASON_REQUIRED", "Say why another inspector's visit is reassigned, in at least 10 characters")
	errReasons       = refuse(400, "REASON_REQUIRED", "At least one failure reason is required")
)

func stateErr(err error) error {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, state.ErrOutletNotFound):
		return errOutlet
	case errors.As(err, &pg) && pg.ConstraintName == "OutletInspection_outletId_active_key":
		return errActive
	}
	return err
}

func tm(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ─── Reading ─────────────────────────────────────────────────────────────────

// Row is an inspection as the ERP reads it.
type Row struct {
	ID               string            `json:"id"`
	OutletID         string            `json:"outletId"`
	Status           string            `json:"status"`
	ScheduledFor     *httpx.Time       `json:"scheduledFor"`
	InspectorAdminID *string           `json:"inspectorAdminId"`
	InspectorName    *string           `json:"inspectorName"`
	ScheduledByName  *string           `json:"scheduledByName"`
	DecidedByName    *string           `json:"decidedByName"`
	StartedAt        *httpx.Time       `json:"startedAt"`
	CompletedAt      *httpx.Time       `json:"completedAt"`
	ValidUntil       *httpx.Time       `json:"validUntil"`
	Findings         *string           `json:"findings"`
	FailureReasons   []string          `json:"failureReasons"`
	WaiveReason      *string           `json:"waiveReason"`
	Notes            *string           `json:"notes"`
	RemediationDueAt *httpx.Time       `json:"remediationDueAt"`
	PreviousID       *string           `json:"previousInspectionId"`
	PhotoCount       int               `json:"photoCount"`
	CreatedAt        httpx.Time        `json:"createdAt"`
	Outlet           map[string]any    `json:"outlet"`
	Merchant         map[string]any    `json:"merchant"`
	City             map[string]string `json:"city"`
	Capabilities     map[string]bool   `json:"capabilities"`
}

func capabilities(a ports.Admin, i visit) map[string]bool {
	st, may := string(i.Status), a.Perms.Has(iam.PermMerchantsOutletsInspect)
	mine := i.InspectorAdminId.String == a.ID
	over := !anothers(a, i.InspectorAdminId) || a.Perms.Has(iam.PermMerchantsInspectionsWaive)
	return map[string]bool{
		"canStart":           may && st == scheduled && (mine || !i.InspectorAdminId.Valid),
		"canReassign":        may && st == scheduled,
		"canChangeInspector": may && st == scheduled && over,
		"canRecord":          may && st == inProgress && mine,
		"canCancel":          may && (st == scheduled || st == inProgress) && over,
		"othersVisit":        anothers(a, i.InspectorAdminId),
	}
}

// anothers reports whether a visit is assigned to an inspector other than a.
func anothers(a ports.Admin, inspector pgtype.Text) bool {
	return inspector.Valid && inspector.String != a.ID
}

// overrides: a visit of one's own, or nobody's, is dealt with freely. Another
// inspector's takes the permission that can already end it by waiving the
// inspection, and a reason.
func overrides(a ports.Admin, inspector pgtype.Text, reason string, forbidden, unexplained error) error {
	switch {
	case !anothers(a, inspector):
		return nil
	case !a.Perms.Has(iam.PermMerchantsInspectionsWaive):
		return forbidden
	case len([]rune(reason)) < 10:
		return unexplained
	}
	return nil
}

func mayCancel(a ports.Admin, inspector pgtype.Text, reason string) error {
	return overrides(a, inspector, reason, errNotCanceller, errCancelReason)
}

// mayReassign: taking a visit from its inspector is as good as cancelling it on
// them, whoever gets it. Moving its date leaves it theirs.
func mayReassign(a ports.Admin, inspector pgtype.Text, to, reason string) error {
	if inspector.String == to {
		return nil
	}
	return overrides(a, inspector, reason, errNotReassigner, errTakeReason)
}

func (h *Handlers) rows(ctx context.Context, a ports.Admin, is []visit) ([]Row, error) {
	var ids []string
	for _, i := range is {
		for _, id := range []string{i.InspectorAdminId.String, i.ScheduledByAdminId.String, i.DecidedByAdminId.String} {
			if id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	names, err := h.Admins.AdminNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Row, len(is))
	for n, i := range is {
		reasons := i.FailureReasons
		if reasons == nil {
			reasons = []string{}
		}
		out[n] = Row{ID: i.ID, OutletID: i.OutletId, Status: string(i.Status), ScheduledFor: tm(i.ScheduledFor), InspectorAdminID: store.Ptr(i.InspectorAdminId),
			InspectorName: orNil(names[i.InspectorAdminId.String]), ScheduledByName: orNil(names[i.ScheduledByAdminId.String]), DecidedByName: orNil(names[i.DecidedByAdminId.String]),
			StartedAt: tm(i.StartedAt), CompletedAt: tm(i.CompletedAt), ValidUntil: tm(i.ValidUntil), Findings: store.Ptr(i.Findings), FailureReasons: reasons,
			WaiveReason: store.Ptr(i.WaiveReason), Notes: store.Ptr(i.Notes), RemediationDueAt: tm(i.RemediationDueAt), PreviousID: store.Ptr(i.PreviousInspectionId),
			PhotoCount: int(i.Evidence), CreatedAt: httpx.Time(i.CreatedAt.Time),
			Outlet:   map[string]any{"id": i.OutletId, "name": i.OutletName, "merchantId": i.MerchantId, "addressLine1": i.AddressLine1},
			Merchant: map[string]any{"id": i.MerchantId, "legalBusinessName": i.LegalBusinessName, "countryId": i.CountryId},
			City:     map[string]string{"name": i.CityName}, Capabilities: capabilities(a, i)}
	}
	return out, nil
}

// visit is an inspection with whose outlet it is.
type visit struct {
	sqlc.InspectionByIDRow
	OutletName, AddressLine1, CityName, MerchantId, LegalBusinessName, CountryId string //nolint:revive // as the columns beside them
}

// scope is what a list may show: looked up once, for its counts and its page.
type scope struct {
	outlets map[string]ports.Outlet
	cities  map[string]string
	columns directory.Columns
}

func (h *Handlers) scope(ctx context.Context, db store.DB, p sqlc.InspectedOutletsParams, merchantID string, countries []string) (scope, error) {
	ids, err := sqlc.New(db).InspectedOutlets(ctx, p)
	if err != nil {
		return scope{}, err
	}
	return h.scopeOf(ctx, db, ports.Lookup{OutletIDs: ids, MerchantID: merchantID, CountryIDs: countries})
}

func (h *Handlers) scopeOf(ctx context.Context, db store.DB, q ports.Lookup) (scope, error) {
	b, err := directory.Open(ctx, db, h.State.Merchants, h.State.Countries, q)
	if err != nil {
		return scope{}, err
	}
	var cities []string
	for _, o := range b.Outlets {
		if !slices.Contains(cities, o.CityID) {
			cities = append(cities, o.CityID)
		}
	}
	names, err := h.State.Countries.CityNames(ctx, db, cities)
	return scope{outlets: b.Outlets, cities: names, columns: b.Columns()}, err
}

func (s scope) visit(i sqlc.InspectionByIDRow) visit {
	o := s.outlets[i.OutletId]
	return visit{InspectionByIDRow: i, OutletName: o.Name, AddressLine1: o.Address, CityName: s.cities[o.CityID], MerchantId: o.Merchant.ID,
		LegalBusinessName: o.Merchant.Name, CountryId: o.Merchant.CountryID}
}

func (h *Handlers) page(ctx context.Context, s scope, p sqlc.InspectionsParams) ([]visit, error) {
	p.OutletIds, p.OutletNames, p.MerchantNames = s.columns.OutletIDs, s.columns.OutletNames, s.columns.OutletMerchantNames
	rs, err := h.Store.Q.Inspections(ctx, p)
	out := make([]visit, len(rs))
	for i, r := range rs {
		out[i] = s.visit(sqlc.InspectionByIDRow(r))
	}
	return out, err
}

// visit reads an inspection with its outlet; pgx.ErrNoRows when there is none.
func (h *Handlers) visit(ctx context.Context, db store.DB, id string) (visit, error) {
	i, err := sqlc.New(db).InspectionByID(ctx, id)
	if err != nil {
		return visit{}, err
	}
	s, err := h.scopeOf(ctx, db, ports.Lookup{OutletIDs: []string{i.OutletId}})
	return s.visit(i), err
}

// List: GET …/outlet-inspections?status&country&merchant&search&mine.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, a, q := r.Context(), ports.AdminOf(r), r.URL.Query()
	page, size := requirements.Paging(r, 20)
	p := sqlc.InspectionsParams{Status: store.Text(q.Get("status")), Search: store.Text(strings.TrimSpace(q.Get("search"))),
		RowLimit: int32(size), RowOffset: int32((page - 1) * size)} //nolint:gosec // bounded by Paging
	if q.Get("mine") == "true" {
		p.InspectorID = store.Text(a.ID)
	}
	countryID := ""
	if slug := q.Get("country"); slug != "" {
		id, err := h.State.Countries.CountryIDBySlug(ctx, h.Store.DB(), slug)
		if errors.Is(err, ports.ErrCountryNotFound) || err == nil && !a.Covers(id) {
			return refuse(404, "NOT_FOUND", "Country not found")
		}
		if err != nil {
			return err
		}
		countryID = id
	}
	in, err := h.scope(ctx, h.Store.DB(), sqlc.InspectedOutletsParams{InspectorID: p.InspectorID}, q.Get("merchant"), directory.Within(a.Countries(), countryID))
	if err != nil {
		return err
	}
	n, err := h.Store.Q.InspectionCounts(ctx, sqlc.InspectionCountsParams{Status: p.Status, OutletIds: in.columns.OutletIDs, OutletNames: in.columns.OutletNames,
		MerchantNames: in.columns.OutletMerchantNames, InspectorID: p.InspectorID, Search: p.Search})
	if err != nil {
		return err
	}
	is, err := h.page(ctx, in, p)
	if err != nil {
		return err
	}
	out, err := h.rows(ctx, a, is)
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Inspections fetched", map[string]any{"inspections": out, "counts": map[string]any{"scheduled": n.Scheduled, "inProgress": n.InProgress, "failed": n.Failed},
		"total": n.Matching, "page": page, "pageSize": size, "totalPages": max(1, (int(n.Matching)+size-1)/size)})
}

func (h *Handlers) outlet(ctx context.Context, a ports.Admin, id string) (ports.Outlet, *time.Location, error) {
	o, err := h.State.Merchants.Outlet(ctx, h.Store.DB(), id)
	if errors.Is(err, ports.ErrOutletNotFound) || err == nil && !a.Covers(o.Merchant.CountryID) {
		return o, nil, errOutlet
	}
	if err != nil {
		return o, nil, err
	}
	zone, err := h.State.Zone(ctx, h.Store.DB(), o.Merchant.CountryID)
	return o, zone, err
}

func (h *Handlers) find(ctx context.Context, a ports.Admin, id string) (visit, error) {
	i, err := h.visit(ctx, h.Store.DB(), id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !a.Covers(i.CountryId) {
		return i, errInspection
	}
	return i, err
}

// OfOutlet: GET …/outlets/{outletId}/inspections, newest first.
func (h *Handlers) OfOutlet(w http.ResponseWriter, r *http.Request) error {
	a := ports.AdminOf(r)
	o, _, err := h.outlet(r.Context(), a, r.PathValue("outletId"))
	if err != nil {
		return err
	}
	in, err := h.scopeOf(r.Context(), h.Store.DB(), ports.Lookup{OutletIDs: []string{o.ID}})
	if err != nil {
		return err
	}
	is, err := h.page(r.Context(), in, sqlc.InspectionsParams{RowLimit: 100})
	if err != nil {
		return err
	}
	out, err := h.rows(r.Context(), a, is)
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Outlet inspections fetched", out)
}

type photo struct {
	ID         string     `json:"id"`
	MimeType   *string    `json:"mimeType"`
	FileSize   *int       `json:"fileSize"`
	SHA256     *string    `json:"contentSha256"`
	Sealed     bool       `json:"sealed"`
	UploadedAt httpx.Time `json:"uploadedAt"`
}

// Get: GET …/outlet-inspections/{inspectionId}. The photos are opened one by
// one (Photo), each opening recorded.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	a := ports.AdminOf(r)
	i, err := h.find(r.Context(), a, r.PathValue("inspectionId"))
	if err != nil {
		return err
	}
	return h.respond(w, r, a, i.ID, 200, "Inspection fetched")
}

func (h *Handlers) respond(w http.ResponseWriter, r *http.Request, a ports.Admin, id string, status int, msg string) error {
	ctx := r.Context()
	i, err := h.find(ctx, a, id)
	if err != nil {
		return err
	}
	rows, err := h.rows(ctx, a, []visit{i})
	if err != nil {
		return err
	}
	es, err := h.Store.Q.InspectionEvidence(ctx, i.ID)
	if err != nil {
		return err
	}
	photos := make([]photo, len(es))
	for n, e := range es {
		photos[n] = photo{ID: e.ID, MimeType: store.Ptr(e.MimeType), SHA256: store.Ptr(e.ContentSha256), Sealed: e.SealedAt.Valid, UploadedAt: httpx.Time(e.UploadedAt.Time)}
		if e.FileSize.Valid {
			v := int(e.FileSize.Int32)
			photos[n].FileSize = &v
		}
	}
	checklist := json.RawMessage("null")
	if len(i.Checklist) > 0 {
		checklist = i.Checklist
	}
	return httpx.Success(w, status, msg, struct {
		Row
		Photos    []photo         `json:"photos"`
		Checklist json.RawMessage `json:"checklist"`
	}{rows[0], photos, checklist})
}

// Photo: GET …/outlet-inspections/{inspectionId}/photos/{photoId}/signed-url.
func (h *Handlers) Photo(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), ports.AdminOf(r)
	i, err := h.find(ctx, a, r.PathValue("inspectionId"))
	if err != nil {
		return err
	}
	es, err := h.Store.Q.InspectionEvidence(ctx, i.ID)
	if err != nil {
		return err
	}
	n := slices.IndexFunc(es, func(e sqlc.InspectionEvidenceRow) bool { return e.ID == r.PathValue("photoId") })
	if n < 0 {
		return errEvidence
	}
	l, err := h.Files.Open(ctx, h.Store, a.By(), evidence.Subject{Entity: "InspectionEvidence", ID: es[n].ID, Key: es[n].StorageKey, MimeType: store.Ptr(es[n].MimeType), Version: 1,
		SHA256: store.Ptr(es[n].ContentSha256), Owner: map[string]any{"inspectionId": i.ID, "outletId": i.OutletId, "merchantId": i.MerchantId}}, h.now())
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Photo link issued", l)
}

// Inspectors: GET …/outlets/{outletId}/inspections/inspectors: who may be
// sent.
func (h *Handlers) Inspectors(w http.ResponseWriter, r *http.Request) error {
	o, _, err := h.outlet(r.Context(), ports.AdminOf(r), r.PathValue("outletId"))
	if err != nil {
		return err
	}
	all, err := h.Admins.AdminsHolding(r.Context(), iam.PermMerchantsOutletsInspect, o.Merchant.CountryID)
	if err != nil {
		return err
	}
	if all == nil {
		all = []iam.AdminRef{}
	}
	return httpx.Success(w, 200, "Inspectors fetched", all)
}

// Mine: GET /api/merchant/v1/outlets/{id}/inspections: what a merchant may
// know of its outlet's inspections. Who inspects, their notes and why one was
// waived are DailyBread's own.
func (h *Handlers) Mine(w http.ResponseWriter, r *http.Request) error {
	m, err := iam.ActingMerchant(r)
	if err != nil {
		return err
	}
	ctx, now, id := r.Context(), h.now(), r.PathValue("id")
	if !m.Outlets.Covers(id) {
		return errOutlet
	}
	o, err := h.State.Merchants.Outlet(ctx, h.Store.DB(), id)
	if errors.Is(err, ports.ErrOutletNotFound) || err == nil && o.Merchant.ID != m.MerchantID {
		return errOutlet
	}
	if err != nil {
		return err
	}
	c, err := h.State.Countries.Country(ctx, h.Store.DB(), o.Merchant.CountryID)
	if err != nil {
		return err
	}
	verdict, err := state.Inspected(ctx, h.Store.Q, o.ID, c.InspectionPolicy, now)
	if err != nil {
		return err
	}
	in, err := h.scopeOf(ctx, h.Store.DB(), ports.Lookup{OutletIDs: []string{o.ID}})
	if err != nil {
		return err
	}
	is, err := h.page(ctx, in, sqlc.InspectionsParams{RowLimit: 50})
	if err != nil {
		return err
	}
	out := make([]map[string]any, len(is))
	for n, i := range is {
		reasons := i.FailureReasons
		if reasons == nil {
			reasons = []string{}
		}
		out[n] = map[string]any{"id": i.ID, "status": string(i.Status), "scheduledFor": tm(i.ScheduledFor), "startedAt": tm(i.StartedAt), "completedAt": tm(i.CompletedAt),
			"validUntil": tm(i.ValidUntil), "findings": store.Ptr(i.Findings), "failureReasons": reasons, "remediationDueAt": tm(i.RemediationDueAt), "createdAt": httpx.Time(i.CreatedAt.Time)}
	}
	return httpx.Success(w, 200, "Inspections fetched", map[string]any{"required": c.InspectionPolicy != "NONE", "policy": c.InspectionPolicy, "valid": verdict.Valid, "inspections": out})
}

// ─── Scheduling ──────────────────────────────────────────────────────────────

func (h *Handlers) inspector(ctx context.Context, id, countryID string) error {
	_, st, err := h.Admins.AdminStandingFor(ctx, id, iam.PermMerchantsOutletsInspect, countryID)
	if err != nil {
		return err
	}
	switch st {
	case iam.AdminEligible:
		return nil
	case iam.AdminNotFound:
		return refuse(404, "TARGET_NOT_FOUND", "Inspector not found")
	case iam.AdminInactive:
		return refuse(400, "TARGET_INACTIVE", "The inspector is not an active admin")
	case iam.AdminUnavailable:
		return refuse(400, "TARGET_UNAVAILABLE", "The inspector is unavailable")
	case iam.AdminOutOfScope:
		return refuse(400, "TARGET_OUT_OF_SCOPE", "The inspector does not cover this outlet's country")
	}
	return refuse(400, "TARGET_NOT_CAPABLE", "The inspector may not carry out inspections")
}

// moment reads a date or a time. A date is the whole day in the outlet's
// country: its start, or (end) its last instant.
func moment(s string, z *time.Location, end bool) (*time.Time, bool) {
	if s == "" {
		return nil, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		t = t.UTC()
		return &t, true
	}
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return nil, false
	}
	t := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, z).UTC()
	if end {
		t = rules.EndOfExpiry(d, z).Add(-time.Millisecond).UTC()
	}
	return &t, true
}

func field(name, msg string) error {
	return httpx.Validation(httpx.FieldError{Field: name, Message: msg})
}

type scheduleBody struct {
	ScheduledFor     string `json:"scheduledFor"`
	InspectorAdminID string `json:"inspectorAdminId"`
	Notes            string `json:"notes"`
	// Reason is why another inspector's visit is given to somebody else.
	Reason string `json:"reason"`
}

// Validate implements httpx.Validator.
func (b *scheduleBody) Validate() []httpx.FieldError {
	b.ScheduledFor, b.InspectorAdminID, b.Notes = strings.TrimSpace(b.ScheduledFor), strings.TrimSpace(b.InspectorAdminID), strings.TrimSpace(b.Notes)
	var errs []httpx.FieldError
	if len(b.Notes) > 2000 {
		errs = append(errs, httpx.FieldError{Field: "notes", Message: "is too long"})
	}
	if b.Reason = strings.TrimSpace(b.Reason); len(b.Reason) > 2000 {
		errs = append(errs, httpx.FieldError{Field: "reason", Message: "is too long"})
	}
	return errs
}

func (b *scheduleBody) when(zone *time.Location, now time.Time) (*time.Time, error) {
	t, ok := moment(b.ScheduledFor, zone, false)
	if !ok {
		return nil, field("scheduledFor", "must be a date or a time")
	}
	// Today counts, whatever the hour.
	if t != nil && t.Before(now.Add(-24*time.Hour)) {
		return nil, field("scheduledFor", "must not be in the past")
	}
	return t, nil
}

func (h *Handlers) tell(ctx context.Context, tx *store.Tx, typ, outletID, outletName, merchantID, inspectionID, title, msg string, now time.Time) error {
	return notices.Send(ctx, tx, notices.Notice{Type: typ, MerchantID: merchantID, OutletID: outletID, Title: title, Message: msg, Path: "/outlets/" + outletID,
		Metadata: map[string]any{"inspectionId": inspectionID, "outletName": outletName}}, now)
}

func on(t *time.Time, z *time.Location) string {
	if t == nil {
		return ""
	}
	return t.In(z).Format("2 January 2006")
}

// Schedule: POST …/outlets/{outletId}/inspections. After a failed inspection
// it is the follow-up, and says so.
func (h *Handlers) Schedule(w http.ResponseWriter, r *http.Request) error {
	var b scheduleBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	o, zone, err := h.outlet(ctx, a, r.PathValue("outletId"))
	if err != nil {
		return err
	}
	at, err := b.when(zone, now)
	if err != nil {
		return err
	}
	if b.InspectorAdminID != "" {
		if err := h.inspector(ctx, b.InspectorAdminID, o.Merchant.CountryID); err != nil {
			return err
		}
	}
	id := ""
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		o, err := h.State.Merchants.SettleOutlet(ctx, tx.Tx, o.ID)
		if err != nil {
			return err
		}
		if o.Status == "DECOMMISSIONED" {
			return errClosed
		}
		if _, err := tx.Q.ActiveInspection(ctx, o.ID); err == nil {
			return errActive
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		prev := ""
		last, err := tx.Q.LatestOutcome(ctx, o.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if last.Status == failed {
			prev = last.ID
		}
		if id, err = tx.Q.InsertInspection(ctx, sqlc.InsertInspectionParams{OutletID: o.ID, Status: scheduled, ScheduledFor: store.TSPtr(at), ScheduledBy: store.Text(a.ID),
			InspectorID: store.Text(b.InspectorAdminID), Notes: store.Text(b.Notes), PreviousID: store.Text(prev), Now: store.TS(now)}); err != nil {
			return err
		}
		msg := "An inspection of " + o.Name + " has been scheduled"
		if at != nil {
			msg += " for " + on(at, zone)
		}
		if err := h.tell(ctx, tx, "OUTLET_INSPECTION_SCHEDULED", o.ID, o.Name, o.Merchant.ID, id, "Inspection booked for "+o.Name,
			msg+". Please make sure the premises are ready and someone is there to receive the inspector.", now); err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "outlet_inspection.scheduled", entity, id, map[string]any{"after": map[string]any{"outletId": o.ID, "status": scheduled, "scheduledFor": at,
			"inspectorAdminId": orNil(b.InspectorAdminID), "previousInspectionId": orNil(prev)}}, nil, now)
	})
	if err != nil {
		return stateErr(err)
	}
	return h.respond(w, r, a, id, 201, "Inspection scheduled")
}

// change locks an inspection and runs fn with what it is then.
func (h *Handlers) change(ctx context.Context, id string, fn func(tx *store.Tx, i visit) error) error {
	return stateErr(h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.LockInspection(ctx, id); err != nil {
			return err
		}
		i, err := h.visit(ctx, tx.Tx, id)
		if err != nil {
			return err
		}
		return fn(tx, i)
	}))
}

func one(n int64, err error) error {
	if err == nil && n != 1 {
		return errTransition
	}
	return err
}

// Reassign: PATCH …/outlet-inspections/{inspectionId} {inspectorAdminId,
// scheduledFor, reason}, before the visit starts.
func (h *Handlers) Reassign(w http.ResponseWriter, r *http.Request) error {
	var b scheduleBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	seen, err := h.find(ctx, a, r.PathValue("inspectionId"))
	if err != nil {
		return err
	}
	if b.InspectorAdminID == "" {
		return field("inspectorAdminId", "is required")
	}
	if err := h.inspector(ctx, b.InspectorAdminID, seen.CountryId); err != nil {
		return err
	}
	o, zone, err := h.outlet(ctx, a, seen.OutletId)
	if err != nil {
		return err
	}
	at, err := b.when(zone, now)
	if err != nil {
		return err
	}
	err = h.change(ctx, seen.ID, func(tx *store.Tx, i visit) error {
		if err := mayReassign(a, i.InspectorAdminId, b.InspectorAdminID, b.Reason); err != nil {
			return err
		}
		when := i.ScheduledFor
		if at != nil {
			when = store.TS(*at)
		}
		if err := one(tx.Q.ReassignInspection(ctx, sqlc.ReassignInspectionParams{ID: i.ID, InspectorID: b.InspectorAdminID, ScheduledFor: when, Now: store.TS(now)})); err != nil {
			return err
		}
		if at != nil && (!i.ScheduledFor.Valid || !i.ScheduledFor.Time.Equal(*at)) {
			if err := h.tell(ctx, tx, "OUTLET_INSPECTION_SCHEDULED", o.ID, o.Name, o.Merchant.ID, i.ID, "Inspection of "+o.Name+" moved",
				"The inspection of "+o.Name+" is now on "+on(at, zone)+".", now); err != nil {
				return err
			}
		}
		return tx.Audit(ctx, a.By(), "outlet_inspection.reassigned", entity, i.ID, map[string]any{
			"before": map[string]any{"inspectorAdminId": store.Ptr(i.InspectorAdminId), "scheduledFor": store.Time(i.ScheduledFor)},
			"after":  map[string]any{"inspectorAdminId": b.InspectorAdminID, "scheduledFor": store.Time(when)}},
			map[string]any{"outletId": i.OutletId, "reason": orNil(b.Reason), "overrodeInspector": anothers(a, i.InspectorAdminId) && i.InspectorAdminId.String != b.InspectorAdminID}, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, a, seen.ID, 200, "Inspection updated")
}

// ─── Carrying it out ─────────────────────────────────────────────────────────

// Start: POST …/{inspectionId}/start. Whoever starts an unassigned one is its
// inspector.
func (h *Handlers) Start(w http.ResponseWriter, r *http.Request) error {
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	seen, err := h.find(ctx, a, r.PathValue("inspectionId"))
	if err != nil {
		return err
	}
	err = h.change(ctx, seen.ID, func(tx *store.Tx, i visit) error {
		if string(i.Status) != scheduled {
			return errTransition
		}
		if i.InspectorAdminId.Valid && i.InspectorAdminId.String != a.ID {
			return errNotInspector
		}
		if err := one(tx.Q.StartInspection(ctx, sqlc.StartInspectionParams{ID: i.ID, InspectorID: a.ID, Now: store.TS(now)})); err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "outlet_inspection.started", entity, i.ID, map[string]any{"before": map[string]any{"status": scheduled}, "after": map[string]any{"status": inProgress,
			"inspectorAdminId": a.ID}}, nil, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, a, seen.ID, 200, "Inspection started")
}

// underWay refuses unless the admin is carrying out the inspection.
func underWay(a ports.Admin, i visit) error {
	if string(i.Status) != inProgress {
		return errTransition
	}
	if i.InspectorAdminId.String != a.ID {
		return errNotInspector
	}
	return nil
}

type recordBody struct {
	Outcome          string          `json:"outcome"`
	Checklist        json.RawMessage `json:"checklist"`
	Findings         string          `json:"findings"`
	FailureReasons   []string        `json:"failureReasons"`
	ValidUntil       string          `json:"validUntil"`
	RemediationDueAt string          `json:"remediationDueAt"`
	Notes            string          `json:"notes"`
}

// Validate implements httpx.Validator.
func (b *recordBody) Validate() []httpx.FieldError {
	var bad []httpx.FieldError
	b.Findings, b.Notes = strings.TrimSpace(b.Findings), strings.TrimSpace(b.Notes)
	rs := []string{}
	for _, s := range b.FailureReasons {
		if s = strings.TrimSpace(s); s != "" {
			rs = append(rs, s)
		}
	}
	b.FailureReasons = rs
	if len(b.Findings) > 5000 {
		bad = append(bad, httpx.FieldError{Field: "findings", Message: "is too long"})
	}
	if len(b.Notes) > 2000 {
		bad = append(bad, httpx.FieldError{Field: "notes", Message: "is too long"})
	}
	if len(rs) > 20 {
		bad = append(bad, httpx.FieldError{Field: "failureReasons", Message: "at most 20"})
	}
	if len(b.Checklist) > 32<<10 {
		bad = append(bad, httpx.FieldError{Field: "checklist", Message: "is too large"})
	}
	return bad
}

// Record: POST …/{inspectionId}/record: the outcome, final from here on.
func (h *Handlers) Record(w http.ResponseWriter, r *http.Request) error {
	var b recordBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	to := map[string]string{"PASS": passed, "FAIL": failed}[b.Outcome]
	if to == "" {
		return errOutcome
	}
	if to == failed && len(b.FailureReasons) == 0 {
		return errReasons
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	seen, err := h.find(ctx, a, r.PathValue("inspectionId"))
	if err != nil {
		return err
	}
	o, zone, err := h.outlet(ctx, a, seen.OutletId)
	if err != nil {
		return err
	}
	var until, due *time.Time
	var ok bool
	if to == passed {
		b.FailureReasons = []string{}
		if until, ok = moment(b.ValidUntil, zone, true); !ok || until != nil && !until.After(now) {
			return field("validUntil", "must be a date in the future")
		}
	} else if due, ok = moment(b.RemediationDueAt, zone, true); !ok || due != nil && !due.After(now) {
		return field("remediationDueAt", "must be a date in the future")
	}
	if string(b.Checklist) == "null" {
		b.Checklist = nil
	}
	err = h.change(ctx, seen.ID, func(tx *store.Tx, i visit) error {
		if err := underWay(a, i); err != nil {
			return err
		}
		if err := one(tx.Q.CompleteInspection(ctx, sqlc.CompleteInspectionParams{ID: i.ID, Status: to, ValidUntil: store.TSPtr(until), Findings: store.Text(b.Findings), FailureReasons: b.FailureReasons,
			Checklist: b.Checklist, Notes: store.Text(b.Notes), RemediationDueAt: store.TSPtr(due), AdminID: a.ID, Now: store.TS(now)})); err != nil {
			return err
		}
		typ, title, msg := "OUTLET_INSPECTION_PASSED", o.Name+" passed its inspection", o.Name+" passed its premises inspection."
		if until != nil {
			msg += " It is valid until " + on(until, zone) + ", after which a new inspection is needed."
		}
		if to == failed {
			typ, title = "OUTLET_INSPECTION_FAILED", "Action needed: "+o.Name+" did not pass its inspection"
			msg = o.Name + " did not pass its premises inspection. Reasons: " + strings.Join(b.FailureReasons, "; ") + "."
			if due != nil {
				msg += " Put them right by " + on(due, zone) + "."
			}
			msg += " We will arrange a follow-up inspection."
		}
		if err := h.tell(ctx, tx, typ, o.ID, o.Name, o.Merchant.ID, i.ID, title, msg, now); err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "outlet_inspection."+strings.ToLower(to), entity, i.ID, map[string]any{"before": map[string]any{"status": inProgress}, "after": map[string]any{"status": to,
			"validUntil": until, "remediationDueAt": due}}, map[string]any{"outletId": o.ID, "failureReasons": b.FailureReasons, "photos": i.Evidence}, now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, a, seen.ID, 200, "Inspection outcome recorded")
}

type reasonBody struct {
	Reason     string `json:"reason"`
	ValidUntil string `json:"validUntil"`
}

// Validate implements httpx.Validator.
func (b *reasonBody) Validate() []httpx.FieldError {
	if b.Reason = strings.TrimSpace(b.Reason); len(b.Reason) > 2000 {
		return []httpx.FieldError{{Field: "reason", Message: "is too long"}}
	}
	return nil
}

func (h *Handlers) cancel(ctx context.Context, tx *store.Tx, a ports.Admin, i visit, reason string, now time.Time) error {
	if err := one(tx.Q.CancelInspection(ctx, sqlc.CancelInspectionParams{ID: i.ID, Notes: store.Text(reason), AdminID: a.ID, Now: store.TS(now)})); err != nil {
		return err
	}
	return tx.Audit(ctx, a.By(), "outlet_inspection.cancelled", entity, i.ID, map[string]any{"before": map[string]any{"status": string(i.Status)}, "after": map[string]any{"status": "CANCELLED"}},
		map[string]any{"outletId": i.OutletId, "reason": orNil(reason), "inspectorAdminId": store.Ptr(i.InspectorAdminId)}, now)
}

// Cancel: POST …/{inspectionId}/cancel {reason}.
func (h *Handlers) Cancel(w http.ResponseWriter, r *http.Request) error {
	var b reasonBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	seen, err := h.find(ctx, a, r.PathValue("inspectionId"))
	if err != nil {
		return err
	}
	err = h.change(ctx, seen.ID, func(tx *store.Tx, i visit) error {
		if err := mayCancel(a, i.InspectorAdminId, b.Reason); err != nil {
			return err
		}
		if err := h.cancel(ctx, tx, a, i, b.Reason, now); err != nil {
			return err
		}
		return h.tell(ctx, tx, "OUTLET_INSPECTION_CANCELLED", i.OutletId, i.OutletName, i.MerchantId, i.ID, "Inspection of "+i.OutletName+" cancelled",
			"The inspection of "+i.OutletName+" has been cancelled. We will let you know if a new date is set.", now)
	})
	if err != nil {
		return err
	}
	return h.respond(w, r, a, seen.ID, 200, "Inspection cancelled")
}

// Waive: POST …/outlets/{outletId}/inspections/waive {reason, validUntil}: an
// outcome of its own. A visit under way is cancelled, with what it had found
// so far kept.
func (h *Handlers) Waive(w http.ResponseWriter, r *http.Request) error {
	var b reasonBody
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	if len([]rune(b.Reason)) < 10 {
		return field("reason", "must be at least 10 characters")
	}
	o, zone, err := h.outlet(ctx, a, r.PathValue("outletId"))
	if err != nil {
		return err
	}
	until, ok := moment(b.ValidUntil, zone, true)
	if !ok || until != nil && !until.After(now) {
		return field("validUntil", "must be a date in the future")
	}
	id := ""
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		if err := h.State.Lock(ctx, tx.Tx, store.Outlet, o.ID); err != nil {
			return err
		}
		cur, err := tx.Q.ActiveInspection(ctx, o.ID)
		switch {
		case err == nil:
			if _, err := tx.Q.LockInspection(ctx, cur.ID); err != nil {
				return err
			}
			i, err := h.visit(ctx, tx.Tx, cur.ID)
			if err != nil {
				return err
			}
			if err := h.cancel(ctx, tx, a, i, "The inspection was waived", now); err != nil {
				return err
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if id, err = tx.Q.InsertInspection(ctx, sqlc.InsertInspectionParams{OutletID: o.ID, Status: waived, ScheduledBy: store.Text(a.ID), WaiveReason: store.Text(b.Reason), ValidUntil: store.TSPtr(until),
			CompletedAt: store.TS(now), DecidedBy: store.Text(a.ID), Now: store.TS(now)}); err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "outlet_inspection.waived", entity, id, map[string]any{"after": map[string]any{"status": waived, "outletId": o.ID, "validUntil": until}},
			map[string]any{"reason": b.Reason, "cancelledInspectionId": orNil(cur.ID)}, now)
	})
	if err != nil {
		return stateErr(err)
	}
	return h.respond(w, r, a, id, 200, "Inspection waived")
}

// ─── Photos ──────────────────────────────────────────────────────────────────

func owner(id string) string { return evidence.Owner("inspections", id) }

// Presign: POST …/{inspectionId}/photos/presign {fileType}.
func (h *Handlers) Presign(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		FileType string `json:"fileType"`
		FileSize int64  `json:"fileSize"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	a := ports.AdminOf(r)
	i, err := h.find(r.Context(), a, r.PathValue("inspectionId"))
	if err != nil {
		return err
	}
	if err := underWay(a, i); err != nil {
		return err
	}
	if i.Evidence >= maxPhotos {
		return errPhotoLimit
	}
	u, err := h.Files.Begin(r.Context(), owner(i.ID), b.FileType, b.FileSize, evidence.PhotoTypes)
	if err != nil {
		return err
	}
	return httpx.Success(w, 200, "Upload URL generated", u)
}

// Attach: POST …/{inspectionId}/photos {uploadId}: seals one photo.
func (h *Handlers) Attach(w http.ResponseWriter, r *http.Request) error {
	var b struct {
		UploadID string `json:"uploadId"`
	}
	if err := httpx.Decode(w, r, &b); err != nil {
		return err
	}
	ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
	seen, err := h.find(ctx, a, r.PathValue("inspectionId"))
	if err != nil {
		return err
	}
	if err := underWay(a, seen); err != nil {
		return err
	}
	s, err := h.Files.Seal(ctx, owner(seen.ID), b.UploadID, evidence.PhotoTypes)
	if err != nil {
		return err
	}
	err = h.change(ctx, seen.ID, func(tx *store.Tx, i visit) error {
		if err := underWay(a, i); err != nil {
			return err
		}
		if i.Evidence >= maxPhotos {
			return errPhotoLimit
		}
		id, err := tx.Q.InsertInspectionEvidence(ctx, sqlc.InsertInspectionEvidenceParams{InspectionID: i.ID, StorageKey: s.Key, MimeType: s.MimeType,
			FileSize: int32(s.Size), UploadID: s.UploadID, ContentSha256: s.SHA256, ContentEtag: s.ETag, AdminID: a.ID, Now: store.TS(now)}) //nolint:gosec // at most MaxBytes
		if err != nil {
			return err
		}
		return tx.Audit(ctx, a.By(), "outlet_inspection.photo_added", entity, i.ID, nil, map[string]any{"evidenceId": id, "outletId": i.OutletId, "contentSha256": s.SHA256, "fileSize": s.Size}, now)
	})
	if err != nil {
		h.Files.Drop(ctx, s, err)
		return evidence.Taken(err)
	}
	h.Files.Keep(ctx, s)
	return h.respond(w, r, a, seen.ID, 201, "Photo added")
}
