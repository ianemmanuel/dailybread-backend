package outbox

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// Database tests: skipped without DATABASE_URL; everything runs inside one
// transaction that is rolled back (the outbox's own transactions are
// savepoints of it).
func testTx(t *testing.T) pgx.Tx {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	return tx
}

type row struct {
	attempts          int
	lastError         *string
	next              time.Time
	processed, failed bool
}

func read(t *testing.T, tx pgx.Tx, id string) row {
	t.Helper()
	var r row
	var p, f *time.Time
	if err := tx.QueryRow(context.Background(), `SELECT "attempts", "lastError", "nextAttemptAt", "processedAt", "failedAt"
		FROM "OutboxMessage" WHERE "id" = $1`, id).Scan(&r.attempts, &r.lastError, &r.next, &p, &f); err != nil {
		t.Fatal(err)
	}
	r.processed, r.failed = p != nil, f != nil
	return r
}

func TestDeliveryRetryAndDeadLetter(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	clock := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	o := New(tx, nil)
	o.now = func() time.Time { return clock }
	o.MaxAttempts = 3
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE zz_outbox_side (x int) ON COMMIT DROP`); err != nil {
		t.Fatal(err)
	}
	// Hermetic: the worker sees only this test's rows (rolled back with it).
	if _, err := tx.Exec(ctx, `DELETE FROM "OutboxMessage"`); err != nil {
		t.Fatal(err)
	}

	down := true
	var calls []string
	o.Handle("t.flaky", func(ctx context.Context, tx pgx.Tx, d Delivery) error {
		calls = append(calls, d.Key)
		// A write the handler makes is undone when it fails.
		if _, err := tx.Exec(ctx, `INSERT INTO zz_outbox_side (x) VALUES (1)`); err != nil {
			return err
		}
		if down {
			return errors.New("clerk down")
		}
		return nil
	})
	o.Handle("t.broken", func(context.Context, pgx.Tx, Delivery) error { return Permanent(errors.New("bad payload")) })
	sideEffects := func() int {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM zz_outbox_side`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	id, err := Enqueue(ctx, tx, Message{Topic: "t.flaky", Key: "k1", Payload: map[string]string{"a": "b"}})
	if err != nil {
		t.Fatal(err)
	}
	// Eager dispatch while the other side is down: retrying, not lost.
	outcome, err := o.Dispatch(ctx, id)
	if outcome != Retrying || err == nil {
		t.Fatalf("dispatch while down: %v %v", outcome, err)
	}
	r := read(t, tx, id)
	if r.attempts != 1 || r.processed || r.failed || r.lastError == nil || *r.lastError != "clerk down" || !r.next.Equal(clock.Add(10*time.Second)) {
		t.Fatalf("after one failure: %+v", r)
	}
	if sideEffects() != 0 {
		t.Fatal("a failed handler's writes were kept")
	}
	// Not yet due: the worker leaves it.
	if n, err := o.RunOnce(ctx); err != nil || n != 0 {
		t.Fatalf("not due: took %d, %v", n, err)
	}
	// Due and still down: second failure, backoff doubles.
	clock = clock.Add(10 * time.Second)
	if n, err := o.RunOnce(ctx); err != nil || n != 1 {
		t.Fatalf("due: took %d, %v", n, err)
	}
	if r := read(t, tx, id); r.attempts != 2 || !r.next.Equal(clock.Add(20*time.Second)) {
		t.Fatalf("after two failures: %+v", r)
	}
	// Back up: delivered once, never again.
	down = false
	clock = clock.Add(20 * time.Second)
	if n, err := o.RunOnce(ctx); err != nil || n != 1 {
		t.Fatalf("recovery: took %d, %v", n, err)
	}
	if r := read(t, tx, id); !r.processed || r.failed || r.attempts != 3 || r.lastError != nil {
		t.Fatalf("delivered: %+v", r)
	}
	if sideEffects() != 1 {
		t.Fatal("the successful handler's write is missing")
	}
	if outcome, _ := o.Dispatch(ctx, id); outcome != Skipped {
		t.Fatalf("a delivered message was delivered again: %v", outcome)
	}
	if len(calls) != 3 {
		t.Fatalf("calls %v", calls)
	}

	// MaxAttempts dead-letters.
	down = true
	id2, _ := Enqueue(ctx, tx, Message{Topic: "t.flaky", Payload: 1})
	for range 3 {
		_, _ = o.Dispatch(ctx, id2)
	}
	if r := read(t, tx, id2); !r.failed || r.processed || r.attempts != 3 {
		t.Fatalf("after MaxAttempts: %+v", r)
	}
	// Permanent dead-letters at once; an unknown topic retries.
	id3, _ := Enqueue(ctx, tx, Message{Topic: "t.broken", Payload: 1})
	if outcome, _ := o.Dispatch(ctx, id3); outcome != DeadLettered {
		t.Fatalf("permanent: %v", outcome)
	}
	id4, _ := Enqueue(ctx, tx, Message{Topic: "t.nobody", Payload: 1})
	if outcome, err := o.Dispatch(ctx, id4); outcome != Retrying || err == nil {
		t.Fatalf("no handler: %v %v", outcome, err)
	}
}

// A topic that keeps retrying outlives any outage, an hour apart at most, and only a
// message no retry can fix is given up on. Its state can be read at every step.
func TestKeepRetryingAndState(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	o := New(tx, nil)
	o.MaxAttempts = 3
	var answer error
	o.Handle("t.promise", func(context.Context, pgx.Tx, Delivery) error { return answer })
	o.KeepRetrying("t.promise")
	is := func(key string, want State, pending, failed int64) {
		t.Helper()
		got, err := StateOf(ctx, tx, "t.promise", key)
		p, f, err2 := Undelivered(ctx, tx, "t.promise")
		if err != nil || err2 != nil || got != want || p != pending || f != failed {
			t.Fatalf("%q, %d pending, %d failed (%v, %v); want %q, %d, %d", got, p, f, err, err2, want, pending, failed)
		}
	}
	is("a", StateNone, 0, 0)
	id, err := Enqueue(ctx, tx, Message{Topic: "t.promise", Key: "a", Payload: 1})
	if err != nil {
		t.Fatal(err)
	}
	answer = errors.New("down")
	for range 25 {
		if outcome, _ := o.Dispatch(ctx, id); outcome != Retrying {
			t.Fatalf("given up: %v", outcome)
		}
	}
	if r := read(t, tx, id); r.attempts != 25 || r.failed || r.next.After(time.Now().UTC().Add(time.Hour+time.Minute)) {
		t.Fatalf("%+v", r)
	}
	is("a", StatePending, 1, 0)
	answer = nil
	if outcome, _ := o.Dispatch(ctx, id); outcome != Delivered {
		t.Fatal(outcome)
	}
	is("a", StateDelivered, 0, 0)
	id, _ = Enqueue(ctx, tx, Message{Topic: "t.promise", Key: "b", Payload: 1})
	answer = Permanent(errors.New("bad"))
	if outcome, _ := o.Dispatch(ctx, id); outcome != DeadLettered {
		t.Fatal(outcome)
	}
	is("b", StateFailed, 0, 1)
	is("a", StateDelivered, 0, 1)
	// What docs/customer/customer.md has an operator do about it.
	if _, err := tx.Exec(ctx, `UPDATE "OutboxMessage" SET "failedAt" = NULL, "attempts" = 0, "nextAttemptAt" = now(), "updatedAt" = now()
		WHERE "topic" = 't.promise' AND "failedAt" IS NOT NULL AND "processedAt" IS NULL`); err != nil {
		t.Fatal(err)
	}
	is("b", StatePending, 1, 0)
	answer = nil
	if outcome, _ := o.Dispatch(ctx, id); outcome != Delivered {
		t.Fatal(outcome)
	}
	is("b", StateDelivered, 0, 0)
}

func TestBackoff(t *testing.T) {
	for n, want := range map[int]time.Duration{1: 10 * time.Second, 2: 20 * time.Second, 5: 160 * time.Second, 12: time.Hour, 100: time.Hour} {
		if got := Backoff(n); got != want {
			t.Errorf("Backoff(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestHandleTwicePanics(t *testing.T) {
	o := New(nil, nil)
	o.Handle("x", func(context.Context, pgx.Tx, Delivery) error { return nil })
	defer func() {
		if recover() == nil {
			t.Fatal("a second handler for a topic was accepted")
		}
	}()
	o.Handle("x", func(context.Context, pgx.Tx, Delivery) error { return nil })
}
