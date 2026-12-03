package database

// These tests need a database built by `atlas migrate apply` (the dev DB). They
// skip when DATABASE_URL is unset; `task test` loads it from .env. They change
// nothing: every statement is a SELECT or runs in a rolled-back transaction.

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
	_ "time/tzdata" // Africa/Nairobi must load on any machine, including Windows

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func testURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	return url
}

// connect opens one connection. configured=true applies exactly what the pool
// applies (Configure + AfterConnect); false gives stock pgx, as a control.
func connect(t *testing.T, configured bool) *pgx.Conn {
	t.Helper()
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(testURL(t))
	if err != nil {
		t.Fatalf("parse DATABASE_URL: %v", err)
	}
	if configured {
		Configure(cfg)
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if configured {
		if err := AfterConnect(ctx, conn); err != nil {
			t.Fatalf("AfterConnect: %v", err)
		}
	}
	return conn
}

// paymentProviderCapability mirrors what sqlc generates for an enum: a named
// string type. A plain []string would not exercise the failure.
type paymentProviderCapability string

func TestEnumsAreRegisteredFromTheCatalog(t *testing.T) {
	ctx := context.Background()
	conn := connect(t, false)

	var enums int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
		WHERE t.typtype = 'e' AND n.nspname = current_schema()`).Scan(&enums); err != nil {
		t.Fatal(err)
	}
	if enums == 0 {
		t.Fatal("no enum types in the current schema: is this an Atlas-built database?")
	}
	registered, err := RegisterEnums(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	if registered != 2*enums {
		t.Fatalf("registered %d types, want %d (each enum and its array)", registered, 2*enums)
	}
}

func TestEnumArrayRoundTrip(t *testing.T) {
	ctx := context.Background()
	in := []paymentProviderCapability{"COLLECTION_CARD", "COLLECTION_MOBILE_MONEY"}
	const q = `SELECT $1::"PaymentProviderCapability"[]`

	t.Run("stock pgx cannot encode it (control)", func(t *testing.T) {
		var out []paymentProviderCapability
		if err := connect(t, false).QueryRow(ctx, q, in).Scan(&out); err == nil {
			t.Fatal("stock pgx encoded a custom enum array; the registration may be unnecessary now, revisit recon 02 §4.1")
		}
	})
	t.Run("registered", func(t *testing.T) {
		var out []paymentProviderCapability
		if err := connect(t, true).QueryRow(ctx, q, in).Scan(&out); err != nil {
			t.Fatal(err)
		}
		if len(out) != 2 || out[0] != in[0] || out[1] != in[1] {
			t.Fatalf("round trip: got %v, want %v", out, in)
		}
	})
}

// withLocalZone runs the test as if the machine were in zone (the developer's
// machine is in Africa/Nairobi, UTC+3, no DST).
func withLocalZone(t *testing.T, zone string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TZ", zone)
	saved := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = saved })
	return loc
}

func TestTimestampsAreUTCWhateverTheLocalZone(t *testing.T) {
	ctx := context.Background()
	nairobi := withLocalZone(t, "Africa/Nairobi")

	// 13:05:06.789 in Nairobi is 10:05:06.789 UTC, which is what Prisma stores.
	local := time.Date(2026, 3, 4, 13, 5, 6, 789_000_000, nairobi)
	const wantText = "2026-03-04 10:05:06.789"

	t.Run("stock pgx stores the wall clock (control)", func(t *testing.T) {
		var text string
		if err := connect(t, false).QueryRow(ctx, `SELECT $1::timestamp(3)::text`, local).Scan(&text); err != nil {
			t.Fatal(err)
		}
		if text == wantText {
			t.Fatal("stock pgx now converts to UTC; the custom codec may be unnecessary, revisit")
		}
	})

	conn := connect(t, true)

	t.Run("session TimeZone is UTC", func(t *testing.T) {
		var tz string
		if err := conn.QueryRow(ctx, `SHOW timezone`).Scan(&tz); err != nil {
			t.Fatal(err)
		}
		if tz != "UTC" {
			t.Fatalf("session TimeZone = %q, want UTC", tz)
		}
	})

	for name, arg := range map[string]any{
		"time.Time":        local,
		"*time.Time":       &local,
		"pgtype.Timestamp": pgtype.Timestamp{Time: local, Valid: true},
	} {
		t.Run("write "+name, func(t *testing.T) {
			var text string
			if err := conn.QueryRow(ctx, `SELECT $1::timestamp(3)::text`, arg).Scan(&text); err != nil {
				t.Fatal(err)
			}
			if text != wantText {
				t.Fatalf("stored %q, want %q", text, wantText)
			}
		})
	}

	t.Run("NULL stays NULL", func(t *testing.T) {
		var isNull bool
		if err := conn.QueryRow(ctx, `SELECT $1::timestamp(3) IS NULL`, pgtype.Timestamp{}).Scan(&isNull); err != nil {
			t.Fatal(err)
		}
		if !isNull {
			t.Fatal("an invalid pgtype.Timestamp was not written as NULL")
		}
	})

	t.Run("array", func(t *testing.T) {
		var text string
		if err := conn.QueryRow(ctx, `SELECT ($1::timestamp(3)[])[1]::text`, []time.Time{local}).Scan(&text); err != nil {
			t.Fatal(err)
		}
		if text != wantText {
			t.Fatalf("stored %q, want %q", text, wantText)
		}
	})

	t.Run("round trip is the same instant, in UTC", func(t *testing.T) {
		var got time.Time
		if err := conn.QueryRow(ctx, `SELECT $1::timestamp(3)`, local).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if !got.Equal(local) || got.Location() != time.UTC {
			t.Fatalf("got %v (%v), want %v in UTC", got, got.Location(), local.UTC())
		}
	})

	t.Run("CURRENT_TIMESTAMP default is now", func(t *testing.T) {
		var got time.Time
		if err := conn.QueryRow(ctx, `SELECT CURRENT_TIMESTAMP::timestamp(3)`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(got); d < -time.Minute || d > time.Minute {
			t.Fatalf("CURRENT_TIMESTAMP read back %v away from now", d)
		}
	})

	t.Run("reads a row written by Prisma", func(t *testing.T) {
		var got time.Time
		var iso string
		err := conn.QueryRow(ctx, `SELECT "createdAt", to_char("createdAt", 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')
			FROM "Country" ORDER BY "createdAt" LIMIT 1`).Scan(&got, &iso)
		if errors.Is(err, pgx.ErrNoRows) {
			t.Skip("no Country rows (seed the database)")
		}
		if err != nil {
			t.Fatal(err)
		}
		if f := got.UTC().Format("2006-01-02T15:04:05.000Z"); f != iso || got.Location() != time.UTC {
			t.Fatalf("scanned %s (%v), Prisma stored %s", f, got.Location(), iso)
		}
	})
}

func TestWithTx(t *testing.T) {
	ctx := context.Background()
	conn := connect(t, true)
	// A session setting changed inside a transaction is undone by ROLLBACK,
	// which lets this test observe commit/rollback without touching a table.
	setting := func() string {
		var v string
		if err := conn.QueryRow(ctx, `SELECT current_setting('dailybread.withtx_test', true)`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	set := func(v string) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `SELECT set_config('dailybread.withtx_test', $1, false)`, v)
			return err
		}
	}

	boom := errors.New("boom")
	if err := WithTx(ctx, conn, func(tx pgx.Tx) error { _ = set("rolled-back")(tx); return boom }); !errors.Is(err, boom) {
		t.Fatalf("WithTx returned %v, want the callback's error", err)
	}
	if v := setting(); v == "rolled-back" {
		t.Fatal("error did not roll back")
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic was swallowed")
			}
		}()
		_ = WithTx(ctx, conn, func(tx pgx.Tx) error { _ = set("panicked")(tx); panic("boom") })
	}()
	if v := setting(); v == "panicked" {
		t.Fatal("panic did not roll back")
	}

	if err := WithTx(ctx, conn, set("committed")); err != nil {
		t.Fatal(err)
	}
	if v := setting(); v != "committed" {
		t.Fatalf("setting = %q after commit", v)
	}
}
