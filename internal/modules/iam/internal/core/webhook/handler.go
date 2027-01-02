package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/provision"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// MaxBody bounds a delivery (Clerk's user events are a few KiB).
const MaxBody = 1 << 20

var (
	errSignature     = httpx.NewError(http.StatusUnauthorized, "INVALID_WEBHOOK_SIGNATURE", "Webhook signature verification failed")
	errNotConfigured = httpx.NewError(http.StatusServiceUnavailable, "WEBHOOK_NOT_CONFIGURED", "This webhook endpoint is not configured")
	errRetry         = httpx.NewError(http.StatusServiceUnavailable, "WEBHOOK_RETRY", "Webhook processing failed; it will be retried")
	errTooLarge      = httpx.NewError(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Webhook payload too large")
	errNoRoute       = httpx.NewError(http.StatusNotFound, "NOT_FOUND", "No webhook endpoint at this path")
)

// Handler is one realm's Clerk webhook endpoint.
type Handler struct {
	Realm  auth.Audience
	Secret string // whsec_…; "" refuses every delivery (503)
	DB     store.TxDB
	Prov   *provision.Provisioner
	// Proc, when set, applies the realm's events instead of Prov: for a realm
	// whose principals the core does not provision (admin, 8F-2d). It runs in
	// the inbox transaction like Prov.
	Proc Processor
	// Forgetful keeps nothing of what Clerk sent but its type, user and time, which
	// have columns: what was said of a customer must not outlive their account. Nothing
	// is lost by it, because a retry is processed from the body it comes with.
	Forgetful bool
	Now       func() time.Time // time.Now when nil
}

// Processor applies one verified Clerk event inside the inbox transaction.
// A *provision.Permanent error is recorded as failed and answered 200; any
// other error rolls back and answers 503 (Svix retries).
type Processor interface {
	Process(ctx context.Context, tx pgx.Tx, typ string, u *clerkapi.User) (provision.Outcome, error)
}

type envelope struct {
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
	Timestamp int64           `json:"timestamp"` // Unix ms
}

type received struct {
	Received bool `json:"received"`
}

// Serve handles POST /webhooks/clerk/<realm>:
//
//	bad or missing signature → 401, nothing stored
//	verified → one inbox row per svix-id, processed in the same request:
//	  processed, or a redelivery of a done event → 200
//	  permanent failure (unprocessable) → 200, row failed, error log
//	  transient failure → 503, row stays received; Svix's retry reprocesses it
func (h *Handler) Serve(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	svixID := SvixID(r.Header)
	log := logger.FromContext(ctx).With(slog.String("realm", string(h.Realm)), slog.String("svixId", svixID))
	if h.Secret == "" {
		log.Error("Clerk webhook refused: the realm's signing secret is not set (CLERK_<REALM>_WEBHOOK_SECRET)")
		return errNotConfigured
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		log.Warn("Clerk webhook refused: body too large or unreadable", slog.String("err", err.Error()))
		return errTooLarge
	}
	if err := Verify(h.Secret, r.Header, body, h.now()); err != nil {
		log.Warn("Clerk webhook refused: signature verification failed", slog.String("reason", err.Error()))
		return errSignature
	}

	ev, user := h.parse(body, svixID)
	if h.Forgetful {
		ev.Payload = []byte("{}")
	}
	log = log.With(slog.String("type", ev.Type))
	ctx = logger.WithContext(ctx, log)
	if err := store.InsertEvent(ctx, h.DB, ev); err != nil {
		log.Error("Clerk webhook: inbox insert failed — Svix will retry", slog.String("err", err.Error()))
		return errRetry
	}

	var (
		outcome provision.Outcome
		done    bool // processed or failed before: a redelivery
	)
	err = pgx.BeginFunc(ctx, h.DB, func(tx pgx.Tx) error {
		status, err := store.LockEvent(ctx, tx, svixID)
		if err != nil {
			return err
		}
		if status != store.InboxReceived {
			done = true
			return nil
		}
		if user == nil {
			return &provision.Permanent{Err: errors.New("payload is not a Clerk event")}
		}
		if outcome, err = h.apply(ctx, tx, ev.Type, user); err != nil {
			return err
		}
		return store.MarkProcessed(ctx, tx, svixID)
	})
	if err != nil {
		var perm *provision.Permanent
		isPerm := errors.As(err, &perm)
		if merr := store.MarkAttemptFailed(ctx, h.DB, svixID, isPerm, err.Error()); merr != nil {
			log.Error("Clerk webhook: could not record the failed attempt", slog.String("err", merr.Error()))
		}
		if isPerm {
			log.Error("Clerk webhook failed permanently — recorded as failed, not retried", slog.String("err", err.Error()))
			return httpx.WriteJSON(w, http.StatusOK, received{true})
		}
		log.Error("Clerk webhook failed — Svix will retry", slog.String("err", err.Error()))
		return errRetry
	}
	if done {
		log.Info("Clerk webhook: duplicate delivery ignored")
	} else {
		log.Info("Clerk webhook processed", slog.String("outcome", string(outcome)))
	}
	return httpx.WriteJSON(w, http.StatusOK, received{true})
}

// parse builds the inbox row and, for a Clerk event, its user object (nil
// when the body is not a Clerk event: the row is then failed, not retried).
func (h *Handler) parse(body []byte, svixID string) (store.InboxEvent, *clerkapi.User) {
	ev := store.InboxEvent{SvixID: svixID, Realm: h.Realm, Type: "unparseable", Payload: body}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil || env.Type == "" {
		ev.Payload, _ = json.Marshal(string(body)) // keep the bytes, as a JSON string
		return ev, nil
	}
	ev.Type = env.Type
	var u clerkapi.User
	_ = json.Unmarshal(env.Data, &u) // a non-user event leaves it empty
	ev.ClerkUserID = u.ID
	switch {
	case u.UpdatedAt > 0:
		t := u.Updated()
		ev.EventAt = &t
	case env.Timestamp > 0:
		t := time.UnixMilli(env.Timestamp).UTC()
		ev.EventAt = &t
	}
	return ev, &u
}

func (h *Handler) apply(ctx context.Context, tx pgx.Tx, typ string, u *clerkapi.User) (provision.Outcome, error) {
	if h.Proc != nil {
		return h.Proc.Process(ctx, tx, typ, u)
	}
	switch typ {
	case "user.created", "user.updated":
		return h.Prov.FromEvent(ctx, tx, h.Realm, u)
	case "user.deleted":
		return h.Prov.Delete(ctx, tx, h.Realm, u.ID)
	default:
		return "ignored: event type not handled", nil
	}
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Alias serves an old path for one release after a rename (§2.10): it
// delivers to the realm's handler and logs every hit at warn, so the Clerk
// dashboard's endpoint gets updated.
func Alias(oldPath, newPath string, h *Handler) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		logger.FromContext(r.Context()).Warn("Clerk webhook delivered to an OLD path — update the endpoint in the Clerk dashboard",
			slog.String("realm", string(h.Realm)), slog.String("oldPath", oldPath), slog.String("newPath", newPath),
			slog.String("svixId", SvixID(r.Header)))
		return h.Serve(w, r)
	}
}

// Unmatched answers any /webhooks/* path no endpoint serves. It is an error:
// a provider is delivering somewhere nothing listens (§2.10).
func Unmatched(w http.ResponseWriter, r *http.Request) error {
	logger.FromContext(r.Context()).Error("Webhook delivered to an unmatched path",
		slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.String("svixId", SvixID(r.Header)))
	return errNoRoute
}
