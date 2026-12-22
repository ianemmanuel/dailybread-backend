package merchants

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// The ERP's merchant account directory (merchant PLAN 1.6): list, export and
// one account, in the shapes the Express backend served so the ERP is
// unchanged. What belongs to Compliance (documents, expiry issues) and
// Finance (payout accounts, risk flags) is not read here: the ERP asks the
// Express backend for those until their modules move.
//
// Out-of-scope reads are 404, never 403: a MARKET admin has no merchant
// accounts (country-wide data is a COUNTRY admin's), and another country's
// admin cannot tell a merchant exists.

const (
	exportRowLimit  = 5000
	defaultPageSize = 20
	maxPageSize     = 100
)

var validStatus = map[string]bool{"ACTIVE": true, "SUSPENDED": true, "BANNED": true}

var errCountryNotFound = httpx.NewError(http.StatusNotFound, "COUNTRY_NOT_FOUND", "Country not found")

// scopeCountries is the country filter of an admin's scope: nil for every
// country, otherwise the countries it covers (empty for a MARKET scope).
func scopeCountries(s iam.Scope) []string {
	if s.IsGlobal() {
		return nil
	}
	ids := s.CountryIDs()
	if ids == nil {
		ids = []string{}
	}
	return ids
}

type accountQuery struct {
	status, countryRef, search, merchantTypeID string
	bannedOnly                                 bool
	sort                                       string
	ascending                                  bool
	page, pageSize                             int
}

func parseAccountQuery(r *http.Request) (accountQuery, error) {
	v := r.URL.Query()
	q := accountQuery{
		status: v.Get("status"), countryRef: v.Get("countrySlug"), search: strings.TrimSpace(v.Get("search")),
		merchantTypeID: v.Get("merchantTypeId"), bannedOnly: v.Get("bannedOnly") == "true",
		sort: v.Get("sort"), ascending: v.Get("dir") == "asc", page: 1, pageSize: defaultPageSize,
	}
	var fields []httpx.FieldError
	if q.status != "" && !validStatus[q.status] {
		fields = append(fields, httpx.FieldError{Field: "status", Message: "must be ACTIVE, SUSPENDED or BANNED"})
	}
	if q.sort != "legalBusinessName" && q.sort != "status" {
		q.sort = "createdAt"
	}
	if s := v.Get("page"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 1 {
			q.page = n
		}
	}
	if s := v.Get("pageSize"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 1 {
			q.pageSize = min(n, maxPageSize)
		}
	}
	if len(fields) > 0 {
		return q, httpx.Validation(fields...)
	}
	return q, nil
}

func opt(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

// resolve turns the country filter into an id inside the scope (404 when it
// is unknown or outside it, the same answer).
func (h *Handlers) resolveCountry(r *http.Request, q accountQuery, scope []string) (pgtype.Text, error) {
	if q.countryRef == "" {
		return pgtype.Text{}, nil
	}
	id, err := h.Store.Q.CountryIDByRefInScope(r.Context(), sqlc.CountryIDByRefInScopeParams{Ref: q.countryRef, CountryIds: scope})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.Text{}, errCountryNotFound
	}
	return opt(id), err
}

func (q accountQuery) filters(scope []string, country pgtype.Text) sqlc.CountMerchantAccountsParams {
	return sqlc.CountMerchantAccountsParams{
		CountryIds: scope, CountryID: country, Status: opt(q.status), MerchantTypeID: opt(q.merchantTypeID),
		BannedOnly: q.bannedOnly, Search: opt(q.search),
	}
}

// account is the merchant account row as the ERP receives it.
type account struct {
	ID                    string      `json:"id"`
	UserID                *string     `json:"userId"`
	MerchantTypeID        string      `json:"merchantTypeId"`
	OtherMerchantType     *string     `json:"otherMerchantType"`
	Status                string      `json:"status"`
	ApplicationID         string      `json:"applicationId"`
	CountryID             string      `json:"countryId"`
	LegalBusinessName     string      `json:"legalBusinessName"`
	BusinessEmail         string      `json:"businessEmail"`
	BusinessPhone         string      `json:"businessPhone"`
	CompanyRegNumber      *string     `json:"companyRegNumber"`
	TaxRegistrationNumber *string     `json:"taxRegistrationNumber"`
	TaxIDType             *string     `json:"taxIdType"`
	OwnerFirstName        string      `json:"ownerFirstName"`
	OwnerLastName         string      `json:"ownerLastName"`
	OwnerPhone            *string     `json:"ownerPhone"`
	OwnerEmail            *string     `json:"ownerEmail"`
	BusinessAddress       string      `json:"businessAddress"`
	AddressLine2          *string     `json:"addressLine2"`
	PostalCode            *string     `json:"postalCode"`
	AddressVerified       bool        `json:"addressVerified"`
	SuspensionReason      *string     `json:"suspensionReason"`
	DeactivatedAt         *httpx.Time `json:"deactivatedAt"`
	DeletedAt             *httpx.Time `json:"deletedAt"`
	SuspendedAt           *httpx.Time `json:"suspendedAt"`
	SuspensionUntil       *httpx.Time `json:"suspensionUntil"`
	CreatedAt             httpx.Time  `json:"createdAt"`
	UpdatedAt             httpx.Time  `json:"updatedAt"`
	NextPayoutDate        *httpx.Time `json:"nextPayoutDate"`
	PayoutSchedule        string      `json:"payoutSchedule"`
	PayoutHoldPlacedAt    *httpx.Time `json:"payoutHoldPlacedAt"`
	PayoutHoldPlacedBy    *string     `json:"payoutHoldPlacedBy"`
	PayoutHoldReason      *string     `json:"payoutHoldReason"`
	PayoutHoldStatus      string      `json:"payoutHoldStatus"`
	CommissionRateBps     *int32      `json:"commissionRateBps"`
	LegalEntityID         *string     `json:"legalEntityId"`
	BannedAt              *httpx.Time `json:"bannedAt"`
	BanReason             *string     `json:"banReason"`
}

type named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code,omitempty"`
	Slug string `json:"slug,omitempty"`
}

type outletCount struct {
	Outlets int32 `json:"outlets"`
}

type listAccount struct {
	account
	Country      named `json:"country"`
	MerchantType named `json:"merchantType"`
	User         *struct {
		IsBanned bool `json:"isBanned"`
	} `json:"user"`
	Count outletCount `json:"_count"`
}

func ts(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

func txt(t pgtype.Text) *string { return ptr(t) }

func int4(i pgtype.Int4) *int32 {
	if !i.Valid {
		return nil
	}
	return &i.Int32
}

func fromList(m sqlc.ListMerchantAccountsRow) listAccount {
	a := listAccount{
		account: account{
			ID: m.ID, UserID: txt(m.UserId), MerchantTypeID: m.MerchantTypeId, OtherMerchantType: txt(m.OtherMerchantType),
			Status: m.Status, ApplicationID: m.ApplicationId, CountryID: m.CountryId, LegalBusinessName: m.LegalBusinessName,
			BusinessEmail: m.BusinessEmail, BusinessPhone: m.BusinessPhone, CompanyRegNumber: txt(m.CompanyRegNumber),
			TaxRegistrationNumber: txt(m.TaxRegistrationNumber), TaxIDType: txt(m.TaxIdType), OwnerFirstName: m.OwnerFirstName,
			OwnerLastName: m.OwnerLastName, OwnerPhone: txt(m.OwnerPhone), OwnerEmail: txt(m.OwnerEmail),
			BusinessAddress: m.BusinessAddress, AddressLine2: txt(m.AddressLine2), PostalCode: txt(m.PostalCode),
			AddressVerified: m.AddressVerified, SuspensionReason: txt(m.SuspensionReason), DeactivatedAt: ts(m.DeactivatedAt),
			DeletedAt: ts(m.DeletedAt), SuspendedAt: ts(m.SuspendedAt), SuspensionUntil: ts(m.SuspensionUntil),
			CreatedAt: httpx.Time(m.CreatedAt.Time), UpdatedAt: httpx.Time(m.UpdatedAt.Time), NextPayoutDate: ts(m.NextPayoutDate),
			PayoutSchedule: m.PayoutSchedule, PayoutHoldPlacedAt: ts(m.PayoutHoldPlacedAt), PayoutHoldPlacedBy: txt(m.PayoutHoldPlacedBy),
			PayoutHoldReason: txt(m.PayoutHoldReason), PayoutHoldStatus: m.PayoutHoldStatus, CommissionRateBps: int4(m.CommissionRateBps),
			LegalEntityID: txt(m.LegalEntityId), BannedAt: ts(m.BannedAt), BanReason: txt(m.BanReason),
		},
		Country:      named{ID: m.CountryId, Name: m.CountryName, Code: m.CountryCode},
		MerchantType: named{ID: m.MerchantTypeId, Name: m.MerchantTypeName},
		Count:        outletCount{Outlets: m.OutletCount},
	}
	if m.UserId.Valid {
		a.User = &struct {
			IsBanned bool `json:"isBanned"`
		}{IsBanned: m.UserIsBanned.Valid && m.UserIsBanned.Bool}
	}
	return a
}

func (h *Handlers) listRows(r *http.Request, q accountQuery, scope []string, country pgtype.Text, limit, offset int, sort string, asc bool) ([]sqlc.ListMerchantAccountsRow, error) {
	f := q.filters(scope, country)
	return h.Store.Q.ListMerchantAccounts(r.Context(), sqlc.ListMerchantAccountsParams{
		CountryIds: f.CountryIds, CountryID: f.CountryID, Status: f.Status, MerchantTypeID: f.MerchantTypeID,
		BannedOnly: f.BannedOnly, Search: f.Search, Sort: sort, Ascending: asc,
		RowOffset: int32(offset), RowLimit: int32(limit), //nolint:gosec // bounded by maxPageSize / exportRowLimit
	})
}

// List serves GET /api/admin/v1/merchants/accounts.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	q, err := parseAccountQuery(r)
	if err != nil {
		return err
	}
	scope := scopeCountries(adminOf(r).scope)
	country, err := h.resolveCountry(r, q, scope)
	if err != nil {
		return err
	}
	total, err := h.Store.Q.CountMerchantAccounts(r.Context(), q.filters(scope, country))
	if err != nil {
		return err
	}
	rows, err := h.listRows(r, q, scope, country, q.pageSize, (q.page-1)*q.pageSize, q.sort, q.ascending)
	if err != nil {
		return err
	}
	out := make([]listAccount, 0, len(rows))
	for _, m := range rows {
		out = append(out, fromList(m))
	}
	pages := (int(total) + q.pageSize - 1) / q.pageSize
	return httpx.Success(w, http.StatusOK, "Merchant accounts fetched", map[string]any{
		"accounts": out, "total": total, "page": q.page, "pageSize": q.pageSize, "totalPages": pages,
	})
}

func csvCell(s string) string {
	if strings.ContainsAny(s, "\",\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// commission is "15%": a human percentage, not raw basis points.
func commission(bps *int32) string {
	if bps == nil {
		return ""
	}
	return strconv.FormatFloat(float64(*bps)/100, 'f', -1, 64) + "%"
}

// Export serves GET /api/admin/v1/merchants/accounts/export: the list's own
// filters, at most exportRowLimit rows, newest first.
func (h *Handlers) Export(w http.ResponseWriter, r *http.Request) error {
	q, err := parseAccountQuery(r)
	if err != nil {
		return err
	}
	scope := scopeCountries(adminOf(r).scope)
	country, err := h.resolveCountry(r, q, scope)
	if err != nil {
		return err
	}
	rows, err := h.listRows(r, q, scope, country, exportRowLimit, 0, "createdAt", false)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("Business Name,Business Email,Country,Category,Status,Outlets,Commission Rate,Joined")
	for _, m := range rows {
		status := m.Status
		if m.UserIsBanned.Valid && m.UserIsBanned.Bool {
			status = "BANNED"
		}
		b.WriteString("\r\n")
		b.WriteString(strings.Join([]string{
			csvCell(m.LegalBusinessName), csvCell(m.BusinessEmail), csvCell(m.CountryName), csvCell(m.MerchantTypeName),
			csvCell(status), strconv.Itoa(int(m.OutletCount)), csvCell(commission(int4(m.CommissionRateBps))),
			m.CreatedAt.Time.UTC().Format("2006-01-02"),
		}, ","))
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="merchant-accounts-`+time.Now().UTC().Format("2006-01-02")+`.csv"`)
	w.WriteHeader(http.StatusOK)
	_, err = w.Write([]byte(b.String()))
	return err
}

type detailOutlet struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	AdminStatus  string     `json:"adminStatus"`
	Status       string     `json:"status"`
	ReviewStatus string     `json:"reviewStatus"`
	CityID       string     `json:"cityId"`
	Latitude     float64    `json:"latitude"`
	Longitude    float64    `json:"longitude"`
	AddressLine1 string     `json:"addressLine1"`
	CreatedAt    httpx.Time `json:"createdAt"`
	City         *named     `json:"city"`
}

type openSuspension struct {
	ID       string      `json:"id"`
	Source   string      `json:"source"`
	Reason   string      `json:"reason"`
	StartsAt httpx.Time  `json:"startsAt"`
	EndsAt   *httpx.Time `json:"endsAt"`
}

type detailUser struct {
	IsBanned  bool        `json:"isBanned"`
	BanReason *string     `json:"banReason"`
	BannedAt  *httpx.Time `json:"bannedAt"`
}

// Get serves GET /api/admin/v1/merchants/accounts/{id}: the merchant's own
// data. Documents, compliance issues and payout accounts come from the
// Express backend's /accounts/{id}/operations (Compliance and Finance).
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a := adminOf(r)
	m, err := h.Store.Q.AccountForAdminRead(ctx, r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !a.scope.Covers(m.CountryId, "")) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	outs, err := h.Store.Q.AccountOutletsForAdmin(ctx, m.ID)
	if err != nil {
		return err
	}
	suspensions, err := h.Store.Q.OpenSuspensionsOfAccount(ctx, m.ID)
	if err != nil {
		return err
	}
	live, err := h.Sessions.GoLive(ctx, m.ID)
	if err != nil {
		return err
	}
	var legal *LegalEntity
	if m.LegalEntityId.Valid {
		le, err := h.Store.Q.LegalEntityByID(ctx, m.LegalEntityId.String)
		if err != nil {
			return err
		}
		legal = &LegalEntity{ID: le.ID, LegalName: le.LegalName, JurisdictionCountryID: le.JurisdictionCountryId,
			RegistrationNumber: ptr(le.RegistrationNumber), TaxRegistrationNumber: ptr(le.TaxRegistrationNumber),
			CreatedAt: httpx.Time(le.CreatedAt.Time), UpdatedAt: httpx.Time(le.UpdatedAt.Time), Merchants: []LinkedAccount{}}
	}

	acc := account{
		ID: m.ID, UserID: txt(m.UserId), MerchantTypeID: m.MerchantTypeId, OtherMerchantType: txt(m.OtherMerchantType),
		Status: m.Status, ApplicationID: m.ApplicationId, CountryID: m.CountryId, LegalBusinessName: m.LegalBusinessName,
		BusinessEmail: m.BusinessEmail, BusinessPhone: m.BusinessPhone, CompanyRegNumber: txt(m.CompanyRegNumber),
		TaxRegistrationNumber: txt(m.TaxRegistrationNumber), TaxIDType: txt(m.TaxIdType), OwnerFirstName: m.OwnerFirstName,
		OwnerLastName: m.OwnerLastName, OwnerPhone: txt(m.OwnerPhone), OwnerEmail: txt(m.OwnerEmail),
		BusinessAddress: m.BusinessAddress, AddressLine2: txt(m.AddressLine2), PostalCode: txt(m.PostalCode),
		AddressVerified: m.AddressVerified, SuspensionReason: txt(m.SuspensionReason), DeactivatedAt: ts(m.DeactivatedAt),
		DeletedAt: ts(m.DeletedAt), SuspendedAt: ts(m.SuspendedAt), SuspensionUntil: ts(m.SuspensionUntil),
		CreatedAt: httpx.Time(m.CreatedAt.Time), UpdatedAt: httpx.Time(m.UpdatedAt.Time), NextPayoutDate: ts(m.NextPayoutDate),
		PayoutSchedule: m.PayoutSchedule, PayoutHoldPlacedAt: ts(m.PayoutHoldPlacedAt), PayoutHoldPlacedBy: txt(m.PayoutHoldPlacedBy),
		PayoutHoldReason: txt(m.PayoutHoldReason), PayoutHoldStatus: m.PayoutHoldStatus, CommissionRateBps: int4(m.CommissionRateBps),
		LegalEntityID: txt(m.LegalEntityId), BannedAt: ts(m.BannedAt), BanReason: txt(m.BanReason),
	}
	var user *detailUser
	if m.UserId.Valid {
		user = &detailUser{IsBanned: m.UserIsBanned.Valid && m.UserIsBanned.Bool, BanReason: txt(m.UserBanReason), BannedAt: ts(m.UserBannedAt)}
	}
	outlets := make([]detailOutlet, 0, len(outs))
	for _, o := range outs {
		d := detailOutlet{ID: o.ID, Name: o.Name, AdminStatus: o.AdminStatus, Status: o.Status, ReviewStatus: o.ReviewStatus,
			CityID: o.CityId, Latitude: o.Latitude, Longitude: o.Longitude, AddressLine1: o.AddressLine1, CreatedAt: httpx.Time(o.CreatedAt.Time)}
		if o.CityName.Valid {
			d.City = &named{ID: o.CityId, Name: o.CityName.String}
		}
		outlets = append(outlets, d)
	}
	open := make([]openSuspension, 0, len(suspensions))
	for _, s := range suspensions {
		open = append(open, openSuspension{ID: s.ID, Source: s.Source, Reason: s.Reason, StartsAt: httpx.Time(s.StartsAt.Time), EndsAt: ts(s.EndsAt)})
	}
	return httpx.Success(w, http.StatusOK, "Merchant account fetched", detailAccount{
		account: acc, Country: named{ID: m.CountryId, Name: m.CountryName, Code: m.CountryCode, Slug: m.CountrySlug},
		MerchantType: named{ID: m.MerchantTypeId, Name: m.MerchantTypeName},
		Application: struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}{ID: m.ApplicationId, Status: m.ApplicationStatus},
		User: user, Outlets: outlets, Count: outletCount{Outlets: m.OutletCount}, GoLiveStatus: live,
		LegalEntity: legal, OpenSuspensions: open, IdentityReleasedAt: ts(m.IdentityReleasedAt),
	})
}

// detailAccount is the account row with what hangs off it.
type detailAccount struct {
	account
	Country      named `json:"country"`
	MerchantType named `json:"merchantType"`
	Application  struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"application"`
	User            *detailUser          `json:"user"`
	Outlets         []detailOutlet       `json:"outlets"`
	Count           outletCount          `json:"_count"`
	GoLiveStatus    session.GoLiveStatus `json:"goLiveStatus"`
	LegalEntity     *LegalEntity         `json:"legalEntity"`
	OpenSuspensions []openSuspension     `json:"openSuspensions"`
	// IdentityReleasedAt: the ban was overturned, so the business may apply again.
	IdentityReleasedAt *httpx.Time `json:"identityReleasedAt"`
}
