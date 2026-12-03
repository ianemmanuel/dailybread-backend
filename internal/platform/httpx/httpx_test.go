package httpx

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// fakeAuthn verifies the bearer token "good" as a fixed principal.
type fakeAuthn struct{ audience auth.Audience }

func (f fakeAuthn) Authenticate(r *http.Request) (auth.Principal, error) {
	token, ok := auth.BearerToken(r)
	switch {
	case !ok:
		return auth.Principal{}, auth.ErrNoCredentials
	case token == "good":
		return auth.Principal{Audience: f.audience, ExternalAuthID: "user_1"}, nil
	default:
		return auth.Principal{}, auth.ErrInvalidCredentials
	}
}

// response is what a test needs from a reply.
type response struct {
	StatusCode int
	Header     http.Header
}

func serve(t *testing.T, h http.Handler, method, path string, body io.Reader, header map[string]string) (response, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, body)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return response{StatusCode: rec.Code, Header: rec.Header()}, rec.Body.String()
}

func expect(t *testing.T, res response, body string, status int, want string) {
	t.Helper()
	if res.StatusCode != status || body != want {
		t.Fatalf("got %d %s\nwant %d %s", res.StatusCode, body, status, want)
	}
}

func testRouter() *Router {
	rt := NewRouter()
	g := rt.Group(auth.Customer, fakeAuthn{auth.Customer}, "/api/customer/v1")
	whoami := func(w http.ResponseWriter, r *http.Request) error {
		p, ok := auth.PrincipalFrom(r.Context())
		if !ok {
			return OK(w, "anonymous")
		}
		return OK(w, p.ExternalAuthID)
	}
	g.Handle("GET /api/customer/v1/public", auth.Public, whoami)
	g.Handle("GET /api/customer/v1/private", auth.Required, whoami)
	var unset auth.Policy
	g.Handle("GET /api/customer/v1/unset", unset, whoami)
	g.Handle("GET /api/customer/v1/panic", auth.Public, func(http.ResponseWriter, *http.Request) error { panic("boom") })
	g.Handle("GET /api/customer/v1/fail/{kind}", auth.Public, func(w http.ResponseWriter, r *http.Request) error {
		return failures[r.PathValue("kind")]
	})
	g.Handle("POST /api/customer/v1/echo", auth.Public, func(w http.ResponseWriter, r *http.Request) error {
		var in echoRequest
		if err := DecodeValid(w, r, &in); err != nil {
			return err
		}
		return Created(w, in)
	})
	return rt
}

type echoRequest struct {
	Name string `json:"name"`
	Qty  int    `json:"qty"`
}

func (e echoRequest) Validate() []FieldError {
	var out []FieldError
	if e.Name == "" {
		out = append(out, FieldError{Field: "name", Message: "Required"})
	}
	if e.Qty < 1 {
		out = append(out, FieldError{Field: "qty", Message: "Must be at least 1"})
	}
	return out
}

var failures = map[string]error{
	"api":      fmt.Errorf("wrapped: %w", NewError(http.StatusConflict, "MERCHANT_EXISTS", "Already a merchant.")),
	"default":  NewError(http.StatusTeapot, "", "Short and stout."),
	"notfound": fmt.Errorf("store: %w", database.ErrNotFound),
	"unique": &pgconn.PgError{Code: "23505", ConstraintName: "City_countryId_code_key",
		Detail: `Key ("countryId", code)=(c1, NBO) already exists.`},
	"fk":     &pgconn.PgError{Code: "23503"},
	"down":   &pgconn.PgError{Code: "57P01"},
	"conn":   &pgconn.ConnectError{},
	"pgbug":  &pgconn.PgError{Code: "42P01"},
	"plain":  errors.New("nil pointer somewhere"),
	"fields": Validation(FieldError{Field: "items.0.qty", Message: "Too small"}, FieldError{Message: "Form-level"}),
}

func TestEnvelopeAndErrorMapping(t *testing.T) {
	h := testRouter().Handler()
	cases := []struct {
		path   string
		status int
		body   string
	}{
		{"/api/customer/v1/public", 200, `{"status":"success","data":"anonymous"}`},
		{"/api/customer/v1/fail/api", 409, `{"status":"error","message":"Already a merchant.","code":"MERCHANT_EXISTS"}`},
		{"/api/customer/v1/fail/default", 418, `{"status":"error","message":"Short and stout.","code":"API_ERROR"}`},
		{"/api/customer/v1/fail/notfound", 404, `{"status":"error","message":"Record not found.","code":"NOT_FOUND"}`},
		{"/api/customer/v1/fail/unique", 409, `{"status":"error","message":"A record with this countryId, code already exists.","code":"DUPLICATE_RECORD"}`},
		{"/api/customer/v1/fail/fk", 400, `{"status":"error","message":"Referenced record does not exist.","code":"INVALID_REFERENCE"}`},
		{"/api/customer/v1/fail/down", 503, `{"status":"error","message":"We're having trouble connecting right now. Please try again shortly.","code":"SERVICE_UNAVAILABLE"}`},
		{"/api/customer/v1/fail/conn", 503, `{"status":"error","message":"We're having trouble connecting right now. Please try again shortly.","code":"SERVICE_UNAVAILABLE"}`},
		{"/api/customer/v1/fail/pgbug", 500, `{"status":"error","message":"Internal server error.","code":"INTERNAL_SERVER_ERROR"}`},
		{"/api/customer/v1/fail/plain", 500, `{"status":"error","message":"Internal server error.","code":"INTERNAL_SERVER_ERROR"}`},
		{"/api/customer/v1/fail/fields", 400, `{"status":"error","message":"Validation failed for: items.0.qty.","code":"VALIDATION_ERROR","errors":[{"field":"items.0.qty","message":"Too small"},{"message":"Form-level"}]}`},
		{"/api/customer/v1/panic", 500, `{"status":"error","message":"Internal server error.","code":"INTERNAL_SERVER_ERROR"}`},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			res, body := serve(t, h, "GET", c.path, nil, nil)
			expect(t, res, body, c.status, c.body)
			if ct := res.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
				t.Errorf("Content-Type = %q", ct)
			}
		})
	}
}

func TestRoutePolicies(t *testing.T) {
	h := testRouter().Handler()
	const unauthorized = `{"status":"error","message":"Unauthorized","code":"INVALID_TOKEN"}`
	const missing = `{"status":"error","message":"Missing or malformed token","code":"MISSING_TOKEN"}`
	malformed := map[string]string{"Authorization": "Basic Zm9vOmJhcg=="}
	empty := map[string]string{"Authorization": "Bearer "}
	good := map[string]string{"Authorization": "Bearer good"}
	bad := map[string]string{"Authorization": "Bearer forged"}

	for _, c := range []struct {
		name, path string
		header     map[string]string
		status     int
		body       string
	}{
		{"public, anonymous", "/api/customer/v1/public", nil, 200, `{"status":"success","data":"anonymous"}`},
		{"public, verified caller is attached", "/api/customer/v1/public", good, 200, `{"status":"success","data":"user_1"}`},
		{"public, bad token stays anonymous", "/api/customer/v1/public", bad, 200, `{"status":"success","data":"anonymous"}`},
		{"required, no token", "/api/customer/v1/private", nil, 401, missing},
		{"required, not a bearer token", "/api/customer/v1/private", malformed, 401, missing},
		{"required, empty bearer token", "/api/customer/v1/private", empty, 401, missing},
		{"required, bad token", "/api/customer/v1/private", bad, 401, unauthorized},
		{"required, verified", "/api/customer/v1/private", good, 200, `{"status":"success","data":"user_1"}`},
		{"unset policy is enforced as required", "/api/customer/v1/unset", nil, 401, missing},
		{"unset policy, bad token", "/api/customer/v1/unset", bad, 401, unauthorized},
		{"unset policy, verified", "/api/customer/v1/unset", good, 200, `{"status":"success","data":"user_1"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, body := serve(t, h, "GET", c.path, nil, c.header)
			expect(t, res, body, c.status, c.body)
		})
	}
}

func TestAPrincipalFromAnotherAudienceIsIgnored(t *testing.T) {
	rt := NewRouter()
	g := rt.Group(auth.Admin, fakeAuthn{auth.Customer}, "/api/admin/v1") // misconfigured authenticator
	g.Handle("GET /api/admin/v1/x", auth.Required, func(w http.ResponseWriter, _ *http.Request) error { return OK(w, nil) })
	res, _ := serve(t, rt.Handler(), "GET", "/api/admin/v1/x", nil, map[string]string{"Authorization": "Bearer good"})
	if res.StatusCode != 401 {
		t.Fatalf("status %d, want 401", res.StatusCode)
	}
}

func TestUnmatchedRoutesAnswerTheJSON404(t *testing.T) {
	h := testRouter().Handler()
	const notFound = `{"status":"error","message":"Route not found.","code":"NOT_FOUND"}`
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/customer/v1/nope"},
		{"GET", "/"},
		{"DELETE", "/api/customer/v1/public"}, // known path, other method: 404, never 405
		{"POST", "/api/customer/v1/private"},
	} {
		res, body := serve(t, h, c.method, c.path, nil, nil)
		expect(t, res, body, 404, notFound)
	}
}

func TestDecode(t *testing.T) {
	h := testRouter().Handler()
	post := func(body string) (response, string) {
		return serve(t, h, "POST", "/api/customer/v1/echo", strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
	}
	for _, c := range []struct {
		name, in string
		status   int
		body     string
	}{
		{"valid, unknown fields ignored", `{"name":"Ugali & <beans>","qty":2,"extra":true}`, 201,
			`{"status":"success","data":{"name":"Ugali & <beans>","qty":2}}`},
		{"empty body is validated as {}", ``, 400,
			`{"status":"error","message":"Validation failed for: name, qty.","code":"VALIDATION_ERROR","errors":[{"field":"name","message":"Required"},{"field":"qty","message":"Must be at least 1"}]}`},
		{"wrong type", `{"name":"x","qty":"two"}`, 400,
			`{"status":"error","message":"Validation failed for: qty.","code":"VALIDATION_ERROR","errors":[{"field":"qty","message":"Expected number, received string"}]}`},
		{"malformed", `{"name":`, 400, `{"status":"error","message":"Malformed JSON body.","code":"INVALID_JSON"}`},
		{"two values", `{"name":"x","qty":1}{}`, 400, `{"status":"error","message":"Malformed JSON body.","code":"INVALID_JSON"}`},
		{"over 1 MB", `{"name":"` + strings.Repeat("a", MaxBodyBytes) + `","qty":1}`, 413,
			`{"status":"error","message":"Request body is too large.","code":"PAYLOAD_TOO_LARGE"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, body := post(c.in)
			expect(t, res, body, c.status, c.body)
		})
	}
}

func TestCorrelationID(t *testing.T) {
	h := testRouter().Handler()
	res, _ := serve(t, h, "GET", "/api/customer/v1/public", nil, nil)
	generated := res.Header.Get("X-Correlation-Id")
	if len(generated) != 36 || generated[14] != '4' {
		t.Fatalf("generated id %q is not a v4 UUID", generated)
	}
	res, _ = serve(t, h, "GET", "/api/customer/v1/nope", nil, map[string]string{"x-correlation-id": "from-gateway-1"})
	if got := res.Header.Get("X-Correlation-Id"); got != "from-gateway-1" {
		t.Fatalf("inbound id not echoed: %q", got)
	}
}

func TestTimeMarshalsLikeJavaScript(t *testing.T) {
	nairobi := time.FixedZone("EAT", 3*60*60)
	for in, want := range map[time.Time]string{
		time.Date(2026, 3, 4, 13, 5, 6, 789_000_000, nairobi):  `"2026-03-04T10:05:06.789Z"`,
		time.Date(2026, 3, 4, 10, 5, 6, 0, time.UTC):           `"2026-03-04T10:05:06.000Z"`,
		time.Date(2026, 3, 4, 10, 5, 6, 789_999_999, time.UTC): `"2026-03-04T10:05:06.789Z"`, // truncated, as Prisma's ms precision
	} {
		got, _ := Time(in).MarshalJSON()
		if string(got) != want {
			t.Errorf("%v → %s, want %s", in, got, want)
		}
	}
	var back Time
	if err := back.UnmarshalJSON([]byte(`"2026-03-04T13:05:06.789+03:00"`)); err != nil || back.String() != "2026-03-04T10:05:06.789Z" {
		t.Fatalf("unmarshal: %v %v", back, err)
	}
}
