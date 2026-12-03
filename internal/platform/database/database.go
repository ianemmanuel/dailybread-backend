// Package database opens the Postgres pool and owns the connection-level rules
// every module relies on:
//
//   - every Postgres enum, and its array type, is registered on each connection
//     (pgx cannot encode a slice into an array of a custom enum otherwise;
//     recon 02 §4.1);
//   - TIMESTAMP columns are written and read as UTC, independent of the
//     machine's local zone, as Prisma does (Go ADR-0001 rule 4);
//   - the session TimeZone is UTC, so CURRENT_TIMESTAMP defaults agree.
package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is what a store returns when the row asked for does not exist.
// httpx maps it to 404 NOT_FOUND. A bare pgx.ErrNoRows is NOT mapped: a store
// decides that "no rows" means "not found" (Go ADR-0001 rule 4).
var ErrNotFound = errors.New("record not found")

// Open parses url, applies the connection rules and connects. It pings once,
// so a bad URL or an unreachable server fails at startup, not on first use.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// pgx's parse errors can quote the URL; never pass them on.
		return nil, errors.New("database: DATABASE_URL could not be parsed")
	}
	Configure(cfg.ConnConfig)
	cfg.AfterConnect = AfterConnect

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("database: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("database: ping: %w", err)
	}
	return pool, nil
}

// Configure applies the session settings to a connection config. Exported for
// tests and tools that open a single pgx.Conn.
func Configure(cfg *pgx.ConnConfig) {
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["timezone"] = "UTC"
}

// AfterConnect registers the UTC timestamp codec and every enum on conn. It is
// the pool's AfterConnect hook; call it yourself on a hand-opened pgx.Conn.
func AfterConnect(ctx context.Context, conn *pgx.Conn) error {
	registerUTCTimestamps(conn.TypeMap())
	if _, err := RegisterEnums(ctx, conn); err != nil {
		return err
	}
	return nil
}
