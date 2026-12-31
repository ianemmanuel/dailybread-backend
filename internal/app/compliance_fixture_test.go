package app

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // what S3 calls an ETag
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/health"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/objectstore"
)

// The Compliance tests run the real server: its router, its realms (test Clerk
// instances), Merchant Management and Compliance wired as newModules wires
// them, on a throwaway database. Only the bucket is a fake.

// bucket is an in-memory private bucket.
type bucket struct {
	mu      sync.Mutex
	objects map[string][]byte
	put     string // the last key a client was given
	links   int
	onCopy  func(from string)
}

func tag(b []byte) string { s := md5.Sum(b); return `"` + hex.EncodeToString(s[:]) + `"` } //nolint:gosec // an ETag

func (*bucket) Enabled() bool { return true }

func (b *bucket) PresignPutSized(_ context.Context, key, _ string, _ int64) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.put = key
	return "https://bucket.example/" + key + "?signed", nil
}

func (b *bucket) PresignView(_ context.Context, key string, _ time.Duration) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.links++
	return "https://bucket.example/view?" + tag([]byte(key)), nil
}

func (b *bucket) Head(_ context.Context, key string) (objectstore.Object, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.objects[key]
	if !ok {
		return objectstore.Object{}, objectstore.ErrObjectNotFound
	}
	return objectstore.Object{Size: int64(len(o)), ETag: tag(o)}, nil
}

func (b *bucket) Get(_ context.Context, key, etag string, _ int64) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.objects[key]
	if !ok {
		return nil, objectstore.ErrObjectNotFound
	}
	if etag != "" && etag != tag(o) {
		return nil, objectstore.ErrObjectChanged
	}
	return bytes.Clone(o), nil
}

func (b *bucket) CopyIfMatch(_ context.Context, from, etag, to, _ string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.onCopy != nil {
		b.onCopy(from)
	}
	o, ok := b.objects[from]
	if !ok {
		return "", objectstore.ErrObjectNotFound
	}
	if etag != tag(o) {
		return "", objectstore.ErrObjectChanged
	}
	b.objects[to] = bytes.Clone(o)
	return tag(o), nil
}

func (b *bucket) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objects, key)
	return nil
}

func (b *bucket) store(key string, body []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.objects[key] = body
}

func (b *bucket) keys(prefix string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for k := range b.objects {
		if strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

func pdf(s string) []byte { return []byte("%PDF-1.7\n" + s + "\n%%EOF") }

// emptyDB is a new database, dropped at the end, and the migrations in order.
func emptyDB(t *testing.T) (dbURL string, migrations []string) {
	t.Helper()
	u, drop := newDB(t, "template0")
	t.Cleanup(drop)
	return u, migrationFiles(t)
}

func migrationFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "db", "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations (%v)", err)
	}
	sort.Strings(files)
	return files
}

// newDB copies a database nobody is connected to.
func newDB(t *testing.T, template string) (dbURL string, drop func()) {
	t.Helper()
	base := os.Getenv("DATABASE_URL")
	if base == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	r := make([]byte, 6)
	_, _ = rand.Read(r)
	name := "app_test_" + hex.EncodeToString(r)
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name+` TEMPLATE `+template); err != nil {
		_ = admin.Close(ctx)
		t.Skipf("cannot create a throwaway database (needs CREATEDB): %v", err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String(), func() {
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
		_ = admin.Close(context.Background())
	}
}

// built is a database with every migration, made by the first test that needs one
// and copied for each: replaying them all takes seconds. TestMain drops it.
var built struct {
	name string
	drop func()
}

func TestMain(m *testing.M) {
	code := m.Run()
	if built.drop != nil {
		built.drop()
	}
	os.Exit(code)
}

func migrate(t *testing.T, dbURL string, files []string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS extensions; CREATE EXTENSION IF NOT EXISTS postgis SCHEMA extensions`); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		sql, err := os.ReadFile(f) //nolint:gosec // our own migrations
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
}

func openDB(t *testing.T, dbURL string) *pgxpool.Pool {
	t.Helper()
	pool, err := database.Open(context.Background(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// throwaway is a pool on a new database with every migration. pool is
// more of its URL, such as "pool_max_conns=3".
func throwaway(t *testing.T, pool ...string) *pgxpool.Pool {
	t.Helper()
	if built.name == "" {
		files := migrationFiles(t)
		at, drop := newDB(t, "template0")
		migrate(t, at, files)
		parsed, err := url.Parse(at)
		if err != nil {
			t.Fatal(err)
		}
		built.name, built.drop = strings.TrimPrefix(parsed.Path, "/"), drop
	}
	u, drop := newDB(t, built.name)
	t.Cleanup(drop)
	return openDB(t, strings.Join(append([]string{u}, pool...), "&"))
}

type open struct{}

func (open) OpenForMerchantOnboarding(context.Context, string) (bool, error) { return true, nil }

type cfx struct {
	internal           string // the internal API secret
	t                  *testing.T
	db                 *pgxpool.Pool
	m                  modules
	h                  http.Handler
	files              *bucket
	admins, merchants  *iamtest.Instance
	country, elsewhere string
	city, city2, mtype string
	granter            string
	n                  int
}

// who calls: a token, with the ids behind it.
type who struct{ token, id, merchant string }

func newCfx(t *testing.T, pool ...string) *cfx {
	t.Helper()
	f := &cfx{t: t, db: throwaway(t, pool...), files: &bucket{objects: map[string][]byte{}}, admins: iamtest.NewInstance("admin"), merchants: iamtest.NewInstance("merchant")}
	t.Cleanup(f.admins.Close)
	t.Cleanup(f.merchants.Close)
	realms := map[auth.Audience]config.ClerkRealm{
		auth.Admin:    {Issuer: f.admins.Issuer, JWKSURL: f.admins.JWKSURL(), AuthorizedParties: []string{origins[auth.Admin]}},
		auth.Merchant: {Issuer: f.merchants.Issuer, JWKSURL: f.merchants.JWKSURL(), AuthorizedParties: []string{origins[auth.Merchant]}},
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	f.internal = fakeSecret('k')
	f.m = newModules(Deps{Config: config.Config{Clerk: realms, InternalAPISecret: f.internal}, Log: log, DB: f.db})
	f.m.compliance.UseObjectStore(f.files)
	f.m.merchant.UseOnboarding(open{}) // whether a country is ready to launch is not this test's
	f.h = buildRouter(health.New(nil), f.m.authenticators(), f.m.enabled()).Handler()
	if _, err := iam.SyncAdminCatalog(context.Background(), f.db, iam.CatalogOptions{Apply: true}); err != nil {
		t.Fatal(err)
	}
	for i, p := range []*string{&f.country, &f.elsewhere} {
		*p = f.one(`INSERT INTO "Country" ("name","code","currency","phoneCode","slug","status","timezones") VALUES ($1,$2,'KES',$3,$4,'ACTIVE','{Africa/Nairobi}') RETURNING "id"`,
			fmt.Sprintf("ZZ C%d", i), fmt.Sprintf("Z%d", i), fmt.Sprintf("+99%d", i), fmt.Sprintf("zz-c%d", i))
	}
	for i, p := range []*string{&f.city, &f.city2} {
		*p = f.one(`INSERT INTO "City" ("name","countryId","status") VALUES ($1,$2,'ACTIVE') RETURNING "id"`, fmt.Sprintf("ZZ City %d", i), f.country)
	}
	f.mtype = f.one(`INSERT INTO "MerchantType" ("name","slug") VALUES ('ZZ Type','zz-type') RETURNING "id"`)
	f.exec(`INSERT INTO "MerchantTypeCountry" ("merchantTypeId","countryId","status") VALUES ($1,$2,'ACTIVE')`, f.mtype, f.country)
	f.granter = f.one(`INSERT INTO "AdminUser" ("email","firstName","lastName","isActive","status") VALUES ('zz-granter@example.test','G','G',true,'active') RETURNING "id"`)
	return f
}

func (f *cfx) one(sql string, args ...any) string {
	f.t.Helper()
	var v string
	if err := f.db.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		f.t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

func (f *cfx) count(sql string, args ...any) int {
	f.t.Helper()
	var v int
	if err := f.db.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		f.t.Fatalf("%v\n%s", err, sql)
	}
	return v
}

func (f *cfx) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatalf("%v\n%s", err, sql)
	}
}

func (f *cfx) seq() int { f.n++; return f.n }

// admin is an admin of a country ("" for all) holding the keys, in the first
// role whose real pool has them all.
func (f *cfx) admin(country string, keys ...iam.PermissionKey) who {
	f.t.Helper()
	n := f.seq()
	ext := fmt.Sprintf("user_admin_%d", n)
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = string(k)
	}
	role := f.one(`SELECT COALESCE((SELECT r."id" FROM "AdminRole" r WHERE r."name" IN ('merchant_ops','operations_admin','customer_care') AND NOT EXISTS (
		SELECT 1 FROM unnest($1::text[]) k WHERE NOT EXISTS (SELECT 1 FROM "AdminRolePermission" rp JOIN "AdminPermission" p ON p."id"=rp."permissionId" WHERE rp."roleId"=r."id" AND p."key"=k))
		ORDER BY r."name"='customer_care', r."name" LIMIT 1), '')`, names)
	if role == "" {
		f.t.Fatalf("no role may hold %v", names)
	}
	id := f.one(`INSERT INTO "AdminUser" ("email","externalAuthId","firstName","lastName","isActive","status","roleId") VALUES ($1,$2,'Ada',$3,true,'active',$4) RETURNING "id"`,
		fmt.Sprintf("zz-admin-%d@example.test", n), ext, fmt.Sprintf("No%d", n), role)
	if country == "" {
		f.exec(`INSERT INTO "AdminUserScope" ("adminUserId","scopeType") VALUES ($1,'GLOBAL')`, id)
	} else {
		f.exec(`INSERT INTO "AdminUserScope" ("adminUserId","scopeType","countryId") VALUES ($1,'COUNTRY',$2)`, id, country)
	}
	for _, k := range keys {
		f.one(`INSERT INTO "AdminUserPermission" ("adminUserId","permissionId","grantedById") SELECT $1, "id", $2 FROM "AdminPermission" WHERE "key" = $3 RETURNING "id"`, id, f.granter, string(k))
	}
	return who{token: f.admins.Token(ext, origins[auth.Admin]), id: id}
}

func (f *cfx) user() who {
	n := f.seq()
	ext := fmt.Sprintf("user_merchant_%d", n)
	id := f.one(`INSERT INTO "MerchantUser" ("externalAuthId","email") VALUES ($1,$2) RETURNING "id"`, ext, fmt.Sprintf("zz-m-%d@example.test", n))
	return who{token: f.merchants.Token(ext, origins[auth.Merchant]), id: id}
}

// merchant is an ACTIVE merchant with its admin member.
func (f *cfx) merchant() who {
	f.t.Helper()
	u, n := f.user(), f.seq()
	app := f.one(`INSERT INTO "MerchantApplication" ("countryId","merchantTypeId","userId","status","legalBusinessName") VALUES ($1,$2,$3,'APPROVED',$4) RETURNING "id"`,
		f.country, f.mtype, u.id, fmt.Sprintf("ZZ Biz %d", n))
	u.merchant = f.one(`INSERT INTO "MerchantAccount" ("merchantTypeId","applicationId","countryId","legalBusinessName","businessEmail","businessPhone","ownerFirstName",
		"ownerLastName","businessAddress","userId","status") VALUES ($1,$2,$3,$4,$5,$6,'O','W','Road',$7,'ACTIVE') RETURNING "id"`,
		f.mtype, app, f.country, fmt.Sprintf("ZZ Biz %d", n), fmt.Sprintf("biz-%d@example.test", n), fmt.Sprintf("+99900%d", n), u.id)
	f.exec(`INSERT INTO "MerchantMember" ("merchantId","merchantUserId","role","status","outletScope","joinedAt") VALUES ($1,$2,'MERCHANT_ADMIN','ACTIVE','ALL',now())`, u.merchant, u.id)
	return u
}

func (f *cfx) outlet(merchant, status string) string {
	return f.one(`INSERT INTO "Outlet" ("merchantId","cityId","name","addressLine1","latitude","longitude","status")
		VALUES ($1,$2,$3,'1 Road',-1.28,36.82,$4) RETURNING "id"`, merchant, f.city, fmt.Sprintf("ZZ Outlet %d", f.seq()), status)
}

// rule adds a document type and what asks for it. set is extra columns.
func (f *cfx) rule(scope, action string, set map[string]any) string {
	f.t.Helper()
	name := fmt.Sprintf("ZZ %s %d", scope, f.seq())
	id := f.one(`INSERT INTO "DocumentTypeConfig" ("name","code","scope","countryId") VALUES ($1,$1,$2,$3) RETURNING "id"`, name, scope, f.country)
	f.requirement(id, scope, action, set)
	return id
}

func (f *cfx) requirement(docType, scope, action string, set map[string]any) {
	f.t.Helper()
	cols := map[string]any{"ruleId": fmt.Sprintf("rule-%d", f.seq()), "version": 1, "documentTypeId": docType, "countryId": f.country, "scope": scope, "isRequired": true,
		"severity": "CRITICAL", "enforcementAction": action, "gracePeriodDays": 0, "requiresExpiry": false, "expiryWarningDays": 30, "effectiveFrom": "2020-01-01"}
	for k, v := range set {
		cols[k] = v
	}
	var names, marks []string
	var args []any
	for k, v := range cols {
		names, args = append(names, `"`+k+`"`), append(args, fmt.Sprint(v))
		cast := ""
		switch k {
		case "version", "gracePeriodDays", "expiryWarningDays":
			cast = "::text::int"
		case "isRequired", "legallyMandatory", "requiresExpiry":
			cast = "::text::boolean"
		case "severity":
			cast = `::text::"DocumentComplianceSeverity"`
		case "enforcementAction":
			cast = `::text::"RequirementEnforcementAction"`
		case "scope":
			cast = `::text::"DocumentScope"`
		case "effectiveFrom", "effectiveTo":
			cast = "::text::timestamp"
		}
		marks = append(marks, fmt.Sprintf("$%d%s", len(args), cast))
	}
	f.exec(`INSERT INTO "DocumentRequirement" (`+strings.Join(names, ",")+`) VALUES (`+strings.Join(marks, ",")+`)`, args...)
}

type res struct {
	status  int
	code    string
	message string
	data    map[string]any
	list    []any
	raw     string
}

func (f *cfx) call(w who, method, path string, body any) res {
	f.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Authorization", "Bearer "+w.token)
	req.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(path, "/internal/") {
		req.Header.Set(auth.InternalSecretHeader, f.internal)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	var e struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	out := res{status: rec.Code, code: e.Code, message: e.Message, raw: rec.Body.String()}
	_ = json.Unmarshal(e.Data, &out.data)
	_ = json.Unmarshal(e.Data, &out.list)
	return out
}

func (f *cfx) want(r res, status int, code string) res {
	f.t.Helper()
	if r.status != status || r.code != code {
		f.t.Fatalf("got %d %q %.600s, want %d %q", r.status, r.code, r.raw, status, code)
	}
	return r
}

const (
	mer = "/api/merchant/v1"
	erp = "/api/admin/v1/merchants"
)

// upload sends one file: asks where, puts it there, and registers it.
func (f *cfx) upload(w who, base, docType string, file []byte, more map[string]any) res {
	f.t.Helper()
	p := f.want(f.call(w, "POST", base+"/presign", map[string]any{"documentTypeId": docType, "fileType": "application/pdf", "fileSize": len(file)}), 200, "")
	f.files.store(f.files.put, file)
	body := map[string]any{"documentTypeId": docType, "uploadId": p.data["uploadId"], "documentName": "licence.pdf"}
	for k, v := range more {
		body[k] = v
	}
	return f.call(w, "POST", base+"/upsert", body)
}

// give is upload and approve, for a document that is only a premise.
func (f *cfx) give(w who, reviewer who, base, kind, docType string, more map[string]any) string {
	f.t.Helper()
	r := f.want(f.upload(w, base, docType, pdf(fmt.Sprint("given ", f.seq())), more), 200, "")
	id := r.data["id"].(string)
	f.want(f.call(reviewer, "POST", erp+"/"+kind+"/"+id+"/approve", map[string]any{"version": r.data["version"]}), 200, "")
	return id
}

func (f *cfx) settle(outlet string, at time.Time) string {
	f.t.Helper()
	v, err := f.m.compliance.RecomputeOutletClearance(context.Background(), outlet, at)
	if err != nil {
		f.t.Fatal(err)
	}
	return v.Status
}
