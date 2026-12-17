// Package compliance is the Compliance module (product ADR-0005: document
// types and requirements, merchant and outlet documents, cases, waivers,
// inspections). In Go it holds, so far, one read: how many document types each
// country has configured, for Geography's country list and launch checklist.
// Express writes every Compliance table.
//
// This root package is the module's contract and wiring only (Go ADR-0001
// rule 1); the implementation is in internal/store.
package compliance

import (
	"context"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// DocumentTypeCounts are one country's DocumentTypeConfig rows: all of them,
// and the ACTIVE ones.
type DocumentTypeCounts = store.Counts

// Module is Compliance as the app sees it.
type Module struct{ store *store.Store }

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.DB) *Module { return &Module{store: store.New(db)} }

// Name implements app.Module.
func (*Module) Name() string { return "compliance" }

// RegisterRoutes implements app.Module. No routes yet.
func (*Module) RegisterRoutes(httpx.Routes) {}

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
