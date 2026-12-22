package admin

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store/sqlc"
)

// Which admins can be handed work: the contract other modules' review queues
// use (merchant PLAN 2.2). The answer is computed by EffectivePermissions and
// ResolveScope, the same definitions a request is judged by; a role is never
// a criterion.

// Ref is an admin as another admin's picker shows it.
type Ref struct {
	ID        string `json:"id"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Email     string `json:"email"`
	// Global: the admin's scope is GLOBAL, not the country's own.
	Global bool `json:"-"`
}

// Standing is why an admin can or cannot be handed work.
type Standing string

// The standings.
const (
	Eligible    Standing = "ELIGIBLE"
	NotFound    Standing = "NOT_FOUND"
	Inactive    Standing = "INACTIVE"
	Unavailable Standing = "UNAVAILABLE"
	NotCapable  Standing = "NOT_CAPABLE"
	OutOfScope  Standing = "OUT_OF_SCOPE"
)

// StandingOf judges one admin for key in a country.
func StandingOf(ctx context.Context, db store.DB, adminID string, key PermissionKey, countryID string) (Ref, Standing, error) {
	d := pgDirectory{q: sqlc.New(db)}
	u, err := d.q.AdminByID(ctx, adminID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Ref{}, NotFound, nil
	}
	if err != nil {
		return Ref{}, "", err
	}
	ref := Ref{ID: u.ID, FirstName: u.FirstName, LastName: u.LastName, Email: u.Email}
	if string(u.Status) != StatusActive {
		return ref, Inactive, nil
	}
	if u.ReviewAvailability != "AVAILABLE" {
		return ref, Unavailable, nil
	}
	rec, err := d.load(ctx, sqlc.AdminByExternalAuthIDRow{ID: u.ID, Email: u.Email, FirstName: u.FirstName,
		MiddleName: u.MiddleName, LastName: u.LastName, Status: u.Status, RoleId: u.RoleId})
	if err != nil {
		return ref, "", err
	}
	if !EffectivePermissions(*rec).Has(key) {
		return ref, NotCapable, nil
	}
	scope, invalid := ResolveScope(rec.RoleName, rec.HasRole, rec.Scopes)
	if invalid != "" || !scope.IsCountryWide() || !scope.Covers(countryID, "") {
		return ref, OutOfScope, nil
	}
	ref.Global = scope.IsGlobal()
	return ref, Eligible, nil
}

// EligibleFor lists the admins who can be handed work needing key in a
// country, by name.
func EligibleFor(ctx context.Context, db store.DB, key PermissionKey, countryID string) ([]Ref, error) {
	ids, err := sqlc.New(db).AdminCandidateIDs(ctx, sqlc.AdminCandidateIDsParams{CountryID: countryID, PermissionKey: string(key)})
	if err != nil {
		return nil, err
	}
	out := []Ref{}
	for _, id := range ids {
		ref, st, err := StandingOf(ctx, db, id, key, countryID)
		if err != nil {
			return nil, err
		}
		if st == Eligible {
			out = append(out, ref)
		}
	}
	return out, nil
}

// Names are the display names of the given admins; an unknown id is absent.
func Names(ctx context.Context, db store.DB, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := sqlc.New(db).AdminNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = strings.TrimSpace(r.FirstName + " " + r.LastName)
	}
	return out, nil
}
