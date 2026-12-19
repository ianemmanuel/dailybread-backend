package identity

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/realms/admin"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Reviewer availability (8F plan §1.2 A1-A3): /api/admin/v1/merchant-reviewers,
// ported from admin.reviewerAvailability.{controller,service}.ts. Not identity
// management, but it writes AdminUser, so it moves with 8F-2. Its scope rule
// is its own (not targetInScope): a non-GLOBAL actor reaches an admin with a
// COUNTRY scope row in one of its countries or a MARKET row in one of its
// areas. A MARKET actor has no country (slice 13): it reaches only the admins
// of its own market, never the COUNTRY admins of the area's country.

var (
	errAdminNotFound = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Admin not found")
)

// scopeOf is the request's AdminScopeContext.
func scopeOf(r *http.Request) admin.Scope {
	a, _ := core.ActorFrom(r.Context())
	if au, ok := admin.Of(a); ok {
		return au.Scope
	}
	return admin.NoScope
}

// reviewerScopeSQL is the service's `scopes: { some: { OR: [COUNTRY in
// countryIds, MARKET in marketplaceAreaIds] } }`, on the admin id in column idCol.
const reviewerScopeSQL = ` IN (SELECT s."adminUserId" FROM "AdminUserScope" s
	WHERE ((s."scopeType" = 'COUNTRY' AND s."countryId" = ANY($%d)) OR (s."scopeType" = 'MARKET' AND s."marketplaceAreaId" = ANY($%d)))
	AND s."adminUserId" IS NOT NULL)`

// availabilityFor is applyAvailabilityChange's own lookup (404 "Admin not
// found"), the status rule W13 applies (§8 #2, recon 05 PR A), then the
// shared change.
func (h *Writes) availabilityFor(ctx context.Context, targetID string, in availabilityInput, me string, isSelf bool) (*userRow, error) {
	target, err := userByID(ctx, h.DB, targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, errAdminNotFound
	}
	if err := assertAvailabilityStatus(target); err != nil {
		return nil, err
	}
	return h.applyAvailabilityChange(ctx, target, in, me, isSelf)
}

// OwnAvailability is A1 PATCH /merchant-reviewers/me/availability: any
// admin, on their own account.
func (h *Writes) OwnAvailability(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	in, err := parseAvailabilityInput(b)
	if err != nil {
		return err
	}
	me := actorID(r)
	updated, err := h.availabilityFor(r.Context(), me, in, me, true)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Availability updated", updated)
}

// ReviewerAvailability is A2 PATCH /merchant-reviewers/{adminUserId}/availability.
func (h *Writes) ReviewerAvailability(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	in, err := parseAvailabilityInput(b)
	if err != nil {
		return err
	}
	ctx, targetID := r.Context(), r.PathValue("adminUserId")
	if sc := scopeOf(r); !sc.IsGlobal() {
		inScope, err := exists(ctx, h.DB, `SELECT 1 WHERE $1::text`+fmt.Sprintf(reviewerScopeSQL, 2, 3),
			targetID, nonNil(sc.CountryIDs()), nonNil(sc.MarketplaceAreaIDs()))
		if err != nil {
			return err
		}
		if !inScope { // identical to a missing admin (§8 #2, recon 05 PR A; Express: 403)
			return errAdminNotFound
		}
	}
	updated, err := h.availabilityFor(ctx, targetID, in, actorID(r), false)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Reviewer availability updated", updated)
}

// unavailableReviewer is one row of A3, in the order Express builds it.
type unavailableReviewer struct {
	AdminUserID              string      `json:"adminUserId"`
	FirstName                string      `json:"firstName"`
	LastName                 string      `json:"lastName"`
	Email                    string      `json:"email"`
	UnavailableFrom          *httpx.Time `json:"unavailableFrom"`
	UnavailableUntil         *httpx.Time `json:"unavailableUntil"`
	UnavailableReason        *string     `json:"unavailableReason"`
	AssignedApplicationCount int         `json:"assignedApplicationCount"`
}

// Reviewers reads A3 (it holds the caseload contract).
type Reviewers struct {
	Writes   *Writes
	Caseload admin.ReviewerCaseload
}

// Unavailable is A3 GET /merchant-reviewers/unavailable: the unavailable
// admins in scope, by unavailableFrom (no tiebreak, as Express), with their
// open-application counts from Merchant Management.
func (h *Reviewers) Unavailable(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	sql := `SELECT "id", "firstName", "lastName", "email", "unavailableFrom", "unavailableUntil", "unavailableReason"
		FROM "AdminUser" WHERE "reviewAvailability" = 'UNAVAILABLE'`
	var args []any
	if sc := scopeOf(r); !sc.IsGlobal() {
		sql += ` AND "id"` + fmt.Sprintf(reviewerScopeSQL, 1, 2)
		args = append(args, nonNil(sc.CountryIDs()), nonNil(sc.MarketplaceAreaIDs()))
	}
	rows, err := h.Writes.DB.Query(ctx, sql+` ORDER BY "unavailableFrom" ASC`, args...)
	if err != nil {
		return err
	}
	out := []unavailableReviewer{}
	var ids []string
	for rows.Next() {
		var u unavailableReviewer
		var from, until *time.Time
		if err := rows.Scan(&u.AdminUserID, &u.FirstName, &u.LastName, &u.Email, &from, &until, &u.UnavailableReason); err != nil {
			rows.Close()
			return err
		}
		u.UnavailableFrom, u.UnavailableUntil = jsTime(from), jsTime(until)
		out = append(out, u)
		ids = append(ids, u.AdminUserID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(out) > 0 {
		counts, err := h.Caseload.OpenApplicationCounts(ctx, ids)
		if err != nil {
			return err
		}
		for i := range out {
			out[i].AssignedApplicationCount = counts[out[i].AdminUserID]
		}
	}
	return httpx.Success(w, http.StatusOK, "Unavailable reviewers fetched", out)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
