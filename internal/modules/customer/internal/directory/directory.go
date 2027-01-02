// Package directory is the ERP's side of customers: finding them, reading an
// account and its history, and suspending, reinstating or closing one. Which customers an
// admin sees is decided here (docs/customer/customer.md), never by the ERP.
package directory

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/closure"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/profile"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/standing"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Geography is what the directory asks of Geography: which markets a country has,
// what they are called, and which one a point is in.
type Geography interface {
	MarketIDs(ctx context.Context, countryIDs []string) ([]string, error)
	MarketNames(ctx context.Context, ids []string) (map[string]string, error)
	PointPolicy(ctx context.Context, ps []geography.EvalPoint, at time.Time) ([]geography.PointResult, error)
}

// Admins answers the admins' names (IAM). One no longer known is absent.
type Admins interface {
	AdminNames(ctx context.Context, ids []string) (map[string]string, error)
}

// SignIns answers how far the removal of closed customers' sign-ins got (IAM).
type SignIns interface {
	CustomerSignInRemoval(ctx context.Context, accountID string) (iam.CustomerSignInRemoval, error)
	CustomerSignInsToRemove(ctx context.Context) (pending, failed int64, err error)
}

// Handlers serve the ERP.
type Handlers struct {
	Store     *store.Store
	Geography Geography
	Admins    Admins
	SignIns   SignIns
	Closer    *closure.Closer
}

const (
	pageSize, mostPerPage = 20, 100
	longestReason         = 1000
	// systemUser is the seeded admin that system actions were written under
	// (SYSTEM_USER_ID in @repo/db).
	systemUser    = "00000000-0000-0000-0000-000000000001"
	actionLooked  = "customer_account.looked_up"
	statusDeleted = string(sqlc.ConsumerStatusDELETED)
)

func refuse(status int, code, msg string) error { return httpx.NewError(status, code, msg) }

var (
	errNotFound = refuse(http.StatusNotFound, "NOT_FOUND", "Customer not found")
	errGlobal   = refuse(http.StatusForbidden, "CUSTOMER_SCOPE_FORBIDDEN",
		"A customer's account is the same in every country, so only a global admin can suspend, reinstate or close it.")
	errReason = refuse(http.StatusBadRequest, "REASON_REQUIRED", "A reason is required to suspend a customer")
	errWhy    = refuse(http.StatusBadRequest, "REASON_REQUIRED", "A reason is required to close a customer's account")
)

type admin struct {
	id    string
	scope iam.Scope
	perms iam.PermissionSet
}

func adminOf(r *http.Request) admin {
	a, _ := iam.ActorFrom(r.Context())
	au, _ := iam.AdminAuthorityOf(a)
	return admin{a.ID, au.Scope, au.Permissions}
}

// reach is which customers the admin sees, as every query of directory.sql takes it.
type reach struct {
	everywhere               bool
	countries, areas, placed []string
}

// reach resolves it before anything is searched, counted or paged. accountID
// narrows the work to one account.
func (h *Handlers) reach(ctx context.Context, s iam.Scope, accountID string) (reach, error) {
	out := reach{everywhere: s.IsGlobal(), countries: []string{}, areas: []string{}, placed: []string{}}
	var err error
	switch {
	case out.everywhere:
	case s.IsCountryWide():
		out.countries = append(out.countries, s.CountryIDs()...)
		var areas []string
		areas, err = h.Geography.MarketIDs(ctx, out.countries)
		out.areas = append(out.areas, areas...)
	case len(s.MarketplaceAreaIDs()) > 0:
		out.areas = append(out.areas, s.MarketplaceAreaIDs()...)
		out.placed, err = h.placed(ctx, s.MarketCountryID(), out.areas, accountID)
	}
	return out, err
}

// placed are the customers with an address in the areas who have not chosen the
// market themselves. Where an address is, is Geography's to say.
func (h *Handlers) placed(ctx context.Context, countryID string, areas []string, accountID string) ([]string, error) {
	rows, err := h.Store.Q.AddressesWithoutMarket(ctx, sqlc.AddressesWithoutMarketParams{CountryID: countryID, AccountID: accountID, Areas: areas})
	out := []string{}
	if err != nil || len(rows) == 0 {
		return out, err
	}
	points := make([]geography.EvalPoint, len(rows))
	for i, d := range rows {
		points[i] = geography.EvalPoint{Latitude: d.Latitude, Longitude: d.Longitude}
	}
	where, err := h.Geography.PointPolicy(ctx, points, time.Now())
	if err != nil {
		return out, err
	}
	for i, p := range where {
		if id := p.Placement.MarketplaceAreaID; id != "" && slices.Contains(areas, id) && !slices.Contains(out, rows[i].AccountId) {
			out = append(out, rows[i].AccountId)
		}
	}
	return out, nil
}

// ─── Who they are ────────────────────────────────────────────────────────────

type person struct {
	ID string `json:"id"`
	// Email is null on a closed account, as everything that said who they were.
	Email     *string `json:"email"`
	FirstName *string `json:"firstName"`
	LastName  *string `json:"lastName"`
	// FullName is a name from before there were two, not told apart yet.
	FullName *string `json:"fullName"`
	// NameComplete: they have given both names.
	NameComplete bool        `json:"nameComplete"`
	Phone        *string     `json:"phone"` // never verified
	Status       string      `json:"status"`
	SuspendedAt  *httpx.Time `json:"suspendedAt"`
	CreatedAt    httpx.Time  `json:"createdAt"`
}

func personOf(a sqlc.ConsumerAccount) person {
	return person{ID: a.ID, Email: store.Ptr(a.Email), FirstName: store.Ptr(a.FirstName), LastName: store.Ptr(a.LastName), FullName: store.Ptr(a.FullName),
		NameComplete: a.FirstName.Valid && a.LastName.Valid, Phone: store.Ptr(a.Phone), Status: string(a.Status),
		SuspendedAt: store.Time(a.SuspendedAt), CreatedAt: httpx.Time(a.CreatedAt.Time)}
}

func query(r *http.Request, name string) string { return strings.TrimSpace(r.URL.Query().Get(name)) }

func paging(r *http.Request) (page, size int, err error) {
	page, size = 1, pageSize
	for name, dst := range map[string]*int{"page": &page, "pageSize": &size} {
		if v := query(r, name); v != "" {
			if *dst, err = strconv.Atoi(v); err != nil || *dst < 1 || *dst > 1_000_000 {
				return 0, 0, httpx.Validation(httpx.FieldError{Field: name, Message: "must be a number from 1"})
			}
		}
	}
	return page, min(size, mostPerPage), nil
}

func paged(name string, rows any, total int64, page, size int) map[string]any {
	return map[string]any{name: rows, "total": total, "page": page, "pageSize": size, "totalPages": max(1, (total+int64(size)-1)/int64(size))}
}

var likeLiteral = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// List: GET /api/admin/v1/customers/accounts?search=&status=&name=incomplete: the
// customers the admin sees, newest first. A search finds nobody else.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	status, name, search := query(r, "status"), query(r, "name"), query(r, "search")
	if !slices.Contains([]string{"", "all", "ACTIVE", "SUSPENDED", statusDeleted}, status) {
		return httpx.Validation(httpx.FieldError{Field: "status", Message: "is not a status"})
	}
	if name != "" && name != "incomplete" {
		return httpx.Validation(httpx.FieldError{Field: "name", Message: "can only be incomplete"})
	}
	page, size, err := paging(r)
	if err != nil {
		return err
	}
	in, err := h.reach(ctx, adminOf(r).scope, "")
	if err != nil {
		return err
	}
	if search != "" {
		search = "%" + likeLiteral.Replace(search) + "%"
	}
	rows, err := h.Store.Q.Customers(ctx, sqlc.CustomersParams{Everywhere: in.everywhere, Countries: in.countries, Areas: in.areas, Placed: in.placed,
		Status: status, Incomplete: name != "", Search: search,
		PageSize: int32(size), PageOffset: int32((page - 1) * size)}) //nolint:gosec // bounded by paging
	if err != nil {
		return err
	}
	out, total := make([]person, len(rows)), int64(0)
	for i, a := range rows {
		total = a.Total
		out[i] = personOf(sqlc.ConsumerAccount{ID: a.ID, Email: a.Email, FirstName: a.FirstName, LastName: a.LastName, FullName: a.FullName, Phone: a.Phone,
			Status: sqlc.ConsumerStatus(a.Status), SuspendedAt: a.SuspendedAt, CreatedAt: a.CreatedAt})
	}
	return httpx.OK(w, paged("customers", out, total, page, size))
}

// Summary: GET /api/admin/v1/customers/summary: how many customers the admin sees.
func (h *Handlers) Summary(w http.ResponseWriter, r *http.Request) error {
	in, err := h.reach(r.Context(), adminOf(r).scope, "")
	if err != nil {
		return err
	}
	n, err := h.Store.Q.CustomerCounts(r.Context(), sqlc.CustomerCountsParams{Everywhere: in.everywhere, Countries: in.countries, Areas: in.areas, Placed: in.placed})
	if err != nil {
		return err
	}
	out := map[string]int64{"active": n.Active, "suspended": n.Suspended, "nameIncomplete": n.NameIncomplete, "joinedLast30Days": n.JoinedLast30Days}
	if in.everywhere { // closed accounts are only theirs to see
		if out["signInRemovalsPending"], out["signInRemovalsFailed"], err = h.SignIns.CustomerSignInsToRemove(r.Context()); err != nil {
			return err
		}
	}
	return httpx.OK(w, out)
}

// ─── One account ─────────────────────────────────────────────────────────────

type ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type related struct {
	ID        string     `json:"id"`
	Status    string     `json:"status"`
	CreatedAt httpx.Time `json:"createdAt"`
}

type capabilities struct {
	Suspend   bool `json:"canSuspend"`
	Reinstate bool `json:"canReinstate"`
	Close     bool `json:"canClose"`
}

// How a closed customer's sign-in at Clerk stands.
const (
	signInRemoved = "REMOVED"
	signInPending = "PENDING" // tried again until it is gone
	signInFailed  = "FAILED"  // somebody has to look
	signInUnknown = "UNKNOWN" // closed before this was recorded
)

// closing is how an account was closed.
type closing struct {
	// Cause is CUSTOMER, SUPPORT, CLERK or EMAIL_RELEASED; null for an account closed
	// before this was recorded.
	Cause *string `json:"cause"`
	// ClosedBy is the admin's name and Reason what they gave, when it was SUPPORT.
	ClosedBy *string `json:"closedBy"`
	Reason   *string `json:"reason"`
	SignIn   string  `json:"signIn"`
}

type detail struct {
	person
	EmailVerified bool        `json:"emailVerified"`
	UpdatedAt     httpx.Time  `json:"updatedAt"`
	DeletedAt     *httpx.Time `json:"deletedAt"`
	// SuspensionReason is internal: the customer is never told it.
	SuspensionReason *string `json:"suspensionReason"`
	// HoldsBackNewAccounts: a new account with this one's verified email starts
	// suspended.
	HoldsBackNewAccounts bool `json:"holdsBackNewAccounts"`
	// Markets are those they chose or have an address in, and SavedAddressCount how many
	// addresses they have, both of what the admin sees and no more. What an address says
	// is nobody's here.
	Markets           []ref `json:"markets"`
	SavedAddressCount int   `json:"savedAddressCount"`
	// RecreatedFrom is the suspended account this one came back from, and
	// RecreatedAs those that came back from it. Null and empty but for a global admin.
	RecreatedFrom *related  `json:"recreatedFrom"`
	RecreatedAs   []related `json:"recreatedAs"`
	// Closure is null on an account that is open.
	Closure      *closing     `json:"closure"`
	Capabilities capabilities `json:"capabilities"`
}

func (h *Handlers) find(ctx context.Context, a admin, id string) (sqlc.ConsumerAccount, reach, error) {
	in, err := h.reach(ctx, a.scope, id)
	if err != nil {
		return sqlc.ConsumerAccount{}, in, err
	}
	c, err := h.Store.Q.Customer(ctx, sqlc.CustomerParams{Everywhere: in.everywhere, Countries: in.countries, Areas: in.areas, Placed: in.placed, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return c, in, errNotFound
	}
	return c, in, err
}

// presence is which markets the customer is in and how many addresses they have, as far
// as the admin sees. A market's admin is told of none outside it, not even that there
// are any; a country's counts the addresses of a market that closed.
func (h *Handlers) presence(ctx context.Context, s iam.Scope, in reach, id string) (areas []string, addresses int, err error) {
	if areas, err = h.Store.Q.ChosenMarkets(ctx, sqlc.ChosenMarketsParams{ID: id, Everywhere: in.everywhere, Areas: in.areas}); err != nil {
		return nil, 0, err
	}
	countries, oneMarket := in.countries, !in.everywhere && !s.IsCountryWide()
	if oneMarket {
		countries = []string{s.MarketCountryID()}
	}
	rows, err := h.Store.Q.AddressPlaces(ctx, sqlc.AddressPlacesParams{ID: id, Everywhere: in.everywhere, Countries: countries})
	if err != nil || len(rows) == 0 {
		return areas, 0, err
	}
	points := make([]geography.EvalPoint, len(rows))
	for i, d := range rows {
		points[i] = geography.EvalPoint{Latitude: d.Latitude, Longitude: d.Longitude}
	}
	where, err := h.Geography.PointPolicy(ctx, points, time.Now())
	if err != nil {
		return nil, 0, err
	}
	for _, p := range where {
		area := p.Placement.MarketplaceAreaID
		seen := area != "" && (in.everywhere || slices.Contains(in.areas, area))
		if seen || !oneMarket {
			addresses++
		}
		if seen && !slices.Contains(areas, area) {
			areas = append(areas, area)
		}
	}
	return areas, addresses, nil
}

// Get: GET /api/admin/v1/customers/accounts/{id}.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), adminOf(r)
	c, in, err := h.find(ctx, a, r.PathValue("id"))
	if err != nil {
		return err
	}
	areas, addresses, err := h.presence(ctx, a.scope, in, c.ID)
	if err != nil {
		return err
	}
	names, err := h.Geography.MarketNames(ctx, areas)
	if err != nil {
		return err
	}
	out := detail{person: personOf(c), EmailVerified: c.EmailVerified, UpdatedAt: httpx.Time(c.UpdatedAt.Time), DeletedAt: store.Time(c.DeletedAt),
		SuspensionReason: store.Ptr(c.SuspensionReason), HoldsBackNewAccounts: c.SuspendedEmail.Valid && c.SuspendedEmailVerified,
		Markets: []ref{}, SavedAddressCount: addresses, RecreatedAs: []related{}}
	for _, id := range areas {
		out.Markets = append(out.Markets, ref{id, names[id]})
	}
	if a.scope.IsGlobal() {
		others, err := h.Store.Q.RecreatedAccounts(ctx, sqlc.RecreatedAccountsParams{ID: store.Text(c.ID), RecreatedFromID: c.RecreatedFromId})
		if err != nil {
			return err
		}
		for _, o := range others {
			x := related{o.ID, o.Status, httpx.Time(o.CreatedAt.Time)}
			if o.ID == c.RecreatedFromId.String {
				out.RecreatedFrom = &x
			} else {
				out.RecreatedAs = append(out.RecreatedAs, x)
			}
		}
		if c.Status == sqlc.ConsumerStatusDELETED {
			if out.Closure, err = h.closing(ctx, c.ID); err != nil {
				return err
			}
		}
		out.Capabilities = capabilities{
			Close:   c.Status != sqlc.ConsumerStatusDELETED && a.perms.Has(iam.PermCustomersAccountsClose),
			Suspend: c.Status == sqlc.ConsumerStatusACTIVE && a.perms.Has(iam.PermCustomersAccountsSuspend),
			Reinstate: (c.Status == sqlc.ConsumerStatusSUSPENDED || c.Status == sqlc.ConsumerStatusDELETED && c.SuspendedEmail.Valid) &&
				a.perms.Has(iam.PermCustomersAccountsReinstate),
		}
	}
	return httpx.OK(w, out)
}

func (h *Handlers) closing(ctx context.Context, id string) (*closing, error) {
	out := closing{SignIn: signInUnknown}
	r, err := h.Store.Q.ClosureRecord(ctx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		var about struct {
			Cause  *string `json:"cause"`
			Reason *string `json:"reason"`
		}
		_ = json.Unmarshal(r.Metadata, &about)
		out.Cause, out.Reason = about.Cause, about.Reason
		if r.AdminId != "" {
			names, err := h.Admins.AdminNames(ctx, []string{r.AdminId})
			if err != nil {
				return nil, err
			}
			if n := names[r.AdminId]; n != "" {
				out.ClosedBy = &n
			}
		}
	}
	state, err := h.SignIns.CustomerSignInRemoval(ctx, id)
	if err != nil {
		return nil, err
	}
	switch state {
	case iam.SignInRemovalDone:
		out.SignIn = signInRemoved
	case iam.SignInRemovalPending:
		out.SignIn = signInPending
	case iam.SignInRemovalFailed:
		out.SignIn = signInFailed
	default: // IAM closes an account because the sign-in is gone
		if out.Cause != nil && (*out.Cause == string(iam.CustomerClosedAtClerk) || *out.Cause == string(iam.CustomerClosedEmailReleased)) {
			out.SignIn = signInRemoved
		}
	}
	return &out, nil
}

type event struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Actor  struct {
		Type string  `json:"type"` // ADMIN, CUSTOMER or SYSTEM
		Name *string `json:"name"` // of an admin; null when no longer known
	} `json:"actor"`
	// Fields are which of the account's fields changed, not to what.
	Fields []string `json:"fields"`
	Reason *string  `json:"reason"`
	// Cause is why an account was closed; null on any other event.
	Cause     *string    `json:"cause"`
	CreatedAt httpx.Time `json:"createdAt"`
}

// History: GET /api/admin/v1/customers/accounts/{id}/history: what was done to the
// account and by whom, the latest first.
func (h *Handlers) History(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	page, size, err := paging(r)
	if err != nil {
		return err
	}
	c, _, err := h.find(ctx, adminOf(r), r.PathValue("id"))
	if err != nil {
		return err
	}
	rows, err := h.Store.Q.AccountHistory(ctx, sqlc.AccountHistoryParams{ID: c.ID, PageSize: int32(size), PageOffset: int32((page - 1) * size)}) //nolint:gosec // bounded by paging
	if err != nil {
		return err
	}
	ids := []string{}
	for _, x := range rows {
		if x.AdminId != "" && x.AdminId != systemUser {
			ids = append(ids, x.AdminId)
		}
	}
	names, err := h.Admins.AdminNames(ctx, ids)
	if err != nil {
		return err
	}
	out, total := make([]event, len(rows)), int64(0)
	for i, x := range rows {
		total = x.Total
		// Only what is known to be in a row: older ones were written by others.
		var changes struct {
			Fields []string `json:"fields"`
		}
		var metadata struct {
			Reason *string `json:"reason"`
			Cause  *string `json:"cause"`
		}
		_, _ = json.Unmarshal(x.Changes, &changes), json.Unmarshal(x.Metadata, &metadata)
		e := event{ID: x.ID, Action: x.Action, Fields: append([]string{}, changes.Fields...), Reason: metadata.Reason, Cause: metadata.Cause, CreatedAt: httpx.Time(x.CreatedAt.Time)}
		switch {
		case x.CustomerId != "":
			e.Actor.Type = "CUSTOMER"
		case x.AdminId == "" || x.AdminId == systemUser:
			e.Actor.Type = "SYSTEM"
		default:
			e.Actor.Type = "ADMIN"
			if n := names[x.AdminId]; n != "" {
				e.Actor.Name = &n
			}
		}
		out[i] = e
	}
	return httpx.OK(w, paged("events", out, total, page, size))
}

// ─── Somebody who got in touch ───────────────────────────────────────────────

type lookup struct {
	Email string `json:"email"`
	Phone string `json:"phone"`
}

type found struct {
	person
	// InReach: the admin sees this account in the directory too.
	InReach bool `json:"inReach"`
}

// Lookup: POST /api/admin/v1/customers/lookup {email} or {phone}: the customer with
// exactly that, wherever they are, for an admin the customer contacted. It answers
// with who they are and how they stand, and nothing else. Every one is audited
// before it is answered, with what was found and never with what was asked.
func (h *Handlers) Lookup(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), adminOf(r)
	var in lookup
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	in.Email, in.Phone = strings.ToLower(strings.TrimSpace(in.Email)), strings.TrimSpace(in.Phone)
	if (in.Email == "") == (in.Phone == "") {
		return httpx.Validation(httpx.FieldError{Field: "email", Message: "give an email or a phone number, not both"})
	}
	by, rows, err := "email", []sqlc.ConsumerAccount(nil), error(nil)
	if in.Email != "" {
		if at := strings.IndexByte(in.Email, '@'); at < 1 || at == len(in.Email)-1 {
			return httpx.Validation(httpx.FieldError{Field: "email", Message: "must be the whole email address"})
		}
		rows, err = h.Store.Q.LookupByEmail(ctx, in.Email)
	} else {
		number, problem := profile.PhoneOf(in.Phone)
		if problem != "" {
			return httpx.Validation(httpx.FieldError{Field: "phone", Message: problem})
		}
		by = "phone"
		rows, err = h.Store.Q.LookupByPhone(ctx, number)
	}
	if err != nil {
		return err
	}
	out := make([]found, len(rows))
	for i, c := range rows {
		p := personOf(c)
		_, _, err := h.find(ctx, a, c.ID)
		if err != nil && !errors.Is(err, errNotFound) {
			return err
		}
		out[i] = found{person: p, InReach: err == nil}
	}
	err = h.Store.Write(ctx, func(t store.Tx) error {
		if len(out) == 0 {
			return t.Record(ctx, store.Audit{Action: actionLooked, AdminID: a.id, Metadata: map[string]any{"by": by, "found": false}})
		}
		for _, c := range out {
			if err := t.Record(ctx, store.Audit{Action: actionLooked, About: c.ID, AdminID: a.id, Metadata: map[string]any{"by": by, "found": true, "inReach": c.InReach}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.OK(w, map[string]any{"customers": out})
}

// ─── Suspension ──────────────────────────────────────────────────────────────

// Suspend: POST /api/admin/v1/customers/accounts/{id}/suspend {reason}.
func (h *Handlers) Suspend(w http.ResponseWriter, r *http.Request) error {
	return h.because(w, r, errReason, func(ctx context.Context, a admin, id, reason string) error {
		return standing.Suspend(ctx, h.Store, a.id, id, reason)
	})
}

// Close: POST /api/admin/v1/customers/accounts/{id}/close {reason}: closed for good,
// suspended or not, and what it said of the customer erased.
func (h *Handlers) Close(w http.ResponseWriter, r *http.Request) error {
	return h.because(w, r, errWhy, func(ctx context.Context, a admin, id, reason string) error {
		err := h.Closer.ForSupport(ctx, a.id, id, reason)
		if errors.Is(err, standing.ErrDeleted) {
			return refuse(http.StatusConflict, "CUSTOMER_DELETED", "This account is closed already")
		}
		return err
	})
}

// because is a decision that needs a reason; without one it is refused with missing.
func (h *Handlers) because(w http.ResponseWriter, r *http.Request, missing error, do func(ctx context.Context, a admin, id, reason string) error) error {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	in.Reason = strings.TrimSpace(in.Reason)
	return h.decide(w, r, func(ctx context.Context, a admin, id string) error {
		if in.Reason == "" {
			return missing
		}
		if utf8.RuneCountInString(in.Reason) > longestReason {
			return httpx.Validation(httpx.FieldError{Field: "reason", Message: "must be 1000 characters or fewer"})
		}
		return do(ctx, a, id, in.Reason)
	})
}

// Reinstate: POST /api/admin/v1/customers/accounts/{id}/reinstate. On a deleted
// account it only stops it holding new ones back.
func (h *Handlers) Reinstate(w http.ResponseWriter, r *http.Request) error {
	return h.decide(w, r, func(ctx context.Context, a admin, id string) error { return standing.Reinstate(ctx, h.Store, a.id, id) })
}

// decide is a decision about the whole account, which a country or a market never
// takes: 403 on a customer they see, 404 on any other.
func (h *Handlers) decide(w http.ResponseWriter, r *http.Request, do func(ctx context.Context, a admin, id string) error) error {
	ctx, a := r.Context(), adminOf(r)
	c, _, err := h.find(ctx, a, r.PathValue("id"))
	if err != nil {
		return err
	}
	if !a.scope.IsGlobal() {
		return errGlobal
	}
	switch err = do(ctx, a, c.ID); {
	case errors.Is(err, standing.ErrNotFound):
		return errNotFound
	case errors.Is(err, standing.ErrAlreadySuspended):
		return refuse(http.StatusBadRequest, "ALREADY_SUSPENDED", "Customer is already suspended")
	case errors.Is(err, standing.ErrNotSuspended):
		return refuse(http.StatusBadRequest, "NOT_SUSPENDED", "Customer is not suspended")
	case errors.Is(err, standing.ErrDeleted):
		return refuse(http.StatusConflict, "CUSTOMER_DELETED", "This account is closed, so there is nothing to suspend")
	case errors.Is(err, standing.ErrChanged):
		return refuse(http.StatusConflict, "STATUS_CHANGED", "The customer's account changed; reload and try again")
	case err != nil:
		return err
	}
	return h.Get(w, r)
}
