package clearance

import (
	"errors"
	"net/http"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

var errOutlet = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "Outlet not found")

// Handlers serve the internal routes the Express document workflows use
// (INTERNAL_API_SECRET; never routed by the gateway). Clearance stays
// Compliance's: Express asks, Go decides and writes.
type Handlers struct {
	Service *Service
	Now     func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func notFound(err error) error {
	if errors.Is(err, ErrOutletNotFound) {
		return errOutlet
	}
	return err
}

// Get serves GET .../outlets/{outletId}/clearance: the live verdict and the
// itemised critical documents. It writes nothing.
func (h *Handlers) Get(w http.ResponseWriter, r *http.Request) error {
	v, err := h.Service.Check(r.Context(), r.PathValue("outletId"), h.now())
	if err != nil {
		return notFound(err)
	}
	return httpx.Success(w, http.StatusOK, "Clearance fetched", v)
}

// Recompute serves POST .../clearance/recompute.
func (h *Handlers) Recompute(w http.ResponseWriter, r *http.Request) error {
	v, err := h.Service.Recompute(r.Context(), r.PathValue("outletId"), h.now())
	if err != nil {
		return notFound(err)
	}
	return httpx.Success(w, http.StatusOK, "Clearance recomputed", v)
}

// Hold serves POST .../clearance/hold: blocked until the next recompute.
func (h *Handlers) Hold(w http.ResponseWriter, r *http.Request) error {
	if err := h.Service.Hold(r.Context(), r.PathValue("outletId"), h.now()); err != nil {
		return notFound(err)
	}
	return httpx.Success(w, http.StatusOK, "Clearance held", map[string]string{"status": PendingDocuments})
}
