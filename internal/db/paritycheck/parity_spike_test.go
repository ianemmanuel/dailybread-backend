// Package paritycheck runs the parity-spike queries (db/queries/parity_spike.sql)
// against a real database built by `atlas migrate apply`. Every test runs in a
// transaction that is rolled back, so it leaves nothing behind.
//
//	PARITY_DATABASE_URL=postgres://...  go test ./internal/db/paritycheck/ -v
//
// Skipped when PARITY_DATABASE_URL is unset. NOT product code: delete with the
// spike queries when the first Go module lands.
package paritycheck

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/db/dbgen"
)

func begin(t *testing.T) (*dbgen.Queries, pgx.Tx) {
	t.Helper()
	url := os.Getenv("PARITY_DATABASE_URL")
	if url == "" {
		t.Skip("PARITY_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	// pgx cannot encode a Go slice into an array of a CUSTOM enum type until the
	// enum and its array type are registered on the connection. Without this,
	// SpikeInsertPaymentProvider fails: "unable to encode ... for unknown type
	// (OID n): cannot find encode plan". The Go foundation must do this for every
	// enum (e.g. in pgxpool.Config.AfterConnect).
	// Trap: LoadTypes wants the UNQUOTED catalog names (array = "_" + name).
	// Quoted names (`"PaymentProviderCapability"`) silently load nothing.
	if os.Getenv("PARITY_SKIP_TYPE_REGISTRATION") == "" {
		names := []string{
			"PaymentProviderCapability", "_PaymentProviderCapability",
			"PaymentMethodType", "_PaymentMethodType",
		}
		types, err := conn.LoadTypes(ctx, names)
		if err != nil || len(types) == 0 {
			t.Fatalf("load enum types: %d loaded, err=%v", len(types), err)
		}
		conn.TypeMap().RegisterTypes(types)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	return dbgen.New(tx), tx
}

func TestEnumArraysRoundTrip(t *testing.T) {
	q, _ := begin(t)
	ctx := context.Background()
	caps := []dbgen.PaymentProviderCapability{
		dbgen.PaymentProviderCapabilityCOLLECTIONCARD,
		dbgen.PaymentProviderCapabilityCOLLECTIONMOBILEMONEY,
	}
	methods := []dbgen.PaymentMethodType{dbgen.PaymentMethodTypeMOBILEMONEY, dbgen.PaymentMethodTypeCARD}

	if _, err := q.SpikeInsertPaymentProvider(ctx, dbgen.SpikeInsertPaymentProviderParams{
		ID: "parity-spike-provider", Code: "PARITY_SPIKE", Name: "Parity spike",
		Capabilities: caps, MethodTypes: methods, SupportedCurrencies: []string{"KES", "UGX"},
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, err := q.SpikeGetPaymentProvider(ctx, "parity-spike-provider")
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !slices.Equal(got.Capabilities, caps) || !slices.Equal(got.MethodTypes, methods) ||
		!slices.Equal(got.SupportedCurrencies, []string{"KES", "UGX"}) {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if got.Status != dbgen.FinanceReferenceStatusACTIVE || !got.CreatedAt.Valid || !got.UpdatedAt.Valid {
		t.Fatalf("defaults not applied: status=%q createdAt=%v updatedAt=%v", got.Status, got.CreatedAt, got.UpdatedAt)
	}
}

// Postgres infers the ON CONFLICT arbiter before any foreign-key check. If the
// partial unique index did NOT match, the error would be 42P10 ("no unique or
// exclusion constraint matching"); reaching the FK check (23503) proves it matched.
func TestPartialUniqueIndexIsTheConflictArbiter(t *testing.T) {
	q, _ := begin(t)
	ctx := context.Background()
	_, err := q.SpikeInsertMenuItemIfNameFree(ctx, dbgen.SpikeInsertMenuItemIfNameFreeParams{
		ID: "parity-spike-dish", MerchantId: "no-such-merchant", Name: "Mains", BasePriceMinor: 100,
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
		t.Fatalf("want FK violation 23503 (arbiter matched), got %v", err)
	}
	rows, err := q.SpikeListLiveMenuItems(context.Background(), "no-such-merchant")
	if err == nil {
		t.Fatalf("transaction should be aborted after the FK error, got %d rows", len(rows))
	}
}

func TestJSONBRoundTrip(t *testing.T) {
	q, _ := begin(t)
	ctx := context.Background()
	row, err := q.SpikeInsertWebhookEvent(ctx, dbgen.SpikeInsertWebhookEventParams{
		ID: "parity-spike-event", Provider: "spike", ProviderEventId: "evt_1", EventType: "test",
		Payload: []byte(`{"amountMinor": 1500, "currency": "KES"}`),
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if row.Status != dbgen.ProviderWebhookEventStatusRECEIVED || !row.ReceivedAt.Valid {
		t.Fatalf("defaults not applied: %+v", row)
	}
	// jsonb normalises key order and spacing; compare semantically.
	if string(row.Payload) != `{"currency": "KES", "amountMinor": 1500}` {
		t.Fatalf("payload: %s", row.Payload)
	}
}
