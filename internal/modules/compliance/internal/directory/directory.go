// Package directory names the merchants and outlets of Compliance's lists. A
// list first finds the subjects of its own rows, then asks Merchant Management
// which of them are in the admin's scope and what they are called, and only
// then filters, sorts and pages its rows with those names.
package directory

import (
	"context"
	"slices"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
)

// Book is what was found: the subjects outside the scope are not in it.
type Book struct {
	Merchants map[string]ports.Merchant
	Outlets   map[string]ports.Outlet
	// Countries names the merchants' countries.
	Countries map[string]string
}

// Open looks the subjects up. An outlet brings its merchant along.
func Open(ctx context.Context, db store.DB, m ports.Merchants, c ports.Countries, q ports.Lookup) (Book, error) {
	b := Book{Merchants: map[string]ports.Merchant{}, Outlets: map[string]ports.Outlet{}}
	ms, os, err := m.Lookup(ctx, db, q)
	if err != nil {
		return b, err
	}
	for _, x := range ms {
		b.Merchants[x.ID] = x
	}
	for _, x := range os {
		b.Outlets[x.ID], b.Merchants[x.Merchant.ID] = x, x.Merchant
	}
	var countries []string
	for _, x := range b.Merchants {
		if !slices.Contains(countries, x.CountryID) {
			countries = append(countries, x.CountryID)
		}
	}
	b.Countries, err = c.CountryNames(ctx, db, countries)
	return b, err
}

// Within is an admin's countries (nil: every one) narrowed to one, when one is
// asked for. One they do not cover leaves nothing, never everything.
func Within(countries []string, countryID string) []string {
	switch {
	case countryID == "":
		return countries
	case countries == nil || slices.Contains(countries, countryID):
		return []string{countryID}
	}
	return []string{}
}

// Columns are the names a query sorts and searches by, as parallel arrays.
type Columns struct {
	MerchantIDs, MerchantNames                []string
	OutletIDs, OutletNames, OutletMerchantIDs []string
	OutletMerchantNames                       []string
}

// Columns lists the book.
func (b Book) Columns() Columns {
	c := Columns{MerchantIDs: []string{}, MerchantNames: []string{}, OutletIDs: []string{}, OutletNames: []string{}, OutletMerchantIDs: []string{}, OutletMerchantNames: []string{}}
	for _, m := range b.Merchants {
		c.MerchantIDs, c.MerchantNames = append(c.MerchantIDs, m.ID), append(c.MerchantNames, m.Name)
	}
	for _, o := range b.Outlets {
		c.OutletIDs, c.OutletNames = append(c.OutletIDs, o.ID), append(c.OutletNames, o.Name)
		c.OutletMerchantIDs, c.OutletMerchantNames = append(c.OutletMerchantIDs, o.Merchant.ID), append(c.OutletMerchantNames, o.Merchant.Name)
	}
	return c
}
