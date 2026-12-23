package documents

import (
	"net/http"
	"slices"
	"strings"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

var errNotOpen = refuse(409, "INVALID_STATUS", "Only a submitted application can be judged by new requirements")

type setView struct {
	ID            string              `json:"id"`
	Revision      int                 `json:"revision"`
	Reason        string              `json:"reason"`
	ResolvedAt    httpx.Time          `json:"resolvedAt"`
	Justification *string             `json:"justification"`
	By            *string             `json:"reevaluatedByName"`
	Requirements  []rules.Requirement `json:"requirements"`
}

// RequirementSets: GET …/{id}/requirement-sets: what the application is judged
// by, and was before, and what would change if it were judged by today's rules.
func (h *Handlers) RequirementSets(k store.Kind) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx, a := r.Context(), ports.AdminOf(r)
		app, err := h.Applications.Visible(ctx, h.Store.DB(), a.Actor, k, r.PathValue("id"), false)
		if err != nil {
			return err
		}
		sets, err := applications.Sets(ctx, h.Store.Q, k, app.ID)
		if err != nil {
			return err
		}
		var admins []string
		for _, s := range sets {
			if s.AdminID != nil {
				admins = append(admins, *s.AdminID)
			}
		}
		names, err := h.Admins.AdminNames(ctx, admins)
		if err != nil {
			return err
		}
		out := make([]setView, len(sets))
		for i, s := range sets {
			out[i] = setView{ID: s.ID, Revision: s.Revision, Reason: s.Reason, ResolvedAt: httpx.Time(s.ResolvedAt), Justification: s.Justification, Requirements: s.Requirements}
			if s.AdminID != nil {
				out[i].By = orNil(names[*s.AdminID])
			}
		}
		pending := []applications.Change{}
		if len(sets) > 0 && underWay(app) {
			live, err := applications.Now(ctx, h.Store.DB(), app, h.now())
			if err != nil {
				return err
			}
			pending = applications.Diff(sets[0].Requirements, live)
		}
		return httpx.Success(w, 200, "Requirement sets fetched", map[string]any{"sets": out, "pendingChanges": pending})
	}
}

func underWay(a ports.Application) bool {
	return slices.Contains([]string{"SUBMITTED", "UNDER_REVIEW", "NEEDS_REVISION"}, a.Status)
}

// Reevaluate: POST …/{id}/reevaluate-requirements: judge an application under
// way by the rules as they are now. It writes a new set beside the old one
// and leaves the application's status alone: when something new is asked for,
// the reviewer sends the application back.
func (h *Handlers) Reevaluate(k store.Kind) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var b struct {
			Justification string `json:"justification"`
		}
		if err := httpx.Decode(w, r, &b); err != nil {
			return err
		}
		if b.Justification = strings.TrimSpace(b.Justification); len([]rune(b.Justification)) < 10 || len(b.Justification) > 2000 {
			return httpx.Validation(httpx.FieldError{Field: "justification", Message: "must be 10 to 2000 characters"})
		}
		ctx, a, now := r.Context(), ports.AdminOf(r), h.now()
		var changes []applications.Change
		id := ""
		err := h.Store.Write(ctx, func(tx *store.Tx) error {
			app, err := h.Applications.Visible(ctx, tx.Tx, a.Actor, k, r.PathValue("id"), true)
			if err != nil {
				return err
			}
			if !underWay(app) {
				return errNotOpen
			}
			id, changes, err = applications.Reevaluate(ctx, tx, app, a.By(), b.Justification, now)
			return err
		})
		if err != nil {
			return err
		}
		return httpx.Success(w, 200, "Requirements re-evaluated", map[string]any{"requirementSetId": id, "changes": changes})
	}
}
