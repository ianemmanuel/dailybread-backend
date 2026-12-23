package state

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// ClearanceDocument is one document that decides an outlet's clearance.
type ClearanceDocument struct {
	DocumentTypeID string `json:"documentTypeId"`
	Name           string `json:"name"`
	Status         string `json:"status"`
}

// Verdict is an outlet's clearance at an instant.
type Verdict struct {
	Status string `json:"status"`
	// Documents are the outlet's own required ones, and any of its merchant's
	// that stop it now.
	Documents  []ClearanceDocument `json:"documents"`
	Inspection InspectionVerdict   `json:"inspection"`
}

// InspectionVerdict says whether the outlet's premises inspection stands, and
// if it is needed and does not, why.
type InspectionVerdict struct {
	Required bool    `json:"required"`
	Valid    bool    `json:"valid"`
	Blocker  *string `json:"blocker"`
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

// ClearanceOf serves GET /internal/v1/compliance/outlets/{outletId}/clearance,
// the live verdict, for the Express reads that still show it (Part 4 retires
// them). It writes nothing.
func (v *Service) ClearanceOf(w http.ResponseWriter, r *http.Request) error {
	s, err := v.Outlet(r.Context(), v.Store.DB(), r.PathValue("outletId"), time.Now().UTC())
	if errors.Is(err, ErrOutletNotFound) {
		return httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Outlet not found")
	}
	if err != nil {
		return err
	}
	out := s.Verdict()
	if out.Inspection, err = v.inspection(r.Context(), s); err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Clearance fetched", out)
}

func (v *Service) inspection(ctx context.Context, s *State) (InspectionVerdict, error) {
	i := s.Inspection
	out := InspectionVerdict{Required: i.Policy != "NONE", Valid: i.Valid}
	if !out.Required || out.Valid {
		return out, nil
	}
	why := "INSPECTION_REQUIRED"
	switch next, err := v.Store.Q.ActiveInspection(ctx, s.OutletID); {
	case err == nil:
		why = "INSPECTION_" + next.Status // SCHEDULED, IN_PROGRESS
	case !errors.Is(err, pgx.ErrNoRows):
		return out, err
	case i.Status == "FAILED":
		why = "INSPECTION_FAILED"
	case i.Status != "":
		why = "INSPECTION_EXPIRED"
	}
	out.Blocker = &why
	return out, nil
}
