// Package subjects is what Merchant Management answers Compliance about its
// merchants and outlets, in process: the facts the rules depend on, the lock a
// settlement holds, and the names the ERP's lists show. Everything is read on
// the caller's connection.
package subjects

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
)

var (
	// ErrMerchantNotFound: no such merchant (or it is deleted).
	ErrMerchantNotFound = errors.New("merchant: no such merchant")
	// ErrOutletNotFound: no such outlet (or it, or its merchant, is deleted).
	ErrOutletNotFound = errors.New("merchant: no such outlet")
)

// Merchant is a merchant's facts.
type Merchant struct {
	ID, ApplicationID, Name, Email, CountryID, TypeID, Status string
	CreatedAt                                                 time.Time
}

// Outlet is an outlet's facts, with its merchant's.
type Outlet struct {
	ID, Name, Address, CityID, FormatID, Status string
	CreatedAt                                   time.Time
	Merchant                                    Merchant
}

// LockMerchant locks the merchant's row (FOR UPDATE).
//
// Lock order, everywhere: application, merchant, outlets by id, documents,
// cases.
func LockMerchant(ctx context.Context, tx store.PgTx, id string) error {
	_, err := sqlc.New(tx).LockMerchantSubject(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMerchantNotFound
	}
	return err
}

// LockOutlet holds the outlet's merchant (FOR KEY SHARE), then locks the
// outlet's row (FOR UPDATE).
func LockOutlet(ctx context.Context, tx store.PgTx, id string) error {
	q := sqlc.New(tx)
	_, err := q.ShareOutletMerchant(ctx, id)
	if err == nil {
		_, err = q.LockOutletSubject(ctx, id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOutletNotFound
	}
	return err
}

// MerchantForSettlement locks a merchant, then reads it. Two statements: under
// READ COMMITTED one that waited for the lock would answer with what it saw
// before it.
func MerchantForSettlement(ctx context.Context, tx store.PgTx, id string) (Merchant, error) {
	if err := LockMerchant(ctx, tx, id); err != nil {
		return Merchant{}, err
	}
	return MerchantByID(ctx, tx, id)
}

// OutletForSettlement is MerchantForSettlement for an outlet.
func OutletForSettlement(ctx context.Context, tx store.PgTx, id string) (Outlet, error) {
	if err := LockOutlet(ctx, tx, id); err != nil {
		return Outlet{}, err
	}
	return OutletByID(ctx, tx, id)
}

// MerchantByID reads a merchant without locking it.
func MerchantByID(ctx context.Context, db store.DB, id string) (Merchant, error) {
	ms, err := merchants(ctx, db, []string{id}, Query{Live: true})
	if err != nil {
		return Merchant{}, err
	}
	if len(ms) == 0 {
		return Merchant{}, ErrMerchantNotFound
	}
	return ms[0], nil
}

// OutletByID reads an outlet without locking it.
func OutletByID(ctx context.Context, db store.DB, id string) (Outlet, error) {
	os, err := outlets(ctx, db, []string{id}, Query{Live: true})
	if err != nil {
		return Outlet{}, err
	}
	if len(os) == 0 {
		return Outlet{}, ErrOutletNotFound
	}
	return os[0], nil
}

// Query narrows a lookup by ids to what the asker may see.
type Query struct {
	MerchantIDs, OutletIDs []string
	// CountryIDs are the countries to stay in; nil is every one.
	CountryIDs []string
	// MerchantID keeps one merchant's outlets; "" is any.
	MerchantID string
	// Live leaves out the deleted ones.
	Live bool
}

// Lookup answers which of the ids are in the query's scope, with their facts.
func Lookup(ctx context.Context, db store.DB, q Query) ([]Merchant, []Outlet, error) {
	ms, err := merchants(ctx, db, q.MerchantIDs, q)
	if err != nil {
		return nil, nil, err
	}
	os, err := outlets(ctx, db, q.OutletIDs, q)
	return ms, os, err
}

func merchants(ctx context.Context, db store.DB, ids []string, q Query) ([]Merchant, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := sqlc.New(db).MerchantSubjects(ctx, sqlc.MerchantSubjectsParams{Ids: ids, CountryIds: q.CountryIDs, DeletedToo: !q.Live})
	out := make([]Merchant, len(rows))
	for i, m := range rows {
		out[i] = Merchant{ID: m.ID, ApplicationID: m.ApplicationId, Name: m.LegalBusinessName, Email: m.BusinessEmail, CountryID: m.CountryId,
			TypeID: m.MerchantTypeId, Status: m.Status, CreatedAt: m.CreatedAt.Time}
	}
	return out, err
}

func outlets(ctx context.Context, db store.DB, ids []string, q Query) ([]Outlet, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := sqlc.New(db).OutletSubjects(ctx, sqlc.OutletSubjectsParams{Ids: ids, MerchantID: store.Text(q.MerchantID), CountryIds: q.CountryIDs, DeletedToo: !q.Live})
	out := make([]Outlet, len(rows))
	for i, o := range rows {
		out[i] = Outlet{ID: o.ID, Name: o.Name, Address: o.AddressLine1, CityID: o.CityId, FormatID: o.OperatingFormatId.String, Status: o.Status, CreatedAt: o.CreatedAt.Time,
			Merchant: Merchant{ID: o.MerchantId, ApplicationID: o.ApplicationId, Name: o.LegalBusinessName, Email: o.BusinessEmail, CountryID: o.CountryId,
				TypeID: o.MerchantTypeId, Status: o.MerchantStatus, CreatedAt: o.MerchantCreatedAt.Time}}
	}
	return out, err
}

// OutletIDs are a merchant's outlets, by id: the order they are locked in.
func OutletIDs(ctx context.Context, db store.DB, merchantID string) ([]string, error) {
	return sqlc.New(db).OutletIDsOfMerchant(ctx, merchantID)
}

// Listed is an outlet as another module's screens name it.
type Listed struct{ ID, Name, Address, Status string }

// Outlets are a merchant's outlets, the main one first.
func Outlets(ctx context.Context, db store.DB, merchantID string) ([]Listed, error) {
	rows, err := sqlc.New(db).ListedOutlets(ctx, merchantID)
	out := make([]Listed, len(rows))
	for i, r := range rows {
		out[i] = Listed{ID: r.ID, Name: r.Name, Address: r.Address, Status: r.Status}
	}
	return out, err
}

// UserEmails are the emails of merchant users, by id: they have no other name.
func UserEmails(ctx context.Context, db store.DB, ids []string) (map[string]string, error) {
	rows, err := sqlc.New(db).MerchantUserEmails(ctx, ids)
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Email
	}
	return out, err
}

// MerchantPage pages the live merchants' ids, OutletPage the live outlets'.
func MerchantPage(ctx context.Context, db store.DB, afterID string, limit int) ([]string, error) {
	return sqlc.New(db).MerchantIDPage(ctx, sqlc.MerchantIDPageParams{AfterID: afterID, PageSize: int32(limit)}) //nolint:gosec // a page
}

// OutletPage: see MerchantPage.
func OutletPage(ctx context.Context, db store.DB, afterID string, limit int) ([]string, error) {
	return sqlc.New(db).OutletIDPage(ctx, sqlc.OutletIDPageParams{AfterID: afterID, PageSize: int32(limit)}) //nolint:gosec // a page
}

// BusinessType is a business type's name, and whether it can still be chosen.
type BusinessType struct {
	Name string
	Live bool
}

// BusinessTypes are the types with these ids; one that does not exist is absent.
func BusinessTypes(ctx context.Context, db store.DB, ids []string) (map[string]BusinessType, error) {
	out := map[string]BusinessType{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := sqlc.New(db).BusinessTypesByID(ctx, ids)
	for _, r := range rows {
		out[r.ID] = BusinessType{Name: r.Name, Live: r.Live}
	}
	return out, err
}

// OperatingFormats names the formats with these ids; one that does not exist
// is absent.
func OperatingFormats(ctx context.Context, db store.DB, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := sqlc.New(db).OperatingFormatNames(ctx, ids)
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, err
}

// OutletApproval is an outlet's latest approved application and when it was
// approved; "" for an outlet older than applications.
func OutletApproval(ctx context.Context, db store.DB, outletID string) (string, time.Time, error) {
	r, err := sqlc.New(db).OutletApproval(ctx, store.Text(outletID))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, nil
	}
	return r.ID, r.ReviewedAt.Time, err
}

// Facts say whom a requirement is for; an empty one is any.
type Facts struct{ CountryID, CityID, MerchantTypeID, FormatID string }

// CountReached counts the live merchants and outlets with the facts: the
// merchants and all their outlets, or with ofOutlets the outlets and their
// merchants.
func CountReached(ctx context.Context, db store.DB, ofOutlets bool, f Facts) (merchants, outlets int, err error) {
	r, err := sqlc.New(db).CountReached(ctx, sqlc.CountReachedParams{CountryID: f.CountryID, MerchantTypeID: store.Text(f.MerchantTypeID), Outlets: ofOutlets,
		CityID: store.Text(f.CityID), OperatingFormatID: store.Text(f.FormatID)})
	return int(r.Merchants), int(r.Outlets), err
}
