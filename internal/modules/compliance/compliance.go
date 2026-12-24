// Package compliance is the Compliance module (product ADR-0005, merchant PLAN
// Part 3): what documents a merchant, an outlet or an application must hold,
// the documents themselves and the decisions on them, what follows when one is
// missing or lapses, the cases and waivers around that, and outlet
// inspections. Merchant Management keeps the merchants, outlets, applications
// and suspension records; the two talk through interfaces wired in
// internal/app, and neither reads the other's tables beyond what
// docs/table-ownership.md records.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1).
package compliance

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/backfill"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/cases"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/documents"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/evidence"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/inspections"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/notices"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/requirements"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// ─── The contract ────────────────────────────────────────────────────────────

// Clearance statuses of an outlet (Outlet.clearanceStatus).
const (
	Cleared          = state.Cleared
	PendingDocuments = state.PendingDocuments
)

type (
	// ComplianceState is a merchant's or an outlet's compliance at an instant:
	// every requirement judged, what is enforced, and when time alone can next
	// change it. It is the one answer to "may this trade, as far as documents
	// go"; an outlet's includes its merchant's.
	ComplianceState = state.State
	// RequirementState is one requirement of it.
	RequirementState = state.Item
	// ClearanceVerdict is an outlet's clearance and the documents behind it.
	ClearanceVerdict = state.Verdict

	// DB is a caller's connection or transaction, Tx a caller's transaction.
	DB = store.DB
	Tx = store.PgTx
	// Kind says merchant or outlet.
	Kind = store.Kind
	// Actor is who caused a change.
	Actor = store.Actor

	// Application is an application as its owner describes it; Facts are what
	// its requirements depend on.
	Application = ports.Application
	Facts       = rules.Facts
	// ApplicationRequirement is one document type an application needs and
	// where it stands; ApplicationDocument the document answering it.
	ApplicationRequirement = applications.Requirement
	ApplicationDocument    = store.Document

	// What other modules answer (UseX).
	Applications  = ports.Applications
	Merchants     = ports.Merchants
	Countries     = ports.Countries
	MerchantFacts = ports.Merchant
	OutletFacts   = ports.Outlet
	Lookup        = ports.Lookup
	BusinessType  = ports.BusinessType
	Country       = ports.Country
	Suspensions   = ports.Suspensions
	Policies      = ports.Policies
	Admins        = ports.Admins
	Objects       = ports.Objects

	// BackfillReport is what Backfill did.
	BackfillReport = backfill.Report
)

// The kinds.
const (
	KindMerchant = store.Merchant
	KindOutlet   = store.Outlet
)

// Where an application's document stands (ApplicationRequirement.Standing).
const (
	StandingMissing  = rules.Missing
	StandingApproved = rules.Approved
)

var (
	// ErrOutletNotFound: no such outlet.
	ErrOutletNotFound = state.ErrOutletNotFound
	// ErrMerchantNotFound: no such merchant.
	ErrMerchantNotFound = state.ErrMerchantNotFound
	// ErrCountryNotFound: no such country.
	ErrCountryNotFound = ports.ErrCountryNotFound
)

// DocumentTypeCounts are one country's document types: all of them, and the
// active ones.
type DocumentTypeCounts struct{ Total, Active int }

// Deps are what the module needs from outside.
type Deps struct {
	// Outbox delivers the module's events after their commit; nil: the worker
	// does it.
	Outbox *outbox.Outbox
	// Mail sends merchants the emails of their notifications.
	Mail mail.Sender
	// MerchantAppURL is the merchant app's origin, for the links in them.
	MerchantAppURL string
}

// Module is Compliance as the app sees it.
type Module struct {
	store        *store.Store
	state        *state.Service
	files        *evidence.Files
	mailer       *notices.Mailer
	documents    *documents.Handlers
	requirements *requirements.Handlers
	cases        *cases.Handlers
	inspections  *inspections.Handlers
	policies     *Policies
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.TxDB, d Deps) *Module {
	mailer := &notices.Mailer{Merchants: ports.Unset{}, Mail: d.Mail, AppURL: d.MerchantAppURL}
	var out store.Dispatcher
	if d.Outbox != nil {
		events.Register(d.Outbox)
		d.Outbox.Handle(events.TopicMerchantNotice, mailer.Handle)
		out = d.Outbox
	}
	st := store.New(db, out)
	sv := &state.Service{Store: st, Merchants: ports.Unset{}, Countries: ports.Unset{}}
	files := &evidence.Files{Log: slog.Default()}
	return &Module{
		store: st, state: sv, files: files, mailer: mailer,
		documents:    &documents.Handlers{Store: st, State: sv, Files: files},
		requirements: &requirements.Handlers{Store: st, Merchants: ports.Unset{}, Countries: ports.Unset{}},
		cases:        &cases.Handlers{Store: st, State: sv},
		inspections:  &inspections.Handlers{Store: st, State: sv, Files: files},
	}
}

// UseApplications sets who answers about applications (Merchant Management).
func (m *Module) UseApplications(a Applications) { m.documents.Applications = a }

// UseMerchants sets who answers about merchants and outlets (Merchant
// Management).
func (m *Module) UseMerchants(a Merchants) {
	m.state.Merchants, m.requirements.Merchants, m.mailer.Merchants = a, a, a
}

// UseCountries sets who answers about countries and cities (Geography).
func (m *Module) UseCountries(c Countries) { m.state.Countries, m.requirements.Countries = c, c }

// UseSuspensions sets who keeps the suspension records (Merchant Management).
func (m *Module) UseSuspensions(s Suspensions) { m.state.Suspensions = s }

// UsePolicies sets the merchant app's gates (Merchant Management's roles). It
// must be called before RegisterRoutes: without them no merchant route exists.
func (m *Module) UsePolicies(p Policies) { m.policies = &p }

// UseAdmins sets the admin directory (IAM).
func (m *Module) UseAdmins(a Admins) {
	m.state.Admins, m.documents.Admins, m.requirements.Admins, m.cases.Admins, m.inspections.Admins = a, a, a, a, a
}

// UseObjectStore sets the private bucket; without it uploads answer 503.
func (m *Module) UseObjectStore(o Objects) { m.files.Objects = o }

// ─── What other modules ask ──────────────────────────────────────────────────

// MerchantState is a merchant's compliance now. It writes nothing.
func (m *Module) MerchantState(ctx context.Context, db DB, merchantID string, now time.Time) (*ComplianceState, error) {
	return m.state.Merchant(ctx, db, merchantID, now)
}

// OutletState is an outlet's compliance now, its merchant's included. It
// writes nothing: a caller activating the outlet asks in its own transaction.
func (m *Module) OutletState(ctx context.Context, db DB, outletID string, now time.Time) (*ComplianceState, error) {
	return m.state.Outlet(ctx, db, outletID, now)
}

// OutletClearance is the live verdict for an outlet now, from its documents
// (never the stored value), read on db: a caller in a transaction passes that.
// An error is never approval.
func (m *Module) OutletClearance(ctx context.Context, db DB, outletID string, now time.Time) (ClearanceVerdict, error) {
	s, err := m.state.Outlet(ctx, db, outletID, now)
	if err != nil {
		return ClearanceVerdict{}, err
	}
	return s.Verdict(), nil
}

// RecomputeOutletClearance settles the outlet: its stored clearance, cases,
// notices and suspension follow its documents.
func (m *Module) RecomputeOutletClearance(ctx context.Context, outletID string, now time.Time) (ClearanceVerdict, error) {
	s, err := m.state.Recompute(ctx, outletID, now)
	if err != nil {
		return ClearanceVerdict{}, err
	}
	return s.Verdict(), nil
}

// OutletInspectionValid reports whether the outlet's latest completed
// inspection passed or was waived, and has not lapsed; read on db.
func (*Module) OutletInspectionValid(ctx context.Context, db DB, outletID string, now time.Time) (bool, error) {
	return state.InspectionValid(ctx, db, outletID, now)
}

// ApplicationRequirements is what an application needs and where each document
// stands: once submitted, by the set frozen then.
func (m *Module) ApplicationRequirements(ctx context.Context, db DB, a Application, now time.Time) ([]ApplicationRequirement, error) {
	return applications.For(ctx, db, m.state, a, now)
}

// FreezeRequirements fixes what a submission is judged by, in the submission's
// transaction, and names the set.
func (m *Module) FreezeRequirements(ctx context.Context, tx Tx, a Application, merchantUserID string, now time.Time) (string, []ApplicationRequirement, error) {
	return applications.Freeze(ctx, tx, m.state, a, merchantUserID, now)
}

// ApplicationApproved hands an approved application's documents to the
// merchant or outlet it became and settles its compliance, in the approval's
// transaction. It never activates anything.
func (m *Module) ApplicationApproved(ctx context.Context, tx Tx, a Application, ownerID, adminID string, now time.Time) error {
	return applications.Approved(ctx, tx, m.state, a, ownerID, adminID, now)
}

// DiscardDraftDocuments deletes a never-submitted application's documents and
// returns their storage keys.
func (*Module) DiscardDraftDocuments(ctx context.Context, db DB, applicationID string) ([]string, error) {
	return applications.DiscardDraft(ctx, db, applicationID)
}

// ApplicationDocumentCounts is how many documents each application holds.
func (*Module) ApplicationDocumentCounts(ctx context.Context, db DB, applicationIDs []string) (map[string]int, error) {
	return applications.Counts(ctx, db, applicationIDs)
}

// DocumentTypeInCountry reports whether a document type is one of the country's.
func (*Module) DocumentTypeInCountry(ctx context.Context, db DB, documentTypeID, countryID string) (bool, error) {
	return applications.TypeInCountry(ctx, db, documentTypeID, countryID)
}

// DocumentTypeNames names document types, retired ones too.
func (*Module) DocumentTypeNames(ctx context.Context, db DB, ids []string) (map[string]string, error) {
	return applications.TypeNames(ctx, db, ids)
}

// DocumentTypeCounts counts each country's document types; a country with
// none is absent from the map.
func (m *Module) DocumentTypeCounts(ctx context.Context, countryIDs []string) (map[string]DocumentTypeCounts, error) {
	rows, err := m.store.Q.DocumentTypeConfigCounts(ctx, countryIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]DocumentTypeCounts, len(rows))
	for _, r := range rows {
		out[r.CountryId] = DocumentTypeCounts{Total: int(r.Total), Active: int(r.Active)}
	}
	return out, nil
}

// DocumentTypeCountForCity counts the document types with a rule of the city's
// own (Geography shows it in a city's snapshot).
func (m *Module) DocumentTypeCountForCity(ctx context.Context, cityID string) (int, error) {
	n, err := m.store.Q.RequirementCountForCity(ctx, store.Text(cityID))
	return int(n), err
}

// HasOpenComplianceIssues answers one of iam.MerchantNavFlags: a case in the
// countries that nobody has taken, or one escalated.
func (m *Module) HasOpenComplianceIssues(ctx context.Context, countryIDs []string) (bool, error) {
	if len(countryIDs) == 0 {
		return false, nil
	}
	ids, err := m.store.Q.OpenCaseMerchants(ctx)
	if err != nil || len(ids) == 0 {
		return false, err
	}
	live, _, err := m.state.Merchants.Lookup(ctx, m.store.DB(), ports.Lookup{MerchantIDs: ids, CountryIDs: countryIDs, Live: true})
	return len(live) > 0, err
}

// Backfill freezes the requirements of the applications already under way and
// hashes the files stored before files were hashed (cmd/compliancebackfill).
// Running it again changes nothing.
func (m *Module) Backfill(ctx context.Context, log *slog.Logger) (BackfillReport, error) {
	return backfill.Run(ctx, m.store, m.files, m.documents.Applications, func() time.Time { return time.Now().UTC() }, log)
}

// RunJobs runs the module's scheduled work until ctx ends: what time alone
// changes for every merchant and outlet, every five minutes, and the cases
// nobody has taken, every fifteen.
func (m *Module) RunJobs(ctx context.Context, log *slog.Logger) {
	go m.cases.Run(ctx, 15*time.Minute, log)
	m.state.Run(ctx, 5*time.Minute, log)
}

// ─── Routes ──────────────────────────────────────────────────────────────────

// Name implements app.Module.
func (*Module) Name() string { return "compliance" }

// RegisterRoutes implements app.Module.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	// The one internal route left: the Express reads that still show an
	// outlet's clearance, until Part 4 (never routed by the gateway).
	r.Internal.Handle("GET /internal/v1/compliance/outlets/{outletId}/clearance", auth.Required, m.state.ClearanceOf)
	m.merchantRoutes(r)
	m.adminRoutes(r)
}

func (m *Module) merchantRoutes(r httpx.Routes) {
	p, d := m.policies, m.documents
	if p == nil {
		return
	}
	const base = "/api/merchant/v1"
	h := r.Merchant.Handle

	// A merchant application's.
	h("GET "+base+"/documents/requirements", p.Applicant, d.Requirements)
	h("POST "+base+"/documents/presign", p.Applicant, d.Presign(documents.OwnApplication))
	h("POST "+base+"/documents/upsert", p.Applicant, d.Register(documents.OwnApplication))
	h("GET "+base+"/documents/{id}/preview", p.Applicant, d.Preview(documents.OwnApplication, "id"))
	h("DELETE "+base+"/documents/delete/{id}", p.Applicant, d.Remove(documents.OwnApplication, "id"))

	// An outlet application's.
	o := base + "/documents/outlet-applications/{applicationId}"
	h("POST "+o+"/presign", p.OutletApplications, d.Presign(documents.OwnOutletApplication))
	h("POST "+o+"/upsert", p.OutletApplications, d.Register(documents.OwnOutletApplication))
	h("GET "+o+"/{documentId}/preview", p.OutletApplications, d.Preview(documents.OwnOutletApplication, "documentId"))
	h("DELETE "+o+"/{documentId}", p.OutletApplications, d.Remove(documents.OwnOutletApplication, "documentId"))

	// A trading merchant's.
	a := base + "/account-documents"
	h("GET "+a+"/status", p.Documents, d.Status(documents.OwnMerchant))
	h("POST "+a+"/presign", p.Documents, d.Presign(documents.OwnMerchant))
	h("POST "+a+"/upsert", p.Documents, d.Register(documents.OwnMerchant))
	h("GET "+a+"/{documentId}/preview", p.Documents, d.Preview(documents.OwnMerchant, "documentId"))
	h("GET "+a+"/types/{documentTypeId}/versions", p.Documents, d.Versions(documents.OwnMerchant))

	// One of its outlets'.
	out, docs := base+"/outlets/{id}", p.OutletDocuments("id")
	h("GET "+out+"/documents/status", docs, d.Status(documents.OwnOutlet))
	h("POST "+out+"/documents/presign", docs, d.Presign(documents.OwnOutlet))
	h("POST "+out+"/documents/upsert", docs, d.Register(documents.OwnOutlet))
	h("GET "+out+"/documents/{documentId}/preview", docs, d.Preview(documents.OwnOutlet, "documentId"))
	h("GET "+out+"/documents/types/{documentTypeId}/versions", docs, d.Versions(documents.OwnOutlet))
	h("GET "+out+"/inspections", p.Outlets("id"), m.inspections.Mine)
}

// reading also requires the read permission: acting on a case shows it.
func reading(h httpx.HandlerFunc) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		if !ports.AdminOf(r).Perms.Has(iam.PermMerchantsComplianceRead) {
			return httpx.NewError(http.StatusForbidden, "FORBIDDEN", "You do not have permission to do this")
		}
		return h(w, r)
	}
}

func (m *Module) adminRoutes(r httpx.Routes) {
	const base = "/api/admin/v1"
	h := r.Admin.Handle

	// What is asked for. Taking away what the law requires also needs
	// settings:documents:legal_policy, which the handlers check.
	t := base + "/document-types"
	read, write := iam.Permission(iam.PermSettingsDocumentsRead), iam.Permission(iam.PermSettingsDocumentsWrite)
	h("GET "+t, read, m.requirements.List)
	h("GET "+t+"/requirements", read, m.requirements.Preview)
	h("GET "+t+"/{id}", read, m.requirements.Get)
	h("POST "+t, write, m.requirements.Create)
	h("PATCH "+t+"/{id}", write, m.requirements.Update)
	h("PATCH "+t+"/{id}/activate", write, m.requirements.Activate)
	h("PATCH "+t+"/{id}/deactivate", write, m.requirements.Deactivate)
	h("PATCH "+t+"/{id}/scope", write, m.requirements.SetScope)
	h("POST "+t+"/{id}/requirements", write, m.requirements.AddRule)
	h("PUT "+t+"/{id}/requirements/{ruleId}", write, m.requirements.EditRule)
	h("POST "+t+"/{id}/requirements/{ruleId}/end", write, m.requirements.EndRule)

	// The documents. An application's is opened and decided by who reads and
	// reviews the application; the handlers tell the two apart.
	ms := base + "/merchants"
	h("GET "+ms+"/documents", iam.AnyPermission(iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview), m.documents.Queue)
	h("GET "+ms+"/accounts/{id}/documents", iam.AnyPermission(iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview, iam.PermMerchantsComplianceRead), m.documents.OfMerchant)
	h("GET "+ms+"/outlets/{outletId}/documents", iam.AnyPermission(iam.PermMerchantsOutletsRead, iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview), m.documents.OfOutlet)
	for _, k := range []struct {
		kind                 Kind
		path                 string
		readApps, reviewApps iam.PermissionKey
		applications         string
	}{
		{KindMerchant, ms + "/documents/{documentId}", iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsReview, ms + "/applications/{id}"},
		{KindOutlet, ms + "/outlet-documents/{documentId}", iam.PermMerchantsOutletApplicationsRead, iam.PermMerchantsOutletApplicationsReview, ms + "/outlet-applications/{id}"},
	} {
		view := iam.AnyPermission(iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview, k.readApps, k.reviewApps)
		decide := iam.AnyPermission(iam.PermMerchantsDocumentsReview, k.reviewApps)
		h("GET "+k.path+"/signed-url", view, m.documents.SignedURL(k.kind, "documentId"))
		h("GET "+k.path+"/history", iam.AnyPermission(iam.PermMerchantsDocumentsView, iam.PermMerchantsDocumentsReview), m.documents.History(k.kind, "documentId"))
		h("POST "+k.path+"/approve", decide, m.documents.Decide(k.kind, "documentId", "VERIFIED"))
		h("POST "+k.path+"/reject", decide, m.documents.Decide(k.kind, "documentId", "SENT_BACK"))
		h("POST "+k.path+"/invalidate", iam.Permission(iam.PermMerchantsDocumentsReview), m.documents.Decide(k.kind, "documentId", "INVALIDATED"))
		h("GET "+k.applications+"/requirement-sets", iam.Permission(k.readApps), m.documents.RequirementSets(k.kind))
		h("POST "+k.applications+"/reevaluate-requirements", iam.Permission(iam.PermMerchantsApplicationsReevaluateRequirements), m.documents.Reevaluate(k.kind))
	}

	// Cases and waivers.
	c := ms + "/compliance"
	cr, manage := iam.Permission(iam.PermMerchantsComplianceRead), iam.Permission(iam.PermMerchantsComplianceManage)
	h("GET "+c+"/overview", cr, m.cases.Overview)
	h("GET "+c+"/export", cr, m.cases.Export)
	h("GET "+c+"/by-merchant", cr, m.cases.ByMerchant)
	h("GET "+c+"/merchant/{merchantId}", cr, m.cases.Merchant)
	h("GET "+c+"/cases/eligible-targets", cr, m.cases.Targets)
	h("GET "+c+"/cases/{id}/history", cr, m.cases.History)
	h("POST "+c+"/cases/claim", iam.Permission(iam.PermMerchantsComplianceClaim), reading(m.cases.Claim))
	h("POST "+c+"/merchant/{merchantId}/claim-all", iam.Permission(iam.PermMerchantsComplianceClaim), reading(m.cases.ClaimAll))
	h("POST "+c+"/cases/escalate", iam.Permission(iam.PermMerchantsComplianceEscalate), reading(m.cases.Escalate))
	h("POST "+c+"/cases/reassign", iam.Permission(iam.PermMerchantsComplianceReassign), reading(m.cases.Reassign))
	h("POST "+c+"/notify", manage, m.cases.Notify)
	h("POST "+c+"/waivers", manage, m.cases.Waive)
	h("POST "+c+"/waivers/{waiverId}/revoke", manage, m.cases.Revoke)

	// Inspections.
	i, outlet := ms+"/outlet-inspections", ms+"/outlets/{outletId}/inspections"
	or, inspect := iam.Permission(iam.PermMerchantsOutletsRead), iam.Permission(iam.PermMerchantsOutletsInspect)
	h("GET "+i, or, m.inspections.List)
	h("GET "+i+"/{inspectionId}", or, m.inspections.Get)
	h("GET "+i+"/{inspectionId}/photos/{photoId}/signed-url", or, m.inspections.Photo)
	h("PATCH "+i+"/{inspectionId}", inspect, m.inspections.Reassign)
	h("POST "+i+"/{inspectionId}/start", inspect, m.inspections.Start)
	h("POST "+i+"/{inspectionId}/record", inspect, m.inspections.Record)
	h("POST "+i+"/{inspectionId}/cancel", inspect, m.inspections.Cancel)
	h("POST "+i+"/{inspectionId}/photos/presign", inspect, m.inspections.Presign)
	h("POST "+i+"/{inspectionId}/photos", inspect, m.inspections.Attach)
	h("GET "+outlet, or, m.inspections.OfOutlet)
	h("GET "+outlet+"/inspectors", inspect, m.inspections.Inspectors)
	h("POST "+outlet, inspect, m.inspections.Schedule)
	h("POST "+outlet+"/waive", iam.Permission(iam.PermMerchantsInspectionsWaive), m.inspections.Waive)
}
