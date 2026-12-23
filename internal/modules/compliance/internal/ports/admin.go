package ports

import (
	"net/http"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Admin is the admin making a request.
type Admin struct {
	Actor *iam.Actor
	ID    string
	Scope iam.Scope
	Perms iam.PermissionSet
}

// AdminOf reads the request's admin.
func AdminOf(r *http.Request) Admin {
	a, _ := iam.ActorFrom(r.Context())
	au, _ := iam.AdminAuthorityOf(a)
	return Admin{Actor: a, ID: a.ID, Scope: au.Scope, Perms: au.Permissions}
}

// Covers reports whether the admin reaches a country's compliance data. A
// MARKET scope reaches none: what is out of scope is 404, never 403.
func (a Admin) Covers(countryID string) bool {
	return countryID != "" && a.Scope.IsCountryWide() && a.Scope.Covers(countryID, "")
}

// Countries is the scope as a query filter: nil for every country, and never
// nil for a scope that reaches none.
func (a Admin) Countries() []string {
	if a.Scope.IsGlobal() {
		return nil
	}
	if !a.Scope.IsCountryWide() {
		return []string{}
	}
	if ids := a.Scope.CountryIDs(); ids != nil {
		return ids
	}
	return []string{}
}

// By is the admin as the author of a write.
func (a Admin) By() store.Actor { return store.Admin(a.ID) }

// NotFound is the one answer for what is missing and what is out of scope.
func NotFound(what string) error { return httpx.NewError(404, "NOT_FOUND", what+" not found") }
