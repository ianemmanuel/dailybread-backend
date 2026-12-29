package countries

// The country writes (Go ADR-0003, geography slice 4), each a port of its
// Express original (admin.country.service.ts / admin.country.controller.ts)
// with the same status, envelope, codes and messages, in the same order:
//
//	C4  PATCH /api/admin/v1/countries/{ref}/activate                 activateCountry
//	C5  PATCH /api/admin/v1/countries/{ref}/deactivate               deactivateCountry
//	C6  PATCH /api/admin/v1/countries/{ref}/ready-for-merchants      setMerchantOnboardingReadiness(true)
//	C7  PATCH /api/admin/v1/countries/{ref}/not-ready-for-merchants  setMerchantOnboardingReadiness(false)
//	C8  PATCH /api/admin/v1/countries/{ref}/ready-for-customers      setCustomerOperationsReadiness(true)
//	C9  PATCH /api/admin/v1/countries/{ref}/not-ready-for-customers  setCustomerOperationsReadiness(false)
//	C10 PATCH /api/admin/v1/countries/{ref}/inspection-policy        setOutletInspectionPolicy
//
// Every write is GLOBAL-only, checked before the country is looked up (so a
// COUNTRY or MARKET admin gets the same 403 for any ref, as in Express). The
// differences from Express, all deliberate:
//   - the update, its AuditLog row and its outbox event commit in one
//     transaction: an audit failure rolls the write back (G-11/G-26; Express
//     wrote the audit row after the update, fire-and-forget);
//   - the update is conditional on the "updatedAt" the request read: a
//     concurrent change is 409 CONCURRENT_MODIFICATION (ADR-0003 §2), where
//     Express's last write won;
//   - C4 and C8 also need the country's allergen list approved (400
//     ALLERGENS_NOT_APPROVED; menu PLAN Part 3): Express had no such rule;
//   - C4-C9 enqueue geography.country.changed (ADR-0003 §9); C10 is not an
//     action §9 lists, so it enqueues nothing.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// TopicCountryChanged is ADR-0003 §9's country event.
const TopicCountryChanged = "geography.country.changed"

// CountryChanged is its payload: ids and the action, no copied data.
// Milestone names the readiness flag a readiness_changed concerns
// (merchantOnboarding or customerOperations). Countries have no revisions
// yet, so there is no revisionId.
type CountryChanged struct {
	CountryID    string `json:"countryId"`
	Action       string `json:"action"` // activated | deactivated | readiness_changed
	Milestone    string `json:"milestone,omitempty"`
	ActorAdminID string `json:"actorAdminId"`
}

var (
	errScopeForbidden  = httpx.NewError(http.StatusForbidden, "SCOPE_FORBIDDEN", "Operation beyond your current scope")
	errAlreadyActive   = httpx.NewError(http.StatusBadRequest, "ALREADY_ACTIVE", "Country is already active")
	errAlreadyInactive = httpx.NewError(http.StatusBadRequest, "ALREADY_INACTIVE", "Country is already inactive")
	errMerchantsGate   = httpx.NewError(http.StatusBadRequest, "COUNTRY_NOT_READY",
		"Add at least one merchant category, one document type, and one merchant payout method before marking this country ready for merchant onboarding")
	errOnboardingFirst = httpx.NewError(http.StatusBadRequest, "MERCHANT_ONBOARDING_NOT_READY",
		"Mark this country ready for merchant onboarding before opening it up to customers")
	errNoInbound = httpx.NewError(http.StatusBadRequest, "COUNTRY_NOT_READY",
		"Add at least one customer payment method before opening this country up to customers")
	errAllergens = httpx.NewError(http.StatusBadRequest, "ALLERGENS_NOT_APPROVED",
		"Approve this country's allergen list before opening it up to customers")
	errPolicyRequired = httpx.NewError(http.StatusBadRequest, "MISSING_FIELDS", "policy is required")
	errInvalidPolicy  = httpx.NewError(http.StatusBadRequest, "INVALID_POLICY", "Invalid inspection policy")
	errStale          = httpx.NewError(http.StatusConflict, "CONCURRENT_MODIFICATION",
		"This country was changed by someone else just now — reload and try again")

	inspectionPolicies = []string{"NONE", "MEAL_PLAN_ONLY", "ALL"}
)

// writeCtx is what every write starts with: the body is parsed (Express parses
// before routing, so a bad body is a 500 before anything else), the GLOBAL
// gate passed, then the country looked up.
type writeCtx struct {
	actorID string
	country store.CountryDetailRow
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

// begin parses the body and applies the GLOBAL gate; lookup (true) then
// resolves the ref. C10 validates its body between the two.
func (h *Handlers) begin(r *http.Request) (*writeCtx, error) {
	if _, err := readExpressBody(r); err != nil {
		return nil, err
	}
	return gate(r)
}

// gate is the services' `if (!scope.isGlobal) throw 403`.
func gate(r *http.Request) (*writeCtx, error) {
	a, _ := iam.ActorFrom(r.Context())
	au, _ := iam.AdminAuthorityOf(a)
	if au.Scope.Tier() != iam.TierGlobal {
		return nil, errScopeForbidden
	}
	return &writeCtx{actorID: a.ID}, nil
}

func (h *Handlers) lookup(r *http.Request, w *writeCtx) error {
	ref := r.PathValue("countryRef")
	c, err := h.Store.ByRef(r.Context(), ref, uuidRE.MatchString(ref), store.Scope{Global: true})
	if errors.Is(err, database.ErrNotFound) {
		return errCountryNotFound
	}
	if err != nil {
		return err
	}
	w.country = c
	return nil
}

// commit runs write, its audit row and (topic events) its outbox message in
// one transaction, then delivers the message.
func (h *Handlers) commit(ctx context.Context, w *writeCtx, now time.Time, write func(*store.CountryTx) error,
	action string, changes, metadata any, event *CountryChanged) error {
	var msgID string
	err := h.Store.Write(ctx, func(tx *store.CountryTx) error {
		if err := write(tx); err != nil {
			return err
		}
		if err := tx.Audit(ctx, w.actorID, action, w.country.ID, changes, metadata, now); err != nil {
			return err
		}
		if event == nil {
			return nil
		}
		id, err := outbox.Enqueue(ctx, tx.Tx, outbox.Message{Topic: TopicCountryChanged, Key: w.country.ID, Payload: event})
		msgID = id
		return err
	})
	if errors.Is(err, store.ErrStale) {
		return errStale
	}
	if err != nil {
		return err
	}
	if msgID != "" && h.Outbox != nil {
		// A failed delivery stays pending for the worker; the write stands.
		if _, derr := h.Outbox.Dispatch(context.WithoutCancel(ctx), msgID); derr != nil {
			logger.FromContext(ctx).Warn("geography.country.changed not delivered yet; the outbox will retry",
				"outboxId", msgID, "err", derr.Error())
		}
	}
	return nil
}

// allergensApproved refuses to let customers into a country whose allergen list
// nobody has approved: they would read declarations made from a list nobody
// checked. Asked in the write's transaction, which holds the approval until it
// commits. A country that is open already is not closed by this.
func (h *Handlers) allergensApproved(ctx context.Context, tx *store.CountryTx, countryID string) error {
	if h.Allergens == nil {
		return errAllergens
	}
	ok, err := h.Allergens.HoldAllergenApproval(ctx, tx.Tx, countryID)
	if err == nil && !ok {
		err = errAllergens
	}
	return err
}

type writeResult struct {
	Success bool `json:"success"`
}

// Activate serves C4.
func (h *Handlers) Activate(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	wc, err := h.begin(r)
	if err != nil {
		return err
	}
	if err := h.lookup(r, wc); err != nil {
		return err
	}
	c := wc.country
	if c.Status == "ACTIVE" {
		return errAlreadyActive
	}
	cl, err := h.checklist(ctx, c.ID)
	if err != nil {
		return err
	}
	if !cl.ReadyToActivate {
		var missing []string
		for _, m := range []struct {
			zero bool
			what string
		}{
			{cl.MerchantTypeCount == 0, "a merchant category"},
			{cl.DocumentTypeCount == 0, "a document"},
			{cl.OutboundPaymentMethodCount == 0, "a merchant payout method"},
			{cl.AuthorizedAreaCount == 0, "an authorized marketplace area"},
		} {
			if m.zero {
				missing = append(missing, m.what)
			}
		}
		if !cl.FinanciallyReady {
			missing = append(missing, "financial readiness ("+strings.Join(finance.DescribeReasons(cl.FinancialReadinessReasons), "; ")+")")
		}
		return httpx.NewError(http.StatusBadRequest, "COUNTRY_NOT_READY",
			"Resolve before activating this country: "+strings.Join(missing, ", "))
	}
	if !c.ReadyForMerchantOnboarding || !c.ReadyForCustomerOperations {
		var missing []string
		if !c.ReadyForMerchantOnboarding {
			missing = append(missing, "merchant onboarding")
		}
		if !c.ReadyForCustomerOperations {
			missing = append(missing, "customer operations")
		}
		return httpx.NewError(http.StatusBadRequest, "READINESS_NOT_CONFIRMED",
			"Mark this country ready for "+strings.Join(missing, " and ")+" before activating it")
	}
	now := h.now()
	err = h.commit(ctx, wc, now,
		func(tx *store.CountryTx) error {
			if err := h.allergensApproved(ctx, tx, c.ID); err != nil {
				return err
			}
			return tx.Activate(ctx, c.ID, c.UpdatedAt, now)
		},
		"country.activated",
		map[string]any{"before": map[string]any{"status": "INACTIVE"}, "after": map[string]any{"status": "ACTIVE"}},
		nil, &CountryChanged{CountryID: c.ID, Action: "activated", ActorAdminID: wc.actorID})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Country activated", writeResult{Success: true})
}

// Deactivate serves C5.
func (h *Handlers) Deactivate(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	wc, err := h.begin(r)
	if err != nil {
		return err
	}
	if err := h.lookup(r, wc); err != nil {
		return err
	}
	c := wc.country
	if c.Status == "INACTIVE" {
		return errAlreadyInactive
	}
	active, err := h.Merchants.ActiveMerchantAccountCount(ctx, c.ID)
	if err != nil {
		return err
	}
	now := h.now()
	err = h.commit(ctx, wc, now,
		func(tx *store.CountryTx) error { return tx.Deactivate(ctx, c.ID, c.UpdatedAt, now) },
		"country.deactivated",
		map[string]any{
			"before": map[string]any{"status": "ACTIVE", "readyForMerchantOnboarding": c.ReadyForMerchantOnboarding,
				"readyForCustomerOperations": c.ReadyForCustomerOperations},
			"after": map[string]any{"status": "INACTIVE", "readyForMerchantOnboarding": false, "readyForCustomerOperations": false},
		},
		map[string]any{"activeMerchantCount": active, "note": "Readiness flags reset — must be re-confirmed before the next activation"},
		&CountryChanged{CountryID: c.ID, Action: "deactivated", ActorAdminID: wc.actorID})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Country deactivated", struct {
		Success             bool `json:"success"`
		ActiveMerchantCount int  `json:"activeMerchantCount"`
	}{true, active})
}

// MerchantOnboarding serves C6 (ready) and C7.
func (h *Handlers) MerchantOnboarding(ready bool) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		wc, err := h.begin(r)
		if err != nil {
			return err
		}
		if err := h.lookup(r, wc); err != nil {
			return err
		}
		c := wc.country
		if ready {
			cl, err := h.checklist(ctx, c.ID)
			if err != nil {
				return err
			}
			if !cl.ReadyToActivate {
				return errMerchantsGate
			}
			// Unreachable while readyToActivate includes financial
			// readiness (payout is part of it); kept as Express has it.
			fr, err := h.Finance.FinancialReadiness(ctx, c.ID)
			if err != nil {
				return err
			}
			if !fr.Payout.Ready {
				return httpx.NewError(http.StatusBadRequest, "PAYOUT_NOT_READY",
					"Resolve payout readiness first: "+strings.Join(finance.DescribeReasons(fr.Payout.Reasons), "; "))
			}
		}
		now := h.now()
		err = h.commit(ctx, wc, now,
			func(tx *store.CountryTx) error {
				return tx.SetMerchantOnboarding(ctx, c.ID, c.UpdatedAt, now, store.Readiness{Ready: ready, At: now, By: wc.actorID})
			},
			"country.merchant_onboarding_ready_changed",
			map[string]any{"before": map[string]any{"readyForMerchantOnboarding": c.ReadyForMerchantOnboarding},
				"after": map[string]any{"readyForMerchantOnboarding": ready}},
			nil, &CountryChanged{CountryID: c.ID, Action: "readiness_changed", Milestone: "merchantOnboarding", ActorAdminID: wc.actorID})
		if err != nil {
			return err
		}
		msg := "Country marked not ready for merchant onboarding"
		if ready {
			msg = "Country marked ready for merchant onboarding"
		}
		return httpx.Success(w, http.StatusOK, msg, writeResult{Success: true})
	}
}

// CustomerOperations serves C8 (ready) and C9.
func (h *Handlers) CustomerOperations(ready bool) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		wc, err := h.begin(r)
		if err != nil {
			return err
		}
		if err := h.lookup(r, wc); err != nil {
			return err
		}
		c := wc.country
		if ready && !c.ReadyForMerchantOnboarding {
			return errOnboardingFirst
		}
		if ready {
			cl, err := h.checklist(ctx, c.ID)
			if err != nil {
				return err
			}
			if cl.InboundPaymentMethodCount == 0 {
				return errNoInbound
			}
			fr, err := h.Finance.FinancialReadiness(ctx, c.ID)
			if err != nil {
				return err
			}
			if !fr.Collection.Ready {
				return httpx.NewError(http.StatusBadRequest, "COLLECTION_NOT_READY",
					"Resolve collection readiness first: "+strings.Join(finance.DescribeReasons(fr.Collection.Reasons), "; "))
			}
		}
		now := h.now()
		err = h.commit(ctx, wc, now,
			func(tx *store.CountryTx) error {
				if ready {
					if err := h.allergensApproved(ctx, tx, c.ID); err != nil {
						return err
					}
				}
				return tx.SetCustomerOperations(ctx, c.ID, c.UpdatedAt, now, store.Readiness{Ready: ready, At: now, By: wc.actorID})
			},
			"country.customer_operations_ready_changed",
			map[string]any{"before": map[string]any{"readyForCustomerOperations": c.ReadyForCustomerOperations},
				"after": map[string]any{"readyForCustomerOperations": ready}},
			nil, &CountryChanged{CountryID: c.ID, Action: "readiness_changed", Milestone: "customerOperations", ActorAdminID: wc.actorID})
		if err != nil {
			return err
		}
		msg := "Country marked not ready for customer operations"
		if ready {
			msg = "Country marked ready for customer operations"
		}
		return httpx.Success(w, http.StatusOK, msg, writeResult{Success: true})
	}
}

// InspectionPolicy serves C10.
func (h *Handlers) InspectionPolicy(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	body, err := readExpressBody(r)
	if err != nil {
		return err
	}
	if !body.present {
		// `const { policy } = req.body` on undefined: a TypeError → 500.
		return errExpressInternal
	}
	policy := body.fields["policy"]
	if !truthy(policy) {
		return errPolicyRequired
	}
	// The controller checks the field before the service's GLOBAL gate.
	wc, err := gate(r)
	if err != nil {
		return err
	}
	p, isString := policy.(string)
	if !isString || !slices.Contains(inspectionPolicies, p) {
		return errInvalidPolicy
	}
	if err := h.lookup(r, wc); err != nil {
		return err
	}
	c := wc.country
	now := h.now()
	err = h.commit(ctx, wc, now,
		func(tx *store.CountryTx) error { return tx.SetInspectionPolicy(ctx, c.ID, c.UpdatedAt, now, p) },
		"country.inspection_policy_changed",
		map[string]any{"before": map[string]any{"outletInspectionPolicy": c.OutletInspectionPolicy},
			"after": map[string]any{"outletInspectionPolicy": p}},
		nil, nil)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Inspection policy updated", writeResult{Success: true})
}

// AcknowledgeCountryChanged is the topic's handler until a consumer exists
// (ADR-0003 §9: an unhandled topic is dead-lettered).
func AcknowledgeCountryChanged(ctx context.Context, _ pgx.Tx, d outbox.Delivery) error {
	logger.FromContext(ctx).Info("geography.country.changed acknowledged (no consumer yet)",
		"outboxId", d.ID, "countryId", d.Key)
	return nil
}
