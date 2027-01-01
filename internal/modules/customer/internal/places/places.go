// Package places is a customer's saved addresses and the markets they chose: reading
// and changing them (docs/customer/customer.md). Where a point is, and whether
// customers are served there, is Geography's to say.
package places

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/session"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Audit actions. They say which market, and never what an address says or where it is.
const (
	ActionAddressSaved    = "customer_address.created"
	ActionAddressChanged  = "customer_address.updated"
	ActionAddressRemoved  = "customer_address.deleted"
	ActionAddressDefault  = "customer_address.default_set"
	ActionMarketChosen    = "customer_market.chosen"
	ActionMarketDefault   = "customer_market.default_set"
	ActionMarketRemoved   = "customer_market.removed"
	statusCountryNotOpen  = "COUNTRY_NOT_OPEN"
	mostAddresses         = 20
	savedMsg, alreadySaid = "Address saved", "You already have this address saved"
)

var (
	errNoAddress = httpx.NewError(http.StatusNotFound, "ADDRESS_NOT_FOUND", "Address not found.")
	errNoMarket  = httpx.NewError(http.StatusNotFound, "MARKET_NOT_FOUND", "Market not found.")
	errTooMany   = httpx.NewError(http.StatusBadRequest, "TOO_MANY_ADDRESSES", "You have reached the maximum number of saved addresses. Remove one first.")
	errOutside   = httpx.NewError(http.StatusBadRequest, "OUTSIDE_COVERAGE", "We do not deliver anywhere near that spot yet, so it cannot be saved as a delivery address.")
	errNoDefault = httpx.NewError(http.StatusConflict, "ADDRESS_OUTSIDE_MARKETS", "That address is no longer inside a market we operate in, so it cannot be a default.")
	errVersion   = httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "expectedUpdatedAt is required: the version you were looking at.")
	errChanged   = httpx.NewError(http.StatusConflict, "ADDRESS_CHANGED", "This address changed since you opened it. Look at it again before you save.")
	errSame      = httpx.NewError(http.StatusConflict, "ADDRESS_ALREADY_SAVED", "You already have another address saved exactly like this one.")
	errInUse     = httpx.NewError(http.StatusConflict, "MARKET_HAS_ADDRESSES", "You still have addresses saved in this city. Remove them first.")
)

// Handlers serve the Customer App.
type Handlers struct {
	Store     *store.Store
	Geography session.Geography
	// SupportEmail is who a customer suspended meanwhile is told to ask.
	SupportEmail string
}

// edit is one change to what a customer keeps, on their account's lock.
type edit struct {
	store.Tx
	ctx     context.Context
	account string
	session.Kept
	// places are all their addresses, and the new pin.
	places session.Places
}

// change runs fn with the account locked, so that two requests of one customer never
// run together, and answers the book as it is afterwards. Geography is asked once, in
// the same transaction, and the answer is made of that: what was committed is never
// reported as a failure.
func (h *Handlers) change(r *http.Request, pin *geography.EvalPoint, fn func(*edit) error) (book session.Book, err error) {
	ctx := r.Context()
	me, _ := iam.ActorFrom(ctx)
	err = h.Store.Write(ctx, func(t store.Tx) error {
		a, err := t.LockAccount(ctx, me.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return iam.CustomerRefusal("", h.SupportEmail)
		}
		if err != nil {
			return err
		}
		// Suspended or deleted since the request was let in.
		if err = iam.CustomerRefusal(string(a.Status), h.SupportEmail); err != nil {
			return err
		}
		e := &edit{Tx: t, ctx: ctx, account: a.ID}
		if e.Kept, err = session.Read(ctx, t.DB, a.ID); err != nil {
			return err
		}
		points := e.Points()
		if pin != nil {
			points = append(points, *pin)
		}
		if e.places, err = session.Locate(ctx, t.DB, h.Geography, points); err != nil {
			return err
		}
		if err = fn(e); err != nil {
			return err
		}
		now, err := session.Read(ctx, t.DB, a.ID)
		if err != nil {
			return err
		}
		book = session.Compose(now, e.places)
		return nil
	})
	return book, err
}

func (e *edit) record(action, entity, id, areaID string, fields []string) error {
	a := store.Audit{Action: action, About: id, Entity: entity, CustomerID: e.account, Metadata: map[string]any{"marketplaceAreaId": areaID}}
	if fields != nil {
		a.Changes = map[string]any{"fields": fields}
	}
	return e.Record(e.ctx, a)
}

func (e *edit) address(id string) (sqlc.AddressRowsRow, error) {
	for _, a := range e.Addresses {
		if a.ID == id {
			return a, nil
		}
	}
	return sqlc.AddressRowsRow{}, errNoAddress // somebody else's too
}

func (e *edit) market(areaID string) (sqlc.MarketRowsRow, bool) {
	for _, m := range e.Markets {
		if m.MarketplaceAreaId == areaID {
			return m, true
		}
	}
	return sqlc.MarketRowsRow{}, false
}

// same is another of the customer's addresses that says the same of the same point.
func (e *edit) same(d draft, butID string) (string, bool) {
	for _, a := range e.Addresses {
		if a.ID != butID && session.PointOf(a) == d.at && writtenOn(a) == d.written {
			return a.ID, true
		}
	}
	return "", false
}

// served is the market and the country of a new pin. This is the only place an address
// is refused for where it is: inside an open market one is saved whatever its zone or a
// restriction says, because those pass.
func (e *edit) served(d draft) (areaID, countryID string, err error) {
	s, m := e.places.Of(d.at), e.places.Listed(d.at)
	if s.CountryID == nil || s.Status == statusCountryNotOpen || m == nil {
		return "", "", errOutside
	}
	if d.country != "" && d.country != *s.CountryID {
		return "", "", errMismatch
	}
	return m.ID, *s.CountryID, nil
}

// prefer makes an address the default of the market it is in.
func (e *edit) prefer(addressID, areaID string) error {
	if m, ok := e.market(areaID); ok && m.DefaultAddressId.String == addressID {
		return nil
	}
	if err := e.SetMarketAddress(e.ctx, sqlc.SetMarketAddressParams{AccountID: e.account, AreaID: areaID, AddressID: store.Text(addressID)}); err != nil {
		return err
	}
	return e.record(ActionAddressDefault, store.EntityAddress, addressID, areaID, nil)
}

// leave takes an address out of every market but the one it is in now ("" for none),
// and removes those that were only there for it.
func (e *edit) leave(a sqlc.AddressRowsRow, now string) error {
	left := []string{e.places.Area(session.PointOf(a))}
	for _, m := range e.Markets {
		if m.DefaultAddressId.String == a.ID {
			left = append(left, m.MarketplaceAreaId)
		}
	}
	if err := e.ClearMarketAddress(e.ctx, sqlc.ClearMarketAddressParams{AccountID: e.account, AddressID: a.ID, ExceptArea: now}); err != nil {
		return err
	}
	for _, areaID := range left {
		if areaID == "" || areaID == now || e.inUse(areaID, a.ID) {
			continue
		}
		if err := e.RemoveUnchosenMarket(e.ctx, sqlc.RemoveUnchosenMarketParams{AccountID: e.account, AreaID: areaID}); err != nil {
			return err
		}
	}
	return nil
}

// inUse: an address other than butID is in the market.
func (e *edit) inUse(areaID, butID string) bool {
	return slices.ContainsFunc(e.Addresses, func(a sqlc.AddressRowsRow) bool {
		return a.ID != butID && e.places.Area(session.PointOf(a)) == areaID
	})
}

// ─── Addresses ───────────────────────────────────────────────────────────────

func answer(w http.ResponseWriter, status int, msg string, b session.Book, id string) error {
	for _, a := range b.Addresses {
		if a.ID == id {
			return httpx.Success(w, status, msg, a)
		}
	}
	return errNoAddress
}

// List: GET /api/customer/v1/addresses.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	me, _ := iam.ActorFrom(ctx)
	kept, err := session.Read(ctx, h.Store.DB, me.ID)
	if err != nil {
		return err
	}
	places, err := session.Locate(ctx, h.Store.DB, h.Geography, kept.Points())
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Addresses fetched", session.Compose(kept, places).Addresses)
}

// Create: POST /api/customer/v1/addresses. One that is already there is answered as it
// is (200), not saved twice.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) error {
	var in body
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	d, err := in.draft()
	if err != nil {
		return err
	}
	id, status, msg := "", http.StatusCreated, savedMsg
	book, err := h.change(r, &d.at, func(e *edit) error {
		if had, ok := e.same(d, ""); ok {
			id, status, msg = had, http.StatusOK, alreadySaid
			if m := e.places.Listed(d.at); d.isDefault && m != nil {
				return e.prefer(id, m.ID)
			}
			return nil
		}
		areaID, countryID, err := e.served(d)
		if err != nil {
			return err
		}
		if len(e.Addresses) >= mostAddresses {
			return errTooMany
		}
		id, err = e.InsertAddress(e.ctx, sqlc.InsertAddressParams{AccountID: e.account, Label: store.Text(d.label), AddressLine1: d.line1, AddressLine2: store.Text(d.line2),
			City: d.city, PostalCode: store.Text(d.postalCode), CountryID: countryID, Latitude: d.at.Latitude, Longitude: d.at.Longitude, DeliveryInstructions: store.Text(d.instructions)})
		if err != nil {
			return err
		}
		if err = e.record(ActionAddressSaved, store.EntityAddress, id, areaID, nil); err != nil {
			return err
		}
		return e.enter(id, areaID, d.isDefault)
	})
	if err != nil {
		return err
	}
	return answer(w, status, msg, book, id)
}

// enter puts an address in the market it was saved in, or moved to.
func (e *edit) enter(addressID, areaID string, preferred bool) error {
	if err := e.EnterMarket(e.ctx, sqlc.EnterMarketParams{AccountID: e.account, AreaID: areaID, AddressID: store.Text(addressID)}); err != nil || !preferred {
		return err
	}
	return e.prefer(addressID, areaID)
}

// Update: PUT /api/customer/v1/addresses/{id} {…, expectedUpdatedAt}: the whole address
// as it is to be. Where it is is looked at again only when the pin moves, so an address
// can be corrected after its market closed.
func (h *Handlers) Update(w http.ResponseWriter, r *http.Request) error {
	var in body
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if in.ExpectedUpdatedAt == nil {
		return errVersion
	}
	d, err := in.draft()
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	book, err := h.change(r, &d.at, func(e *edit) error {
		a, err := e.address(id)
		if err != nil {
			return err
		}
		if httpx.Time(a.UpdatedAt.Time).String() != in.ExpectedUpdatedAt.String() {
			return errChanged
		}
		areaID, countryID, moved := e.places.Area(d.at), a.CountryId, session.PointOf(a) != d.at
		if moved {
			if areaID, countryID, err = e.served(d); err != nil {
				return err
			}
		} else if d.country != "" && d.country != countryID {
			return errMismatch
		}
		fields := writtenOn(a).changes(d.written)
		if moved {
			fields = append(fields, "location")
		}
		if len(fields) > 0 {
			if _, twice := e.same(d, a.ID); twice {
				return errSame
			}
			if err = e.UpdateAddress(e.ctx, sqlc.UpdateAddressParams{ID: a.ID, AccountID: e.account, Label: store.Text(d.label), AddressLine1: d.line1, AddressLine2: store.Text(d.line2),
				City: d.city, PostalCode: store.Text(d.postalCode), CountryID: countryID, Latitude: d.at.Latitude, Longitude: d.at.Longitude, DeliveryInstructions: store.Text(d.instructions)}); err != nil {
				return err
			}
			if err = e.record(ActionAddressChanged, store.EntityAddress, a.ID, areaID, fields); err != nil {
				return err
			}
		}
		if moved && areaID != e.places.Area(session.PointOf(a)) {
			if err = e.leave(a, areaID); err != nil {
				return err
			}
			return e.enter(a.ID, areaID, d.isDefault)
		}
		if m := e.places.Listed(d.at); d.isDefault && m != nil {
			return e.prefer(a.ID, m.ID)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return answer(w, http.StatusOK, "Address updated", book, id)
}

// Delete: DELETE /api/customer/v1/addresses/{id}. It is gone for good: whatever needs
// an address later keeps its own copy.
func (h *Handlers) Delete(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	_, err := h.change(r, nil, func(e *edit) error {
		a, err := e.address(id)
		if err != nil {
			return err
		}
		if err = e.leave(a, ""); err != nil {
			return err
		}
		if err = e.DeleteAddress(e.ctx, sqlc.DeleteAddressParams{ID: a.ID, AccountID: e.account}); err != nil {
			return err
		}
		return e.record(ActionAddressRemoved, store.EntityAddress, a.ID, e.places.Area(session.PointOf(a)), nil)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Address removed", map[string]string{"id": id})
}

// SetDefault: PATCH /api/customer/v1/addresses/{id}/default: the default of the market
// it is in. Every other market keeps its own.
func (h *Handlers) SetDefault(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	book, err := h.change(r, nil, func(e *edit) error {
		a, err := e.address(id)
		if err != nil {
			return err
		}
		m := e.places.Listed(session.PointOf(a))
		if m == nil {
			return errNoDefault
		}
		return e.prefer(a.ID, m.ID)
	})
	if err != nil {
		return err
	}
	return answer(w, http.StatusOK, "Default address set", book, id)
}

// ─── Markets ─────────────────────────────────────────────────────────────────

type markets struct {
	Markets           []session.Market `json:"markets"`
	DefaultMarketSlug *string          `json:"defaultMarketSlug"`
}

// Choose: PUT /api/customer/v1/markets/{slug} {isDefault?}: the customer says the market
// is one of theirs. It is where they land from then on, unless they set a default, which
// only isDefault moves. Looking at a city is no reason to call this.
func (h *Handlers) Choose(w http.ResponseWriter, r *http.Request) error {
	var in body
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	isDefault := isTrue(in.IsDefault)
	return h.onMarket(w, r, "Market selected", func(e *edit, areaID string) error {
		was, _ := e.market(areaID)
		if isDefault {
			if err := e.ClearDefaultMarket(e.ctx, sqlc.ClearDefaultMarketParams{AccountID: e.account, ExceptArea: areaID}); err != nil {
				return err
			}
		}
		id, err := e.ChooseMarket(e.ctx, sqlc.ChooseMarketParams{AccountID: e.account, AreaID: areaID, IsDefault: isDefault})
		if err != nil {
			return err
		}
		if !was.ChosenAt.Valid {
			if err = e.record(ActionMarketChosen, store.EntityMarket, id, areaID, nil); err != nil {
				return err
			}
		}
		if isDefault && !was.IsDefault {
			return e.record(ActionMarketDefault, store.EntityMarket, id, areaID, nil)
		}
		return nil
	})
}

// Remove: DELETE /api/customer/v1/markets/{slug}. One that is not theirs is already
// removed.
func (h *Handlers) Remove(w http.ResponseWriter, r *http.Request) error {
	return h.onMarket(w, r, "Market removed", func(e *edit, areaID string) error {
		if e.inUse(areaID, "") {
			return errInUse
		}
		was, ok := e.market(areaID)
		if !ok {
			return nil
		}
		if err := e.RemoveMarket(e.ctx, sqlc.RemoveMarketParams{AccountID: e.account, AreaID: areaID}); err != nil || !was.ChosenAt.Valid {
			return err
		}
		return e.record(ActionMarketRemoved, store.EntityMarket, was.ID, areaID, nil)
	})
}

func (h *Handlers) onMarket(w http.ResponseWriter, r *http.Request, msg string, do func(e *edit, areaID string) error) error {
	book, err := h.change(r, nil, func(e *edit) error {
		areaID := e.places.BySlug(r.PathValue("slug"))
		if areaID == "" {
			return errNoMarket
		}
		return do(e, areaID)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, msg, markets{book.Markets, book.DefaultMarketSlug})
}
