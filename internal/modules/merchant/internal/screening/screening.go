// Package screening is what an outlet shows customers in its own words, checked
// before they see it: its name and bio, and what its profile says in place of
// its merchant's. All of it shares the outlet's one review, so every change
// that touches any of it judges all of it again; judging a part would clear
// what another part was flagged for.
package screening

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/moderation"
)

// Why an outlet is flagged, besides moderation's impersonation and duplicate
// display name.
const (
	InappropriateName        = "INAPPROPRIATE_NAME"
	InappropriateDescription = "INAPPROPRIATE_DESCRIPTION"
	DuplicateNameInCity      = "DUPLICATE_NAME_IN_CITY"
	DuplicateCoordinates     = "DUPLICATE_COORDINATES"
)

// proximityDegrees is the "same place" box: 0.00045 degrees, about 50 m (Express).
const proximityDegrees = 0.00045

// Subject is the outlet as it is about to be. ID is "" before it exists.
type Subject struct {
	ID, MerchantID, CityID, Name string
	Bio                          pgtype.Text
	Latitude, Longitude          float64
}

// Flags are the reasons an outlet needs a person's review; none is approval.
// They never refuse a save.
func Flags(ctx context.Context, q *sqlc.Queries, s Subject) ([]string, error) {
	var flags []string
	add := func(f string) {
		if !slices.Contains(flags, f) {
			flags = append(flags, f)
		}
	}
	screen := func(name, about, more string) {
		for _, hit := range moderation.ScreenText(moderation.Field{Name: "name", Value: name},
			moderation.Field{Name: "about", Value: about}, moderation.Field{Name: "more", Value: more}) {
			if hit.Field == "name" {
				add(InappropriateName)
			} else {
				add(InappropriateDescription)
			}
		}
	}
	screen(s.Name, s.Bio.String, "")
	if s.ID != "" {
		p, err := q.OutletProfileForScreening(ctx, s.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			screen(p.DisplayName.String, p.Tagline.String, p.Description.String)
			if p.DisplayName.Valid && moderation.CheckImpersonation(p.DisplayName.String) != nil {
				add(moderation.ReasonImpersonation)
			}
			if p.NameTaken {
				add(moderation.ReasonDuplicateName)
			}
		}
	}
	dup, err := q.DuplicateOutletNameInCity(ctx, sqlc.DuplicateOutletNameInCityParams{MerchantID: s.MerchantID, CityID: s.CityID, Name: s.Name, ExcludeID: s.ID})
	if err != nil {
		return nil, err
	}
	if dup {
		add(DuplicateNameInCity)
	}
	near, err := q.NearbyOutlet(ctx, sqlc.NearbyOutletParams{MerchantID: s.MerchantID, ExcludeID: s.ID, Latitude: s.Latitude, Longitude: s.Longitude, Degrees: proximityDegrees})
	if err != nil {
		return nil, err
	}
	if near {
		add(DuplicateCoordinates)
	}
	return flags, nil
}

// Status is the review the flags put an outlet in.
func Status(flags []string) sqlc.OutletReviewStatus {
	if len(flags) > 0 {
		return sqlc.OutletReviewStatusFLAGGED
	}
	return sqlc.OutletReviewStatusAUTOAPPROVED
}

// Again judges an outlet whose profile text has just changed, in the same
// transaction. The caller holds the outlet. Like any other edit it supersedes
// an earlier decision, a rejection included.
func Again(ctx context.Context, tx *store.Tx, outletID, merchantID string, now time.Time) error {
	o, err := tx.Q.OutletOwnedForUpdate(ctx, sqlc.OutletOwnedForUpdateParams{ID: outletID, MerchantID: merchantID})
	if err != nil {
		return err
	}
	flags, err := Flags(ctx, tx.Q, Subject{ID: o.ID, MerchantID: o.MerchantId, CityID: o.CityId, Name: o.Name, Bio: o.Bio, Latitude: o.Latitude, Longitude: o.Longitude})
	if err != nil {
		return err
	}
	at := o.FlaggedAt
	if len(flags) > 0 {
		at = store.TS(now)
	}
	if err := store.Stale(tx.Q.SetOutletReview(ctx, sqlc.SetOutletReviewParams{ID: o.ID, ReviewStatus: Status(flags), FlagReasons: append([]string{}, flags...), FlaggedAt: at, Now: store.TS(now)})); err != nil {
		return err
	}
	if len(flags) == 0 {
		return nil
	}
	return tx.Audit(ctx, store.System, "outlet.flagged", "Outlet", o.ID,
		map[string]any{"after": map[string]any{"flagReasons": flags}}, map[string]any{"context": "profile_changed"}, now)
}
