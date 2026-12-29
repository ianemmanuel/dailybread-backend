// Package reasons is why the platform acted: the controlled reasons an admin
// chooses from, a country's own versions of them, and the one rule of what may be
// given (docs/reasons.md). Catalogue's moderation and Merchant Management's
// application review both ask it. It is the only writer of "AdminActionReason".
//
// This root package is the module's contract and wiring only (Go ADR-0001 rule 1).
package reasons

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons/internal/library"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

type (
	// DB is a caller's connection.
	DB = store.DB
	// Choice is what an admin gave for an action.
	Choice = library.Choice
	// Reason is why, as the action keeps it.
	Reason = library.Reason
	// Countries is what is asked of Geography.
	Countries = library.Countries
)

// Module is the reasons as the app sees them.
type Module struct{ h library.Handlers }

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.TxDB, c Countries) *Module {
	return &Module{library.Handlers{Store: store.New(db), Countries: c}}
}

// Resolve checks what an admin gave for an action, and answers with what the
// action keeps and its merchant is told. Its errors are the API's. Read on db.
func (*Module) Resolve(ctx context.Context, db DB, c Choice) (Reason, error) {
	return library.Resolve(ctx, db, c)
}

// Name implements app.Module.
func (*Module) Name() string { return "reasons" }

// RegisterRoutes implements app.Module. There is no delete: a reason is switched
// off.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	const p = " /api/admin/v1/action-reasons"
	read := iam.AnyPermission(iam.PermSettingsActionReasonsWrite, iam.PermMerchantsMealsRead, iam.PermMerchantsApplicationsReview,
		iam.PermMerchantsOutletApplicationsReview, iam.PermMerchantsDocumentsReview)
	write := iam.Permission(iam.PermSettingsActionReasonsWrite)
	r.Admin.Handle("GET"+p, read, m.h.List)
	r.Admin.Handle("POST"+p, write, m.h.Create)
	// Then the permission of the action asked about.
	r.Admin.Handle("GET"+p+"/choices", iam.AnyPermission(library.Deciding()...), m.h.Choices)
	r.Admin.Handle("GET"+p+"/{reasonId}", read, m.h.Get)
	r.Admin.Handle("PATCH"+p+"/{reasonId}", write, m.h.Update)
}
