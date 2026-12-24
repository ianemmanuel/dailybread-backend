package state

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
)

// ClearanceDocument is one document that decides an outlet's clearance.
type ClearanceDocument struct {
	DocumentTypeID string
	Name           string
	Status         string
}

// Verdict is an outlet's clearance at an instant.
type Verdict struct {
	Status string
	// Documents are the outlet's own required ones, and any of its merchant's
	// that stop it now.
	Documents  []ClearanceDocument
	Inspection InspectionVerdict
}

// InspectionVerdict says whether the outlet's premises inspection stands, and
// if the country needs one and it does not, why.
type InspectionVerdict struct {
	Valid bool
	// Status is the inspection under way, else the latest outcome; nil without
	// either. ValidUntil is the latest outcome's.
	Status     *string
	ValidUntil *time.Time
	Blocker    *string
}

// Verdict is the outlet's clearance, itemised.
func (s *State) Verdict() Verdict {
	v := Verdict{Status: s.Clearance(), Documents: []ClearanceDocument{}}
	add := func(i Item) {
		st := i.Standing
		v.Documents = append(v.Documents, ClearanceDocument{DocumentTypeID: i.Requirement.DocumentTypeID, Name: i.Requirement.Name, Status: st})
	}
	for _, i := range s.Items {
		if i.Requirement.Required && i.Requirement.Action != rules.Warn {
			add(i)
		}
	}
	if s.Merchant != nil {
		for _, i := range s.Merchant.Items {
			if i.Gates() {
				add(i)
			}
		}
	}
	return v
}

// Recompute settles an outlet in its own transaction and returns its state.
func (v *Service) Recompute(ctx context.Context, outletID string, now time.Time) (*State, error) {
	var out *State
	err := v.Store.Write(ctx, func(tx *store.Tx) (err error) {
		out, err = v.Settle(ctx, tx, store.Outlet, outletID, store.System, now)
		return err
	})
	return out, err
}

// Clearance is an outlet's verdict now with its inspection, read on db. It
// writes nothing.
func (v *Service) Clearance(ctx context.Context, db store.DB, outletID string, now time.Time) (Verdict, error) {
	s, err := v.Outlet(ctx, db, outletID, now)
	if err != nil {
		return Verdict{}, err
	}
	out := s.Verdict()
	out.Inspection, err = inspection(ctx, db, s)
	return out, err
}

func inspection(ctx context.Context, db store.DB, s *State) (InspectionVerdict, error) {
	i := s.Inspection
	out := InspectionVerdict{Valid: i.Valid, ValidUntil: i.ValidUntil}
	if i.Status != "" {
		out.Status = &i.Status
	}
	why := "INSPECTION_REQUIRED"
	switch next, err := sqlc.New(db).ActiveInspection(ctx, s.OutletID); {
	case err == nil:
		out.Status = &next.Status
		why = "INSPECTION_" + next.Status // SCHEDULED, IN_PROGRESS
	case !errors.Is(err, pgx.ErrNoRows):
		return out, err
	case i.Status == "FAILED":
		why = "INSPECTION_FAILED"
	case i.Status != "":
		why = "INSPECTION_EXPIRED"
	}
	if i.Policy != "NONE" && !i.Valid {
		out.Blocker = &why
	}
	return out, nil
}
