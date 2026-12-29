package library

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Countries answers about countries (Geography): their names, by id. One that
// does not exist is absent.
type Countries interface {
	CountryNames(ctx context.Context, db store.DB, ids []string) (map[string]string, error)
}

// Handlers serve the ERP.
type Handlers struct {
	Store     *store.Store
	Countries Countries
	Clock     func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Clock != nil {
		return h.Clock().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

var (
	errNotFound = refuse(http.StatusNotFound, "NOT_FOUND", "Reason not found")
	errCountry  = refuse(http.StatusNotFound, "COUNTRY_NOT_FOUND", "Country not found")
	errPlatform = refuse(http.StatusForbidden, "REASON_SCOPE_FORBIDDEN", "Only a global admin can manage platform-wide reasons")
	errMarket   = refuse(http.StatusForbidden, "REASON_SCOPE_FORBIDDEN", "Only a global admin or a country admin can manage a country's reasons")
	errChanged  = refuse(http.StatusConflict, "REASON_CHANGED", "This reason changed since you opened it. Reload and make your change again.")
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

// countries whose reasons the admin reads: nil is every one. A market admin reads
// its country's, which are what it may cite.
func (a admin) countries() []string {
	switch {
	case a.scope.IsGlobal():
		return nil
	case a.scope.IsCountryWide():
		return append([]string{}, a.scope.CountryIDs()...)
	case a.scope.MarketCountryID() != "":
		return []string{a.scope.MarketCountryID()}
	}
	return []string{}
}

func (a admin) reads(countryID string) bool {
	in := a.countries()
	return in == nil || slices.Contains(in, countryID)
}

// reach refuses a write where the admin does not set the standard: "" is the
// platform. What they cannot see does not exist for them.
func (a admin) reach(countryID string) error {
	switch {
	case a.scope.IsGlobal():
		return nil
	case countryID == "":
		return errPlatform
	case !a.reads(countryID):
		return errCountry
	case !a.scope.IsCountryWide():
		return errMarket
	}
	return nil
}

func (a admin) governs(names []string) bool {
	return !slices.ContainsFunc(names, func(n string) bool { return !a.perms.Has(actions[n].governs) || actions[n].governs == "" })
}

func (a admin) writes() bool { return a.perms.Has(iam.PermSettingsActionReasonsWrite) }

// ─── What may be chosen ──────────────────────────────────────────────────────

type choice struct {
	Code            string  `json:"code"`
	Label           string  `json:"label"`
	MerchantMessage string  `json:"merchantMessage"`
	CountryID       *string `json:"countryId"`
}

// Choices: GET /api/admin/v1/action-reasons/choices?action=&countryId=: exactly
// what Resolve would take from this admin, for something in that country.
func (h *Handlers) Choices(w http.ResponseWriter, r *http.Request) error {
	a, name, country := adminOf(r), query(r, "action"), query(r, "countryId")
	act, known := actions[name]
	switch {
	case !known || !act.asked:
		return refuse(http.StatusBadRequest, "INVALID_ACTION", "Unknown action")
	case !a.perms.Has(act.governs):
		return refuse(http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action")
	case country == "":
		return refuse(http.StatusBadRequest, "COUNTRY_REQUIRED", "Say which country the reason is for")
	case !a.reads(country):
		return errCountry
	}
	rows, err := h.Store.Q.ReasonsFor(r.Context(), country)
	if err != nil {
		return err
	}
	out := []choice{}
	for _, x := range rows {
		if m := strings.TrimSpace(x.Description); m != "" && slices.Contains(x.AppliesTo, name) {
			out = append(out, choice{x.Code, x.Label, m, ptr(x.CountryId.String)})
		}
	}
	slices.SortStableFunc(out, func(a, b choice) int { return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)) })
	return httpx.OK(w, map[string]any{"reasons": out, "canUseOther": a.scope.IsCountryWide(), "canEscalate": !a.scope.IsCountryWide(),
		"canAddWords": act.ownWords, "otherMinLength": otherAtLeast})
}

func query(r *http.Request, name string) string { return strings.TrimSpace(r.URL.Query().Get(name)) }

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ─── The library ─────────────────────────────────────────────────────────────

type version struct {
	ID          string `json:"id"`
	CountryName string `json:"countryName"`
}

type entry struct {
	ID              string   `json:"id"`
	Code            string   `json:"code"`
	Label           string   `json:"label"`
	MerchantMessage *string  `json:"merchantMessage"`
	IsActive        bool     `json:"isActive"`
	AppliesTo       []string `json:"appliesTo"`
	// OtherUses are actions that take no reason from the library today. They are
	// kept as they are when the reason is saved.
	OtherUses   []string `json:"otherUses"`
	CountryID   *string  `json:"countryId"`
	CountryName *string  `json:"countryName"`
	// ReplacesPlatformID: this is a country's version of that platform reason.
	ReplacesPlatformID *string `json:"replacesPlatformId"`
	// CountryVersions: this platform reason is replaced in these countries.
	CountryVersions      []version  `json:"countryVersions"`
	CanManage            bool       `json:"canManage"`
	CanAddCountryVersion bool       `json:"canAddCountryVersion"`
	CreatedAt            httpx.Time `json:"createdAt"`
	UpdatedAt            httpx.Time `json:"updatedAt"`
}

type country struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// may is where and what the admin may write.
type may struct {
	CreateGlobal  bool     `json:"canCreateGlobal"`
	CreateCountry *country `json:"canCreateCountry"`
	// Actions are those whose reasons they may write.
	Actions []string `json:"authorableActions"`
}

func (h *Handlers) may(ctx context.Context, a admin) (may, error) {
	out := may{Actions: []string{}}
	if !a.writes() {
		return out, nil
	}
	for _, n := range asked() {
		if a.governs([]string{n}) {
			out.Actions = append(out.Actions, n)
		}
	}
	if len(out.Actions) == 0 {
		return out, nil
	}
	out.CreateGlobal = a.scope.IsGlobal()
	if ids := a.scope.CountryIDs(); !a.scope.IsGlobal() && a.scope.IsCountryWide() && len(ids) > 0 {
		names, err := h.Countries.CountryNames(ctx, h.Store.DB, ids[:1])
		if err != nil {
			return out, err
		}
		out.CreateCountry = &country{ids[0], names[ids[0]]}
	}
	return out, nil
}

func (h *Handlers) present(ctx context.Context, a admin, m may, rows []sqlc.AdminActionReason) ([]entry, map[string]sqlc.SharingCodesRow, error) {
	codes := make([]string, len(rows))
	for i, r := range rows {
		codes[i] = r.Code
	}
	sharing, err := h.Store.Q.SharingCodes(ctx, codes)
	if err != nil {
		return nil, nil, err
	}
	platform, ids := map[string]sqlc.SharingCodesRow{}, []string{}
	for _, s := range sharing {
		if !s.CountryId.Valid {
			platform[s.Code] = s
		} else {
			ids = append(ids, s.CountryId.String)
		}
	}
	names, err := h.Countries.CountryNames(ctx, h.Store.DB, ids)
	if err != nil {
		return nil, nil, err
	}
	out := []entry{}
	for _, r := range rows {
		e := entry{ID: r.ID, Code: r.Code, Label: r.Label, MerchantMessage: ptr(r.Description.String), IsActive: r.IsActive, AppliesTo: []string{}, OtherUses: []string{},
			CountryID: ptr(r.CountryId.String), CountryVersions: []version{}, CreatedAt: httpx.Time(r.CreatedAt.Time), UpdatedAt: httpx.Time(r.UpdatedAt.Time),
			CanManage: a.writes() && a.reach(r.CountryId.String) == nil && a.governs(r.AppliesTo)}
		for _, n := range r.AppliesTo {
			if actions[n].asked {
				e.AppliesTo = append(e.AppliesTo, n)
			} else {
				e.OtherUses = append(e.OtherUses, n)
			}
		}
		if r.CountryId.Valid {
			e.CountryName = ptr(names[r.CountryId.String])
			if p, ok := platform[r.Code]; ok {
				e.ReplacesPlatformID = &p.ID
			}
			out = append(out, e)
			continue
		}
		e.CanAddCountryVersion = m.CreateCountry != nil && a.governs(r.AppliesTo)
		for _, s := range sharing {
			if s.Code != r.Code || !s.CountryId.Valid || !a.reads(s.CountryId.String) {
				continue
			}
			e.CountryVersions = append(e.CountryVersions, version{s.ID, names[s.CountryId.String]})
			if m.CreateCountry != nil && m.CreateCountry.ID == s.CountryId.String {
				e.CanAddCountryVersion = false
			}
		}
		out = append(out, e)
	}
	return out, platform, nil
}

func number(r *http.Request, name string, or, most int) (int, error) {
	v := query(r, name)
	if v == "" {
		return or, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, httpx.Validation(httpx.FieldError{Field: name, Message: "must be a number from 1"})
	}
	return min(n, most), nil
}

// List: GET /api/admin/v1/action-reasons: the reasons that something can be
// justified by today, switched-off ones too, so that one can be found again.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx, a := r.Context(), adminOf(r)
	page, err := number(r, "page", 1, 1_000_000)
	if err != nil {
		return err
	}
	size, err := number(r, "pageSize", 20, 100)
	if err != nil {
		return err
	}
	p := sqlc.LibraryParams{Actions: asked(), Countries: a.countries(), CountryID: query(r, "countryId"), Action: query(r, "action"), Search: query(r, "search"),
		PageSize: int32(size), PageOffset: int32((page - 1) * size)} //nolint:gosec // bounded above
	if p.Action != "" && !actions[p.Action].asked {
		return refuse(http.StatusBadRequest, "INVALID_ACTION", "Unknown action")
	}
	if p.CountryID != "" && !a.reads(p.CountryID) {
		return errCountry
	}
	found, err := h.Store.Q.Library(ctx, p)
	if err != nil {
		return err
	}
	rows, total := []sqlc.AdminActionReason{}, int64(0)
	for _, x := range found {
		rows, total = append(rows, x.AdminActionReason), x.Total
	}
	m, err := h.may(ctx, a)
	if err != nil {
		return err
	}
	out, _, err := h.present(ctx, a, m, rows)
	if err != nil {
		return err
	}
	return httpx.OK(w, struct {
		Reasons    []entry `json:"reasons"`
		Total      int64   `json:"total"`
		Page       int     `json:"page"`
		PageSize   int     `json:"pageSize"`
		TotalPages int64   `json:"totalPages"`
		may
	}{out, total, page, size, max(1, (total+int64(size)-1)/int64(size)), m})
}

// Get: GET /api/admin/v1/action-reasons/{reasonId}
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	return h.show(w, r, http.StatusOK, r.PathValue("reasonId"))
}

type compared struct {
	ID              string  `json:"id"`
	Label           string  `json:"label"`
	MerchantMessage *string `json:"merchantMessage"`
}

func (h *Handlers) show(w http.ResponseWriter, r *http.Request, status int, id string) error {
	ctx, a := r.Context(), adminOf(r)
	row, err := h.Store.Q.ReasonByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.CountryId.Valid && !a.reads(row.CountryId.String) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	m, err := h.may(ctx, a)
	if err != nil {
		return err
	}
	out, platform, err := h.present(ctx, a, m, []sqlc.AdminActionReason{row})
	if err != nil {
		return err
	}
	view := struct {
		entry
		// Platform is what a country's version replaces, to compare the words.
		Platform *compared `json:"platform"`
		may
	}{entry: out[0], may: m}
	if p, ok := platform[row.Code]; ok && row.CountryId.Valid {
		view.Platform = &compared{p.ID, p.Label, ptr(p.Description.String)}
	}
	return httpx.Success(w, status, "", view)
}

// ─── Writing ─────────────────────────────────────────────────────────────────

type body struct {
	Label       *string   `json:"label"`
	Description *string   `json:"description"`
	AppliesTo   *[]string `json:"appliesTo"`
	// CountryID: a country's own reason; without one, the platform's.
	CountryID string `json:"countryId"`
	// Code is only for a country's version: the platform reason it replaces.
	Code              string      `json:"code"`
	IsActive          *bool       `json:"isActive"`
	ExpectedUpdatedAt *httpx.Time `json:"expectedUpdatedAt"`
}

func (b *body) Validate() []httpx.FieldError {
	var errs []httpx.FieldError
	text := func(field string, v *string, most int) {
		if v == nil {
			return
		}
		if *v = strings.TrimSpace(*v); *v == "" || len([]rune(*v)) > most {
			errs = append(errs, httpx.FieldError{Field: field, Message: "is required, at most " + strconv.Itoa(most) + " characters"})
		}
	}
	text("label", b.Label, 120)
	// Without one the reason could justify nothing.
	text("description", b.Description, mostText)
	if b.AppliesTo != nil {
		slices.Sort(*b.AppliesTo)
		if *b.AppliesTo = slices.Compact(*b.AppliesTo); len(*b.AppliesTo) == 0 {
			errs = append(errs, httpx.FieldError{Field: "appliesTo", Message: "choose at least one action"})
		}
	}
	b.CountryID, b.Code = strings.TrimSpace(b.CountryID), strings.TrimSpace(b.Code)
	return errs
}

// configures refuses actions that take no reason, and any the admin could not
// take themselves: whoever writes the words must govern every use of them.
func (a admin) configures(chosen, all []string) error {
	for _, n := range chosen {
		if !actions[n].asked {
			return refuse(http.StatusBadRequest, "UNKNOWN_REASON_ACTION", "Unknown reason action: "+n)
		}
	}
	if !a.governs(all) {
		return refuse(http.StatusForbidden, "REASON_ACTION_FORBIDDEN", "You can only configure reasons for actions you are permitted to take")
	}
	return nil
}

func facts(r sqlc.AdminActionReason) map[string]any {
	return map[string]any{"code": r.Code, "countryId": ptr(r.CountryId.String), "label": r.Label, "description": r.Description.String, "appliesTo": r.AppliesTo, "isActive": r.IsActive}
}

// Create: POST /api/admin/v1/action-reasons
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.Label == nil || b.Description == nil || b.AppliesTo == nil {
		return refuse(http.StatusBadRequest, "MISSING_FIELDS", "label, description and appliesTo are required")
	}
	ctx, a, now, id := r.Context(), adminOf(r), h.now(), ""
	if err := a.configures(*b.AppliesTo, *b.AppliesTo); err != nil {
		return err
	}
	if strings.EqualFold(b.Code, Other) {
		return refuse(http.StatusBadRequest, "RESERVED_REASON_CODE", `"OTHER" is reserved for the exception path`)
	}
	if err := a.reach(b.CountryID); err != nil {
		return err
	}
	if b.CountryID != "" {
		names, err := h.Countries.CountryNames(ctx, h.Store.DB, []string{b.CountryID})
		if err != nil {
			return err
		}
		if _, ok := names[b.CountryID]; !ok {
			return errCountry
		}
	}
	err := h.Store.Write(ctx, func(tx store.Tx) error {
		if err := tx.LockCodes(ctx); err != nil {
			return err
		}
		code, err := newCode(ctx, tx, b)
		if err != nil {
			return err
		}
		row, err := tx.InsertReason(ctx, sqlc.InsertReasonParams{Code: code, Label: *b.Label, Description: store.Text(*b.Description), AppliesTo: *b.AppliesTo,
			CountryID: store.Text(b.CountryID), Now: store.TS(now)})
		if err != nil {
			return err
		}
		id = row.ID
		return tx.Audit(ctx, a.id, "admin_action_reason.created", id, map[string]any{"after": facts(row)}, now)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusCreated, id)
}

// newCode is made from the name, except for a country's version of a platform
// reason: sharing its code is what makes it replace that one.
func newCode(ctx context.Context, tx store.Tx, b body) (string, error) {
	if b.Code == "" {
		base := codeOf(*b.Label)
		// A longer base gives up its end to the number: look from what always stays.
		found, err := tx.CodesFrom(ctx, base[:min(len(base), mostCode-6)])
		taken := map[string]bool{}
		for _, c := range found {
			taken[c] = true
		}
		return free(base, taken), err
	}
	sharing, err := tx.SharingCodes(ctx, []string{b.Code})
	if err != nil {
		return "", err
	}
	if b.CountryID == "" || !slices.ContainsFunc(sharing, func(s sqlc.SharingCodesRow) bool { return !s.CountryId.Valid }) {
		return "", refuse(http.StatusBadRequest, "CODE_IS_SYSTEM_GENERATED", "Reason codes are generated by the system. Only a country version names a code: the platform reason it replaces.")
	}
	if slices.ContainsFunc(sharing, func(s sqlc.SharingCodesRow) bool { return s.CountryId.String == b.CountryID }) {
		return "", refuse(http.StatusConflict, "DUPLICATE_REASON", "This country already has its own version of that reason")
	}
	return b.Code, nil
}

// Update: PATCH /api/admin/v1/action-reasons/{reasonId}. What was decided with it
// keeps the words of the day.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	var b body
	if err := httpx.DecodeValid(w, r, &b); err != nil {
		return err
	}
	if b.Code != "" || b.CountryID != "" {
		return refuse(http.StatusBadRequest, "UNSUPPORTED_FIELD", "A reason keeps its code and its country")
	}
	if b.ExpectedUpdatedAt == nil {
		return refuse(http.StatusBadRequest, "MISSING_FIELDS", "expectedUpdatedAt is required: the version you were looking at.")
	}
	ctx, a, now, id := r.Context(), adminOf(r), h.now(), r.PathValue("reasonId")
	err := h.Store.Write(ctx, func(tx store.Tx) error {
		was, err := tx.ReasonForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && was.CountryId.Valid && !a.reads(was.CountryId.String) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if err := a.reach(was.CountryId.String); err != nil {
			return err
		}
		next, chosen := was, []string{}
		if b.AppliesTo != nil {
			chosen = *b.AppliesTo
			next.AppliesTo = slices.Clone(chosen)
			for _, n := range was.AppliesTo {
				if !actions[n].asked {
					next.AppliesTo = append(next.AppliesTo, n)
				}
			}
		}
		if err := a.configures(chosen, append(slices.Clone(was.AppliesTo), next.AppliesTo...)); err != nil {
			return err
		}
		if !time.Time(*b.ExpectedUpdatedAt).Equal(was.UpdatedAt.Time) {
			return errChanged
		}
		if b.Label != nil {
			next.Label = *b.Label
		}
		if b.Description != nil {
			next.Description = store.Text(*b.Description)
		}
		if b.IsActive != nil {
			next.IsActive = *b.IsActive
		}
		if next.Label == was.Label && next.Description == was.Description && next.IsActive == was.IsActive && sameSet(next.AppliesTo, was.AppliesTo) {
			return nil
		}
		row, err := tx.UpdateReason(ctx, sqlc.UpdateReasonParams{ID: id, Label: next.Label, Description: next.Description, AppliesTo: next.AppliesTo, IsActive: next.IsActive, Now: store.TS(now)})
		if err != nil {
			return err
		}
		return tx.Audit(ctx, a.id, "admin_action_reason.updated", id, map[string]any{"before": facts(was), "after": facts(row)}, now)
	})
	if err != nil {
		return err
	}
	return h.show(w, r, http.StatusOK, id)
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}
