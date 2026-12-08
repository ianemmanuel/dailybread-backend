package database

import (
	"context"
	"testing"
)

// PostGIS is created outside Atlas (ADR-0004), so no migration proves it is
// there: this does. The connection keeps search_path=public, so every name is
// schema-qualified, as the application's queries must be.
func TestPostGISIsInSchemaExtensions(t *testing.T) {
	ctx := context.Background()
	conn := connect(t, true)

	var schema string
	err := conn.QueryRow(ctx, `
		SELECT n.nspname
		FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
		WHERE e.extname = 'postgis'`).Scan(&schema)
	if err != nil {
		t.Fatalf("postgis is not installed (docs/plans/postgis-volume.md): %v", err)
	}
	if schema != "extensions" {
		t.Fatalf("postgis is in schema %q, want extensions", schema)
	}

	// ST_Covers includes the edge; ST_Contains would not (ADR-0004 §6).
	const covers = `
		SELECT extensions.ST_Covers(
			extensions.ST_MakeEnvelope(36.7, -1.4, 36.9, -1.2, 4326),
			extensions.ST_SetSRID(extensions.ST_MakePoint($1::float8, $2::float8), 4326))`
	for _, c := range []struct {
		name     string
		lng, lat float64
		want     bool
	}{
		{"inside", 36.8, -1.3, true},
		{"on the edge", 36.7, -1.3, true},
		{"outside", 37.0, -1.3, false},
		{"longitude and latitude swapped", -1.3, 36.8, false},
	} {
		var got bool
		if err := conn.QueryRow(ctx, covers, c.lng, c.lat).Scan(&got); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s: covered = %v, want %v", c.name, got, c.want)
		}
	}
}
