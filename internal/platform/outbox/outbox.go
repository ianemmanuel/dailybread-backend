// Package outbox is the transactional outbox (recon 05 PR B): a side effect
// on another system is recorded as an "OutboxMessage" row in the transaction
// of the change that needs it, so the two commit or fail together, then
// delivered by the handler registered for its topic:
//
//   - at once, by the code that enqueued it, right after its commit
//     (Dispatch), so the common case is as fast as a direct call;
//   - otherwise by the polling worker (Run), with exponential backoff, until
//     the handler succeeds, returns a Permanent error, or MaxAttempts is
//     reached. Those last two are dead-lettered (failedAt) with an error log.
//     A topic under KeepRetrying has no MaxAttempts: it is tried until it works.
//
// Delivery is at least once: a handler must be idempotent. Each delivery runs
// in its own transaction holding the row's lock (FOR UPDATE SKIP LOCKED), so
// two deliverers never take the same row; the handler gets that transaction
// (as a savepoint) to lock or re-read its own rows before it acts. The
// worker's claims also take the job's advisory lock (ADR-0004 job keys), so
// only one process polls at a time.
//
// Generic: any module registers handlers with Handle; the table knows no
// module. Status is derived, never stored: pending = neither processedAt nor
// failedAt.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// JobLock is the advisory-lock key the worker's claims take.
const JobLock = "job:outbox"

// Defaults.
const (
	DefaultInterval    = 5 * time.Second
	DefaultMaxAttempts = 20 // about 14 hours of backoff
	DefaultBatch       = 20
	DefaultTimeout     = 15 * time.Second // one handler call
	firstBackoff       = 10 * time.Second
	maxBackoff         = time.Hour
	maxErrorLen        = 2000
)

// Execer is a pool or a transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Beginner opens the delivery transactions.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Message is what a caller enqueues.
type Message struct {
	Topic   string // e.g. "iam.clerk.ban_user"
	Key     string // what it concerns (e.g. an AdminUser id); "" for none
	Payload any    // marshalled to JSON
}

// Delivery is what a handler receives.
type Delivery struct {
	ID      string
	Topic   string
	Key     string
	Payload json.RawMessage
	Attempt int // 1 on the first delivery
}

// Handler delivers one message inside tx (a savepoint of the delivery's
// transaction: rolled back if the handler fails). nil marks the message
// delivered; Permanent(err) dead-letters it; any other error retries it.
type Handler func(ctx context.Context, tx pgx.Tx, d Delivery) error

type permanentError struct{ err error }

func (e permanentError) Error() string { return e.err.Error() }
func (e permanentError) Unwrap() error { return e.err }

// Permanent marks err as one no retry can fix.
func Permanent(err error) error { return permanentError{err} }

// Enqueue records m inside the caller's transaction and returns its id.
func Enqueue(ctx context.Context, db Execer, m Message) (string, error) {
	if m.Topic == "" {
		return "", errors.New("outbox: a message needs a topic")
	}
	payload, err := json.Marshal(m.Payload)
	if err != nil {
		return "", fmt.Errorf("outbox: payload: %w", err)
	}
	var key any
	if m.Key != "" {
		key = m.Key
	}
	var id string
	err = db.QueryRow(ctx, `INSERT INTO "OutboxMessage" ("topic", "key", "payload") VALUES ($1, $2, $3) RETURNING "id"`,
		m.Topic, key, payload).Scan(&id)
	return id, err
}

// State is how far a message got.
type State string

// The states. None: nothing was ever enqueued.
const (
	StateNone      State = ""
	StatePending   State = "PENDING"
	StateDelivered State = "DELIVERED"
	StateFailed    State = "FAILED" // dead-lettered: an operator has to act
)

// StateOf is how far the latest message of topic about key got.
func StateOf(ctx context.Context, db Execer, topic, key string) (State, error) {
	var processed, failed bool
	err := db.QueryRow(ctx, `SELECT "processedAt" IS NOT NULL, "failedAt" IS NOT NULL FROM "OutboxMessage"
		WHERE "topic" = $1 AND "key" = $2 ORDER BY "createdAt" DESC, "id" DESC LIMIT 1`, topic, key).Scan(&processed, &failed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return StateNone, nil
	case err != nil:
		return StateNone, err
	case processed:
		return StateDelivered, nil
	case failed:
		return StateFailed, nil
	}
	return StatePending, nil
}

// Undelivered counts the messages of topic that are not delivered: those still tried, and
// the dead-lettered ones, which nobody tries again until an operator acts.
func Undelivered(ctx context.Context, db Execer, topic string) (pending, failed int64, err error) {
	err = db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE "failedAt" IS NULL), count(*) FILTER (WHERE "failedAt" IS NOT NULL)
		FROM "OutboxMessage" WHERE "topic" = $1 AND "processedAt" IS NULL`, topic).Scan(&pending, &failed)
	return pending, failed, err
}

// Outbox delivers messages to the handlers registered on it.
type Outbox struct {
	db  Beginner
	log *slog.Logger

	Interval    time.Duration
	MaxAttempts int
	Batch       int
	Timeout     time.Duration
	now         func() time.Time

	mu       sync.RWMutex
	handlers map[string]Handler
	forever  map[string]bool
}

// New returns an Outbox over db. It touches no database until used.
func New(db Beginner, log *slog.Logger) *Outbox {
	if log == nil {
		log = slog.Default()
	}
	return &Outbox{db: db, log: log, Interval: DefaultInterval, MaxAttempts: DefaultMaxAttempts,
		Batch: DefaultBatch, Timeout: DefaultTimeout, now: time.Now, handlers: map[string]Handler{}, forever: map[string]bool{}}
}

// Handle registers the handler of topic. A topic has exactly one.
func (o *Outbox) Handle(topic string, h Handler) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, dup := o.handlers[topic]; dup {
		panic("outbox: a second handler for topic " + topic)
	}
	o.handlers[topic] = h
}

// KeepRetrying never gives up on a message of topic: past MaxAttempts it is still tried,
// hourly, with an error in the log each time. For a side effect that has been promised
// to somebody, whatever the outage. Only a Permanent error still dead-letters it.
func (o *Outbox) KeepRetrying(topic string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.forever[topic] = true
}

func (o *Outbox) keepsRetrying(topic string) bool {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.forever[topic]
}

func (o *Outbox) handler(topic string) Handler {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.handlers[topic]
}

// Outcome is what one delivery attempt did.
type Outcome int

const (
	// Skipped: the message was not pending, or another deliverer holds it.
	Skipped Outcome = iota
	// Delivered: the handler succeeded.
	Delivered
	// Retrying: the handler failed; the worker retries it later.
	Retrying
	// DeadLettered: the handler failed for good.
	DeadLettered
)

// Dispatch delivers message id now, after the commit that enqueued it.
// Returns the outcome and, unless delivered or skipped, the handler's error.
// A failure here is not lost: the row stays pending for the worker.
func (o *Outbox) Dispatch(ctx context.Context, id string) (Outcome, error) {
	return o.deliver(ctx, false, `SELECT "id", "topic", coalesce("key", ''), "payload", "attempts" FROM "OutboxMessage"
		WHERE "id" = $1 AND "processedAt" IS NULL AND "failedAt" IS NULL FOR UPDATE SKIP LOCKED`, id)
}

// RunOnce delivers up to Batch due messages, each in its own transaction,
// and returns how many it took. It does nothing while another process holds
// the job lock.
func (o *Outbox) RunOnce(ctx context.Context) (int, error) {
	n := 0
	for n < o.Batch {
		outcome, err := o.deliver(ctx, true, `SELECT "id", "topic", coalesce("key", ''), "payload", "attempts" FROM "OutboxMessage"
			WHERE "processedAt" IS NULL AND "failedAt" IS NULL AND "nextAttemptAt" <= $1
			ORDER BY "nextAttemptAt", "id" LIMIT 1 FOR UPDATE SKIP LOCKED`, o.now().UTC())
		if outcome == Skipped {
			return n, ignoreHandlerError(err)
		}
		n++
		if err != nil && !isHandlerError(err) {
			return n, err
		}
	}
	return n, nil
}

// Run polls until ctx ends. Errors are logged, never fatal.
func (o *Outbox) Run(ctx context.Context) {
	o.log.Info("✓ Outbox worker started", slog.Duration("interval", o.Interval))
	t := time.NewTicker(o.Interval)
	defer t.Stop()
	for {
		if _, err := o.RunOnce(ctx); err != nil && ctx.Err() == nil {
			o.log.Error("outbox: poll failed", slog.String("err", err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// handlerError wraps what a handler returned, to tell it from a database
// error of the outbox itself.
type handlerError struct{ err error }

func (e handlerError) Error() string { return e.err.Error() }
func (e handlerError) Unwrap() error { return e.err }

func isHandlerError(err error) bool {
	var he handlerError
	return errors.As(err, &he)
}

func ignoreHandlerError(err error) error {
	if isHandlerError(err) {
		return nil
	}
	return err
}

// deliver claims one row with claimSQL and runs its handler, in one
// transaction. worker: take the job lock first.
func (o *Outbox) deliver(ctx context.Context, worker bool, claimSQL string, args ...any) (outcome Outcome, err error) {
	tx, err := o.db.Begin(ctx)
	if err != nil {
		return Skipped, err
	}
	defer func() {
		if err != nil && !isHandlerError(err) {
			_ = tx.Rollback(ctx)
		}
	}()
	if worker {
		var got bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1))`, JobLock).Scan(&got); err != nil {
			return Skipped, err
		}
		if !got {
			return Skipped, tx.Rollback(ctx)
		}
	}
	var d Delivery
	var attempts int
	if err := tx.QueryRow(ctx, claimSQL, args...).Scan(&d.ID, &d.Topic, &d.Key, &d.Payload, &attempts); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Skipped, tx.Rollback(ctx)
		}
		return Skipped, err
	}
	d.Attempt = attempts + 1

	herr := o.run(ctx, tx, d)
	now := o.now().UTC()
	log := o.log.With(slog.String("outboxId", d.ID), slog.String("topic", d.Topic), slog.String("key", d.Key), slog.Int("attempt", d.Attempt))
	switch {
	case herr == nil:
		outcome = Delivered
		_, err = tx.Exec(ctx, `UPDATE "OutboxMessage" SET "processedAt" = $2, "attempts" = $3, "lastError" = NULL, "updatedAt" = $2
			WHERE "id" = $1`, d.ID, now, d.Attempt)
		if d.Attempt > 1 {
			log.Info("outbox: delivered after retries")
		}
	case errors.As(herr, new(permanentError)) || d.Attempt >= o.MaxAttempts && !o.keepsRetrying(d.Topic):
		outcome = DeadLettered
		_, err = tx.Exec(ctx, `UPDATE "OutboxMessage" SET "failedAt" = $2, "attempts" = $3, "lastError" = $4, "updatedAt" = $2
			WHERE "id" = $1`, d.ID, now, d.Attempt, truncate(herr.Error()))
		log.Error("outbox: dead-lettered — the side effect will not happen without an operator", slog.String("err", herr.Error()))
	default:
		outcome = Retrying
		next := now.Add(Backoff(d.Attempt))
		_, err = tx.Exec(ctx, `UPDATE "OutboxMessage" SET "nextAttemptAt" = $2, "attempts" = $3, "lastError" = $4, "updatedAt" = $5
			WHERE "id" = $1`, d.ID, next, d.Attempt, truncate(herr.Error()), now)
		level, msg := slog.LevelWarn, "outbox: delivery failed — will retry"
		if d.Attempt >= o.MaxAttempts {
			level, msg = slog.LevelError, "outbox: still not delivered after many attempts — will go on retrying"
		}
		log.Log(ctx, level, msg, slog.Time("nextAttemptAt", next), slog.String("err", herr.Error()))
	}
	if err != nil {
		return Skipped, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Skipped, err
	}
	if herr != nil {
		return outcome, handlerError{herr}
	}
	return outcome, nil
}

// run calls the topic's handler in a savepoint, with a timeout.
func (o *Outbox) run(ctx context.Context, tx pgx.Tx, d Delivery) (err error) {
	h := o.handler(d.Topic)
	if h == nil {
		return fmt.Errorf("outbox: no handler registered for topic %q", d.Topic)
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = sp.Rollback(ctx)
			err = fmt.Errorf("outbox: handler panicked: %v", p)
		}
	}()
	if err := h(ctx, sp, d); err != nil {
		_ = sp.Rollback(ctx)
		return err
	}
	return sp.Commit(ctx)
}

// Backoff is the wait after failed attempt n (1-based): 10 s doubling, at
// most an hour.
func Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := time.Duration(float64(firstBackoff) * math.Pow(2, float64(attempt-1)))
	if d > maxBackoff || d <= 0 {
		return maxBackoff
	}
	return d
}

func truncate(s string) string {
	if len(s) > maxErrorLen {
		return s[:maxErrorLen]
	}
	return s
}
