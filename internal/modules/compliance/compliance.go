// Package compliance is the Compliance module (product ADR-0005: document
// types and requirements, merchant and outlet documents, cases, waivers,
// inspections). In Go it holds, so far: how many document types each country
// has configured (for Geography's country list and launch checklist) and
// outlet clearance (merchant PLAN 1.8): the rule, the stored decision, the
// reconciliation job and the internal routes the Express document workflows
// call. Express still writes the document tables themselves (Part 3).
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/store.
package compliance

import (
	"context"
	"log/slog"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/clearance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// Clearance statuses of an outlet (Outlet.clearanceStatus).
const (
	Cleared          = clearance.Cleared
	PendingDocuments = clearance.PendingDocuments
)

// ClearanceVerdict is an outlet's clearance at an instant: the status and
// each in-force critical document's standing.
type ClearanceVerdict = clearance.Verdict

// DB is a caller's transaction: application documents move in the approval's own.
type DB = applications.DB

// ApplicationRequirement is one document type an application needs and where
// it stands; ApplicationDocument the document answering it.
type (
	ApplicationRequirement = applications.Requirement
	ApplicationDocument    = applications.Document
)

// ErrOutletNotFound: no such outlet.
var ErrOutletNotFound = clearance.ErrOutletNotFound

// Deps are what the module needs from outside.
type Deps struct {
	// Outbox delivers the module's events after their commit; nil: the worker
	// does it.
	Outbox *outbox.Outbox
}

// DocumentTypeCounts are one country's DocumentTypeConfig rows: all of them,
// and the ACTIVE ones.
type DocumentTypeCounts = store.Counts

// Module is Compliance as the app sees it.
type Module struct {
	store     *store.Store
	clearance *clearance.Service
	handlers  *clearance.Handlers
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db clearance.TxDB, d Deps) *Module {
	var out clearance.Dispatcher
	if d.Outbox != nil {
		events.Register(d.Outbox)
		out = d.Outbox
	}
	svc := &clearance.Service{DB: db, Out: out}
	return &Module{store: store.New(db), clearance: svc, handlers: &clearance.Handlers{Service: svc}}
}

// Name implements app.Module.
func (*Module) Name() string { return "compliance" }

// RegisterRoutes implements app.Module: the internal clearance routes, for
// the Express document workflows. The gateway never routes /internal.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	p := "/internal/v1/compliance/outlets/{outletId}/clearance"
	r.Internal.Handle("GET "+p, auth.Required, m.handlers.Get)
	r.Internal.Handle("POST "+p+"/recompute", auth.Required, m.handlers.Recompute)
	r.Internal.Handle("POST "+p+"/hold", auth.Required, m.handlers.Hold)
}

// OutletClearance is the live verdict for an outlet now, from its documents
// (never the stored value). It writes nothing; an error is never approval.
func (m *Module) OutletClearance(ctx context.Context, outletID string, now time.Time) (ClearanceVerdict, error) {
	return m.clearance.Check(ctx, outletID, now)
}

// RecomputeOutletClearance decides and stores the outlet's clearance.
func (m *Module) RecomputeOutletClearance(ctx context.Context, outletID string, now time.Time) (ClearanceVerdict, error) {
	return m.clearance.Recompute(ctx, outletID, now)
}

// OutletInspectionValid reports whether the outlet holds a passed or waived
// inspection that has not lapsed.
func (m *Module) OutletInspectionValid(ctx context.Context, outletID string, now time.Time) (bool, error) {
	return m.clearance.InspectionValid(ctx, outletID, now)
}

// MerchantApplicationRequirements is what a merchant application needs.
func (*Module) MerchantApplicationRequirements(ctx context.Context, db DB, applicationID, countryID, merchantTypeID string, now time.Time) ([]ApplicationRequirement, error) {
	return applications.ForMerchant(ctx, db, applicationID, countryID, merchantTypeID, now)
}

// OutletApplicationRequirements is what an outlet application needs in its
// city; outletID is a reassessment's outlet ("" for a new one).
func (*Module) OutletApplicationRequirements(ctx context.Context, db DB, applicationID, outletID, countryID, cityID, merchantTypeID string, now time.Time) ([]ApplicationRequirement, error) {
	return applications.ForOutlet(ctx, db, applicationID, outletID, countryID, cityID, merchantTypeID, now)
}

// AttachToMerchant gives an approved application's documents to its merchant.
func (*Module) AttachToMerchant(ctx context.Context, db DB, applicationID, merchantID string, now time.Time) error {
	return applications.AttachToMerchant(ctx, db, applicationID, merchantID, now)
}

// AttachToOutlet gives an approved outlet application's documents to its outlet.
func (*Module) AttachToOutlet(ctx context.Context, db DB, applicationID, outletID string, now time.Time) error {
	return applications.AttachToOutlet(ctx, db, applicationID, outletID, now)
}

// DiscardDraftDocuments deletes a never-submitted application's documents and
// returns their storage keys.
func (*Module) DiscardDraftDocuments(ctx context.Context, db DB, applicationID string) ([]string, error) {
	return applications.DiscardDraft(ctx, db, applicationID)
}

// RunJobs runs the module's scheduled work until ctx ends: the clearance
// reconciliation, every five minutes.
func (m *Module) RunJobs(ctx context.Context, log *slog.Logger) {
	clearance.RunReconcile(ctx, m.clearance, time.Now, 5*time.Minute, log)
}

// DocumentTypeCounts counts each country's document types; a country with
// none is absent from the map.
func (m *Module) DocumentTypeCounts(ctx context.Context, countryIDs []string) (map[string]DocumentTypeCounts, error) {
	return m.store.DocumentTypeCounts(ctx, countryIDs)
}

// DocumentTypeCountForCity counts the document types scoped to one city
// (geography slice 11: Geography shows it in a city's snapshot; the document
// types stay Compliance's).
func (m *Module) DocumentTypeCountForCity(ctx context.Context, cityID string) (int, error) {
	return m.store.DocumentTypeCountForCity(ctx, cityID)
}
