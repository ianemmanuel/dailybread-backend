package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// enumTypesSQL lists every enum of the connection's schema with its array type.
// typname is the UNQUOTED catalog name (e.g. PaymentProviderCapability).
const enumTypesSQL = `
SELECT t.typname, t.oid, t.typarray
FROM pg_catalog.pg_type t
JOIN pg_catalog.pg_namespace n ON n.oid = t.typnamespace
WHERE t.typtype = 'e' AND n.nspname = current_schema()
ORDER BY t.typname`

// RegisterEnums registers every enum of the current schema, and its array type
// ("_" + name), on conn. pgx cannot encode a slice into an array of a custom
// enum until both are registered (recon 02 §4.1). Names come from the catalog
// at connect time, so a new enum needs no code change. It returns how many
// types were registered (2 per enum).
//
// This builds the same pgtype.Types that conn.LoadTypes would (EnumCodec, and
// an ArrayCodec over it), from one plain catalog query. LoadTypes is not used:
// its recursive query took ~7 s per connection for our 56 enums, returned each
// enum twice (once more as the array's element), and silently loads nothing
// for quoted names.
func RegisterEnums(ctx context.Context, conn *pgx.Conn) (int, error) {
	rows, err := conn.Query(ctx, enumTypesSQL)
	if err != nil {
		return 0, fmt.Errorf("database: list enum types: %w", err)
	}
	type enumRow struct {
		Name     string
		OID      uint32
		ArrayOID uint32
	}
	enums, err := pgx.CollectRows(rows, pgx.RowToStructByPos[enumRow])
	if err != nil {
		return 0, fmt.Errorf("database: list enum types: %w", err)
	}

	m := conn.TypeMap()
	for _, e := range enums {
		enum := &pgtype.Type{Name: e.Name, OID: e.OID, Codec: &pgtype.EnumCodec{}}
		m.RegisterType(enum)
		m.RegisterType(&pgtype.Type{Name: "_" + e.Name, OID: e.ArrayOID, Codec: &pgtype.ArrayCodec{ElementType: enum}})
	}
	return 2 * len(enums), nil
}

// registerUTCTimestamps replaces pgx's codec for `timestamp` (and its array)
// with one that converts to UTC before encoding.
//
// Every timestamp column is TIMESTAMP(3) WITHOUT TIME ZONE holding UTC, as
// Prisma writes it. pgx's default codec encodes the WALL CLOCK of a time.Time
// and drops its zone, so a time.Now() on a machine in Africa/Nairobi would be
// stored three hours ahead. Scanning already yields UTC (ScanLocation nil).
func registerUTCTimestamps(m *pgtype.Map) {
	ts := &pgtype.Type{Name: "timestamp", OID: pgtype.TimestampOID, Codec: &utcTimestampCodec{}}
	m.RegisterType(ts)
	m.RegisterType(&pgtype.Type{Name: "_timestamp", OID: pgtype.TimestampArrayOID, Codec: &pgtype.ArrayCodec{ElementType: ts}})
}

type utcTimestampCodec struct{ pgtype.TimestampCodec }

func (c *utcTimestampCodec) PlanEncode(m *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	switch value.(type) {
	case time.Time, pgtype.Timestamp:
		// Plan for pgtype.Timestamp, then hand it a UTC copy of the value.
		next := c.TimestampCodec.PlanEncode(m, oid, format, pgtype.Timestamp{})
		if next == nil {
			return nil
		}
		return utcEncodePlan{next: next}
	}
	// Pointers, driver.Valuer etc. are unwrapped by pgx and planned again,
	// so they reach the case above.
	return c.TimestampCodec.PlanEncode(m, oid, format, value)
}

type utcEncodePlan struct{ next pgtype.EncodePlan }

func (p utcEncodePlan) Encode(value any, buf []byte) ([]byte, error) {
	var ts pgtype.Timestamp
	switch v := value.(type) {
	case time.Time:
		ts = pgtype.Timestamp{Time: v.UTC(), Valid: true}
	case pgtype.Timestamp:
		ts = v
		ts.Time = v.Time.UTC()
	default:
		return nil, fmt.Errorf("database: utc timestamp codec cannot encode %T", value)
	}
	return p.next.Encode(ts, buf)
}
