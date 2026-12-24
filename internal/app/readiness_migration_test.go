package app

import (
	"context"
	"os"
	"strings"
	"testing"
)

// The outlet_readiness_finance_basis migration over a database that already has
// policies: nothing to settle goes through; a REQUIRED policy in force, which
// names no law, stops it with nothing changed, until somebody has ended it by
// the statements of docs/merchant/PLAN.md (Part 4, Deployment, step 3).
func TestFinanceBasisMigration(t *testing.T) {
	setup := func(t *testing.T) (f *cfx, apply func() error) {
		u, files := emptyDB(t)
		at := -1
		for i, n := range files {
			if strings.HasSuffix(n, "_outlet_readiness_finance_basis.sql") {
				at = i
			}
		}
		if at < 0 {
			t.Fatal("migration not found")
		}
		migrate(t, u, files[:at])
		f = &cfx{t: t, db: openDB(t, u)}
		f.country = f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug","status") VALUES ('Mig','QM','KES','+997','mig','ACTIVE') RETURNING "id"`)
		f.exec(`INSERT INTO "AdminUser" ("email","firstName","lastName","isActive","status") VALUES ('zz-owner@example.test','O','O',true,'active')`)
		sql, err := os.ReadFile(files[at])
		if err != nil {
			t.Fatal(err)
		}
		return f, func() error {
			_, err := f.db.Exec(context.Background(), string(sql)) // one implicit transaction, as Atlas runs it
			return err
		}
	}
	policy := func(f *cfx, city, activation, finance string, ended bool) string {
		if city != "" {
			city = f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ($1,$2,'ACTIVE') RETURNING "id"`, city, f.country)
		}
		return f.one(`INSERT INTO "OutletReadinessPolicy" ("countryId","cityId","activation","finance","catalogue","reason","endedAt")
			VALUES ($1,NULLIF($2,''),NULLIF($3,''),NULLIF($4,''),'REVIEW','ZZ',CASE WHEN $5::bool THEN now() END) RETURNING "id"`, f.country, city, activation, finance, ended)
	}
	const (
		preflight = `SELECT count(*)::int FROM "OutletReadinessPolicy" WHERE "finance" = 'REQUIRED' AND "endedAt" IS NULL`
		column    = `SELECT count(*)::int FROM information_schema.columns WHERE table_name = 'OutletReadinessPolicy' AND column_name = 'financeLegalBasis'`
		kept      = `SELECT string_agg(concat_ws('/', "activation", "finance", "catalogue", ("endedAt" IS NOT NULL)::text), ' ' ORDER BY "id") FROM "OutletReadinessPolicy"`
	)

	t.Run("no policy", func(t *testing.T) {
		f, apply := setup(t)
		if err := apply(); err != nil || f.count(column) != 1 {
			t.Fatal(err)
		}
	})

	t.Run("policies that require nothing of Finance, and one that no longer does", func(t *testing.T) {
		f, apply := setup(t)
		policy(f, "", "MANUAL", "", false)
		policy(f, "A", "", "REVIEW", false)
		policy(f, "B", "", "ADVISORY", false)
		policy(f, "C", "", "REQUIRED", true)
		before := f.one(kept)
		if n := f.count(preflight); n != 0 {
			t.Fatalf("the preflight finds %d", n)
		}
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		if got := f.one(kept); got != before || f.count(`SELECT count("financeLegalBasis")::int FROM "OutletReadinessPolicy"`) != 0 {
			t.Fatalf("policies: %s, were %s", got, before)
		}
	})

	t.Run("a policy in force that requires an account", func(t *testing.T) {
		f, apply := setup(t)
		id := policy(f, "A", "MANUAL", "REQUIRED", false)
		before := f.one(kept)
		if n := f.count(preflight); n != 1 {
			t.Fatalf("the preflight finds %d", n)
		}
		if err := apply(); err == nil || !strings.Contains(err.Error(), "OutletReadinessPolicy_finance_basis_check") {
			t.Fatalf("applied over it: %v", err)
		}
		if got := f.one(kept); got != before || f.count(column) != 0 {
			t.Fatalf("not left as it was: %s, was %s", got, before)
		}
		f.one(`WITH old AS (
			SELECT p.*, a."id" AS "by" FROM "OutletReadinessPolicy" p, "AdminUser" a
			WHERE p."id" = $1 AND p."endedAt" IS NULL AND a."email" = 'zz-owner@example.test' AND a."status" = 'active'
		), ended AS (
			UPDATE "OutletReadinessPolicy" p SET "endedAt" = now(), "updatedAt" = now(), "updatedByAdminId" = old."by" FROM old WHERE p."id" = old."id" RETURNING p."id"
		)
		INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata")
		SELECT old."by", 'outlet_readiness_policy.ended', 'OutletReadinessPolicy', old."id", jsonb_build_object('before', to_jsonb(old) - 'by'), jsonb_build_object('via', 'release', 'reason', 'what was decided')
		FROM old JOIN ended ON ended."id" = old."id" RETURNING "entityId"`, id)
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		// The policy is on record as it was, and its law, once there is one, is
		// named by the policy that replaces it.
		if f.one(kept) != "MANUAL/REQUIRED/REVIEW/true" ||
			f.one(`SELECT "changes"->'before'->>'finance' FROM "AuditLog" WHERE "entityId" = $1`, id) != "REQUIRED" {
			t.Fatal("history lost")
		}
		const replace = `WITH policy AS (
			INSERT INTO "OutletReadinessPolicy" ("countryId", "cityId", "merchantTypeId", "operatingFormatId", "activation", "catalogue", "inspection", "finance", "financeLegalBasis", "reason", "createdByAdminId")
			SELECT p."countryId", p."cityId", p."merchantTypeId", p."operatingFormatId", p."activation", p."catalogue", p."inspection", 'REQUIRED', NULLIF($2, ''), 'ZZ', a."id"
			FROM "OutletReadinessPolicy" p, "AdminUser" a
			WHERE p."id" = $1 AND p."endedAt" IS NOT NULL AND a."email" = 'zz-owner@example.test' AND a."status" = 'active'
			RETURNING *
		)
		INSERT INTO "AuditLog" ("adminUserId", "action", "entityType", "entityId", "changes", "metadata")
		SELECT "createdByAdminId", 'outlet_readiness_policy.created', 'OutletReadinessPolicy', "id", jsonb_build_object('after', to_jsonb(policy)), jsonb_build_object('via', 'release', 'replaces', $1::text)
		FROM policy RETURNING "entityId"`
		if code, check := f.refusedBy(replace, id, ""); code != "23514" || check != "OutletReadinessPolicy_finance_basis_check" {
			t.Fatalf("a new one without a law: %s %s", code, check)
		}
		f.one(replace, id, "ZZ Payments Act 2020, s. 4")
		if got := f.count(preflight); got != 1 {
			t.Fatalf("%d in force", got)
		}
		// Nor is the old one brought back without its law.
		f.exec(`UPDATE "OutletReadinessPolicy" SET "endedAt" = now() WHERE "endedAt" IS NULL`)
		if code, _ := f.refusedBy(`UPDATE "OutletReadinessPolicy" SET "endedAt" = NULL WHERE "id" = $1`, id); code != "23514" {
			t.Fatalf("brought back: %q", code)
		}
	})
}
