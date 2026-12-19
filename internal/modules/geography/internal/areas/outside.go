package areas

// Outlets left outside (Go ADR-0003 §5.1, decision 7; geography slice 9). An
// outlet that an area's boundary change or retirement leaves outside every
// authorized area is not deleted or suspended: it simply has no effective
// capability. Geography reports that geographic outcome (the event, in the
// change's own transaction, and the derived list below) and leaves every
// merchant or outlet consequence to Merchant Management. Outlet points come
// from Merchant Management through OutletLocations, which Geography declares
// and internal/app wires; Geography never reads or writes Outlet.
//
//	GET /api/admin/v1/geography/outlets-outside   OutletsOutside (settings:geography:read)

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// OutletLocations is what Geography reads from Merchant Management: the
// outlets (not deleted) of merchants registered in the given countries, with
// their points.
type OutletLocations interface {
	OutletLocations(ctx context.Context, countryIDs []string) ([]merchant.OutletLocation, error)
}

// TopicOutletsLeftOutside is ADR-0003 §9's left-outside event.
const TopicOutletsLeftOutside = "geography.outlets.left_outside"

// OutletsLeftOutside is its payload: ids only. Key = the area id.
type OutletsLeftOutside struct {
	AreaID       string   `json:"areaId"`
	CountryID    string   `json:"countryId"`
	Action       string   `json:"action"` // boundary_changed | retired
	ActorAdminID string   `json:"actorAdminId"`
	RevisionID   string   `json:"revisionId"`
	OutletIDs    []string `json:"outletIds"`
}

// AcknowledgeOutletsLeftOutside is the topic's handler until a consumer
// exists (ADR-0003 §9: an unhandled topic is dead-lettered).
func AcknowledgeOutletsLeftOutside(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
	logger.FromContext(ctx).Info(TopicOutletsLeftOutside+" acknowledged (no consumer yet)", "outboxId", d.ID, "areaId", d.Key)
	return nil
}

// candidates are the outlet points of the area's country, read before the
// write when the area is authorized (only an authorized area covers an outlet
// in the sense of decision 7). nil: no detection (a draft, or no reader).
//
// They are read outside the write's transaction: Merchant Management owns the
// rows and Express writes them concurrently. An outlet created during the
// write is missed by the event, never by the list, which is derived.
func (h *Handlers) candidates(ctx context.Context, a store.Area) ([]store.Located, error) {
	if h.Outlets == nil || StateOf(a) != StateAuthorized {
		return nil, nil
	}
	ls, err := h.Outlets.OutletLocations(ctx, []string{a.CountryID})
	if err != nil {
		return nil, err
	}
	out := make([]store.Located, len(ls))
	for i, l := range ls {
		out[i] = store.Located{ID: l.ID, Latitude: l.Latitude, Longitude: l.Longitude}
	}
	return out, nil
}

// leftOutside runs inside the write: covered before mutate, outside after.
type leftOutside struct {
	candidates []store.Located
	covered    []store.Located
}

func (l *leftOutside) before(ctx context.Context, tx *store.AreaTx, areaID string) error {
	if len(l.candidates) == 0 {
		return nil
	}
	ids, err := tx.CoveredByArea(ctx, areaID, l.candidates)
	if err != nil {
		return err
	}
	in := make(map[string]bool, len(ids))
	for _, id := range ids {
		in[id] = true
	}
	for _, c := range l.candidates {
		if in[c.ID] {
			l.covered = append(l.covered, c)
		}
	}
	return nil
}

func (l *leftOutside) after(ctx context.Context, tx *store.AreaTx) ([]string, error) {
	if len(l.covered) == 0 {
		return nil, nil
	}
	return tx.OutsideEveryArea(ctx, l.covered)
}

// ---- the list -------------------------------------------------------------------

// OutsideHandlers serves the outlets-outside list.
type OutsideHandlers struct {
	Store   *store.MerchantGeo
	Outlets OutletLocations
}

type outsideOutletJSON struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	MerchantID   string  `json:"merchantId"`
	MerchantName string  `json:"merchantName"`
	CountryID    string  `json:"countryId"`
	CityID       string  `json:"cityId"`
	Latitude     float64 `json:"latitude"`
	Longitude    float64 `json:"longitude"`
}

// OutletsOutside serves GET …/geography/outlets-outside: the outlets (not
// deleted) in the viewer's scope that no authorized, non-retired area covers
// now. Derived on every request, never stored. GLOBAL sees every country,
// COUNTRY its own; a MARKET or invalid scope is 404: an outlet outside every
// area is in no market (slice 13).
func (h *OutsideHandlers) OutletsOutside(w http.ResponseWriter, r *http.Request) error {
	v := viewerOf(r)
	if v.none || v.market {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Not found")
	}
	countries := v.scope.CountryIDs
	if v.scope.Global {
		var err error
		if countries, err = h.Store.CountryIDs(r.Context()); err != nil {
			return err
		}
	}
	ls, err := h.Outlets.OutletLocations(r.Context(), countries)
	if err != nil {
		return err
	}
	ps := make([]store.Located, len(ls))
	for i, l := range ls {
		ps[i] = store.Located{ID: l.ID, Latitude: l.Latitude, Longitude: l.Longitude}
	}
	ids, err := h.Store.OutsideEveryArea(r.Context(), ps)
	if err != nil {
		return err
	}
	outside := make(map[string]bool, len(ids))
	for _, id := range ids {
		outside[id] = true
	}
	out := []outsideOutletJSON{}
	for _, l := range ls {
		if outside[l.ID] && v.covers(l.CountryID) {
			out = append(out, outsideOutletJSON{ID: l.ID, Name: l.Name, MerchantID: l.MerchantID, MerchantName: l.MerchantName,
				CountryID: l.CountryID, CityID: l.CityID, Latitude: l.Latitude, Longitude: l.Longitude})
		}
	}
	return httpx.OK(w, struct {
		Outlets []outsideOutletJSON `json:"outlets"`
	}{out})
}
