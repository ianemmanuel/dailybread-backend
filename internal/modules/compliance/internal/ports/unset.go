package ports

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
)

var errUnset = errors.New("compliance: a module it depends on is not wired")

// Unset stands in for Merchants, Countries and PayoutProofs until internal/app wires them:
// every question fails, so nothing is ever cleared for want of an answer.
type Unset struct{}

var (
	_ Merchants = Unset{}
	_ Countries = Unset{}

	_ PayoutProofs = Unset{}
)

func (Unset) SettleMerchant(context.Context, pgx.Tx, string) (Merchant, error) {
	return Merchant{}, errUnset
}
func (Unset) SettleOutlet(context.Context, pgx.Tx, string) (Outlet, error) { return Outlet{}, errUnset }
func (Unset) Merchant(context.Context, store.DB, string) (Merchant, error) {
	return Merchant{}, errUnset
}
func (Unset) Outlet(context.Context, store.DB, string) (Outlet, error) { return Outlet{}, errUnset }
func (Unset) Lookup(context.Context, store.DB, Lookup) ([]Merchant, []Outlet, error) {
	return nil, nil, errUnset
}
func (Unset) OutletIDs(context.Context, store.DB, string) ([]string, error) { return nil, errUnset }
func (Unset) Page(context.Context, store.DB, store.Kind, string, int) ([]string, error) {
	return nil, errUnset
}
func (Unset) BusinessTypes(context.Context, store.DB, []string) (map[string]BusinessType, error) {
	return nil, errUnset
}
func (Unset) OperatingFormats(context.Context, store.DB, []string) (map[string]string, error) {
	return nil, errUnset
}
func (Unset) OutletApproval(context.Context, store.DB, string) (string, time.Time, error) {
	return "", time.Time{}, errUnset
}
func (Unset) CountReached(context.Context, store.DB, store.Kind, rules.Facts) (int, int, error) {
	return 0, 0, errUnset
}
func (Unset) Country(context.Context, store.DB, string) (Country, error) { return Country{}, errUnset }
func (Unset) CountryIDBySlug(context.Context, store.DB, string) (string, error) {
	return "", errUnset
}
func (Unset) CountryNames(context.Context, store.DB, []string) (map[string]string, error) {
	return nil, errUnset
}
func (Unset) CityNames(context.Context, store.DB, []string) (map[string]string, error) {
	return nil, errUnset
}
func (Unset) CityInCountry(context.Context, store.DB, string, string) (bool, error) {
	return false, errUnset
}
func (Unset) PayoutProofsOfTypes(context.Context, store.DB, []string) (map[string]int, error) {
	return nil, errUnset
}
