package merchant

// Database test against the dev database; skipped when DATABASE_URL is unset.
// Its fixture is written in one transaction that is always rolled back.

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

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

func TestPostgresDirectory(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `INSERT INTO "MerchantUser" ("externalAuthId","email","isBanned","banReason","bannedAt")
		VALUES ('user_zz_iam_m','zz-iam-m@example.test',true,'fraud','2026-12-01 10:00:00')`); err != nil {
		t.Fatal(err)
	}
	dir := NewDirectory(tx)
	m, err := dir.MerchantUser(ctx, "user_zz_iam_m")
	if err != nil || m == nil || !m.IsActive || !m.IsBanned || m.BanReason == nil || *m.BanReason != "fraud" ||
		m.BannedAt == nil || m.BannedAt.UTC().Format("2006-01-02T15:04") != "2026-12-01T10:00" {
		t.Fatalf("merchant %+v %v", m, err)
	}
	if m, err := dir.MerchantUser(ctx, "nobody"); m != nil || err != nil {
		t.Fatalf("unknown merchant: %v %v", m, err)
	}
}
