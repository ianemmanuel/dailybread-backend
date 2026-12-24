// Package ports is what Compliance needs from outside: the interfaces other
// modules answer (wired in internal/app) and the types they speak. Compliance
// never imports Merchant Management.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/objectstore"
)

// Application is a merchant or outlet application, as its owner (Merchant
// Management) answers about it.
type Application struct {
	Kind store.Kind
	ID   string
	// Name is the business or outlet it is for.
	Name   string
	Status string
	// MerchantID is an outlet application's merchant, OutletID the outlet a
	// reassessment is about; "" otherwise.
	MerchantID, OutletID string
	Facts                rules.Facts
	// Submitted: a reviewer has been sent it at least once.
	Submitted bool
	// SubmissionID is its latest submission.
	SubmissionID string
}

// Editable reports whether its applicant may change it.
func (a Application) Editable() bool { return a.Status == "DRAFT" || a.Status == "NEEDS_REVISION" }

// Applications is Merchant Management's answer about applications. Its
// refusals are the API's own errors. db is the caller's transaction whenever
// lock is set.
type Applications interface {
	// Applicant is the login's own current merchant application.
	Applicant(ctx context.Context, db store.DB, merchantUserID string, lock bool) (Application, error)
	// OutletApplication is an outlet application of the acting merchant.
	OutletApplication(ctx context.Context, db store.DB, merchantID, id string, lock bool) (Application, error)
	// Reviewing locks an application for a document decision, and refuses
	// unless the admin may review it, holds it, and it is under review.
	Reviewing(ctx context.Context, tx pgx.Tx, admin *iam.Actor, kind store.Kind, id string) (Application, error)
	// Visible is an application in the admin's scope (404 otherwise).
	Visible(ctx context.Context, db store.DB, admin *iam.Actor, kind store.Kind, id string, lock bool) (Application, error)
	// Open pages the applications under way (submitted, under review, sent
	// back), by id.
	Open(ctx context.Context, db store.DB, kind store.Kind, afterID string, limit int) ([]Application, error)
}

var (
	// ErrMerchantNotFound: no such merchant (or it is deleted).
	ErrMerchantNotFound = errors.New("compliance: merchant not found")
	// ErrOutletNotFound: no such outlet (or it is deleted).
	ErrOutletNotFound = errors.New("compliance: outlet not found")
	// ErrCountryNotFound: no such country.
	ErrCountryNotFound = errors.New("compliance: country not found")
)

// Merchant is what Merchant Management says of one merchant.
type Merchant struct {
	ID, ApplicationID, Name, Email, CountryID, TypeID, Status string
	CreatedAt                                                 time.Time
}

// Outlet is what it says of one outlet, with its merchant.
type Outlet struct {
	ID, Name, Address, CityID, FormatID, Status string
	CreatedAt                                   time.Time
	Merchant                                    Merchant
}

// Lookup asks which of these merchants and outlets are in a scope.
type Lookup struct {
	MerchantIDs, OutletIDs []string
	// CountryIDs are the countries to stay in; nil is every one.
	CountryIDs []string
	// MerchantID keeps one merchant's outlets; "" is any.
	MerchantID string
	// Live leaves out the deleted ones.
	Live bool
}

// BusinessType is a business type's name, and whether it can still be chosen.
type BusinessType struct {
	Name string
	Live bool
}

// Merchants is Merchant Management's answer about its merchants and outlets,
// always on the caller's connection. Compliance reads neither table itself
// (docs/table-ownership.md).
type Merchants interface {
	// SettleMerchant and SettleOutlet lock a subject, then read it: what is
	// decided from the facts is written before anybody changes them. An
	// outlet's merchant is held first. Lock order, everywhere: application,
	// merchant, outlets by id, documents, cases.
	SettleMerchant(ctx context.Context, tx pgx.Tx, id string) (Merchant, error)
	SettleOutlet(ctx context.Context, tx pgx.Tx, id string) (Outlet, error)
	// Merchant and Outlet read a subject and lock nothing.
	Merchant(ctx context.Context, db store.DB, id string) (Merchant, error)
	Outlet(ctx context.Context, db store.DB, id string) (Outlet, error)
	// Lookup answers the ids that are in the scope, with their names.
	Lookup(ctx context.Context, db store.DB, q Lookup) ([]Merchant, []Outlet, error)
	// OutletIDs are a merchant's live outlets, by id.
	OutletIDs(ctx context.Context, db store.DB, merchantID string) ([]string, error)
	// Page pages the live subjects of a kind, by id.
	Page(ctx context.Context, db store.DB, kind store.Kind, afterID string, limit int) ([]string, error)
	// BusinessTypes and OperatingFormats name them; an unknown one is absent.
	BusinessTypes(ctx context.Context, db store.DB, ids []string) (map[string]BusinessType, error)
	OperatingFormats(ctx context.Context, db store.DB, ids []string) (map[string]string, error)
	// OutletApproval is the latest approved application of an outlet and when it
	// was approved; "" when it has none (it is older than applications).
	OutletApproval(ctx context.Context, db store.DB, outletID string) (applicationID string, at time.Time, err error)
	// CountReached counts the live merchants and outlets with these facts, an
	// empty one meaning any: for kind MERCHANT the merchants and all their
	// outlets, for OUTLET the outlets and their merchants.
	CountReached(ctx context.Context, db store.DB, kind store.Kind, f rules.Facts) (merchants, outlets int, err error)
}

// Country is what Geography says of one country.
type Country struct {
	ID, Name string
	// Timezone is where its days end: when a document or a visit is due.
	Timezone string
	// InspectionPolicy says which outlets need one (NONE, MEAL_PLAN_ONLY, ALL).
	InspectionPolicy string
}

// Countries is Geography's answer about countries and cities, always on the
// caller's connection. Compliance reads neither table itself.
type Countries interface {
	// Country is one country; ErrCountryNotFound when there is none.
	Country(ctx context.Context, db store.DB, id string) (Country, error)
	// CountryIDBySlug: ErrCountryNotFound when there is none.
	CountryIDBySlug(ctx context.Context, db store.DB, slug string) (string, error)
	// CountryNames and CityNames name them; an unknown one is absent.
	CountryNames(ctx context.Context, db store.DB, ids []string) (map[string]string, error)
	CityNames(ctx context.Context, db store.DB, ids []string) (map[string]string, error)
	CityInCountry(ctx context.Context, db store.DB, cityID, countryID string) (bool, error)
}

// PayoutProofs is Finance's answer about the documents that prove a payout
// account, on the caller's connection. Their types are catalogued here; the
// proofs, and what they decide, are Finance's.
type PayoutProofs interface {
	// PayoutProofsOfTypes counts the proofs of each document type, whatever their
	// state. A type without any is absent.
	PayoutProofsOfTypes(ctx context.Context, db store.DB, documentTypeIDs []string) (map[string]int, error)
}

// Suspensions are Merchant Management's suspension records with source
// COMPLIANCE. Both are idempotent, run in the caller's transaction, record
// who caused them, and answer whether anything changed.
type Suspensions interface {
	Apply(ctx context.Context, tx pgx.Tx, kind store.Kind, id, reason string, actor store.Actor, now time.Time) (bool, error)
	Lift(ctx context.Context, tx pgx.Tx, kind store.Kind, id, reason string, actor store.Actor, now time.Time) (bool, error)
}

// Policies are the merchant app's route gates (Merchant Management's roles).
// They admit a merchant that only Compliance suspended: its documents are how
// it gets back.
type Policies struct {
	// Applicant admits a login that may apply.
	Applicant auth.Policy
	// Documents admits who manages the merchant's documents; OutletDocuments
	// and Outlets also require the outlet in the path to be in their scope.
	Documents       auth.Policy
	OutletDocuments func(pathKey string) auth.Policy
	Outlets         func(pathKey string) auth.Policy
	// OutletApplications admits who applies for outlets.
	OutletApplications auth.Policy
}

// Admins answers who may be handed work, and names (IAM).
type Admins interface {
	AdminsHolding(ctx context.Context, key iam.PermissionKey, countryID string) ([]iam.AdminRef, error)
	// AdminsHoldingIn is the one to use inside a transaction: it takes no second
	// connection from the pool.
	AdminsHoldingIn(ctx context.Context, tx pgx.Tx, key iam.PermissionKey, countryID string) ([]iam.AdminRef, error)
	AdminStandingFor(ctx context.Context, adminID string, key iam.PermissionKey, countryID string) (iam.AdminRef, iam.AdminStanding, error)
	AdminNames(ctx context.Context, ids []string) (map[string]string, error)
}

// Objects is the private object storage.
type Objects interface {
	Enabled() bool
	PresignPutSized(ctx context.Context, key, contentType string, size int64) (string, error)
	PresignView(ctx context.Context, key string, ttl time.Duration) (string, error)
	Head(ctx context.Context, key string) (objectstore.Object, error)
	Get(ctx context.Context, key, etag string, limit int64) ([]byte, error)
	CopyIfMatch(ctx context.Context, from, etag, to, contentType string) (string, error)
	Delete(ctx context.Context, key string) error
}
