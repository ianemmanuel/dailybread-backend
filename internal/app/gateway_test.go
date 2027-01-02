package app

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/health"
)

// Every customer route this server has is one the gateway sends here: one that it does not
// goes to Express, which answers 404 (deploy/local/Caddyfile, @goCustomers).
func TestTheGatewaySendsCustomersHere(t *testing.T) {
	b, err := os.ReadFile("../../deploy/local/Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	file := strings.ReplaceAll(string(b), "\r\n", "\n")
	m := regexp.MustCompile(`@goCustomers \{\n\s*path_regexp (\S+)\n\s*\}\n\s*handle @goCustomers \{\n\s*reverse_proxy \{\$GO_UPSTREAM\}`).FindStringSubmatch(file)
	if m == nil {
		t.Fatal("no @goCustomers, or it has more conditions, or goes elsewhere")
	}
	ours := regexp.MustCompile(m[1])
	mods, seen, param := newModules(Deps{}), map[string]bool{}, regexp.MustCompile(`\{[^}]+\}`)
	for _, r := range buildRouter(health.New(nil), mods.authenticators(), mods.enabled()).Routes() {
		for _, p := range []string{custMe, custAddresses, strings.TrimSuffix(custMarkets, "/") + "/{slug}", custAdmin + "/"} {
			if r.Path != p && !strings.HasPrefix(r.Path, strings.TrimSuffix(p, "/")+"/") || strings.Contains(r.Path, "/stores") {
				continue
			}
			seen[r.Method+" "+r.Path] = true
			if at := param.ReplaceAllString(r.Path, "x1"); !ours.MatchString(at) {
				t.Errorf("%s %s goes to Express", r.Method, at)
			}
		}
	}
	for _, want := range []string{"POST " + custMe + "/close", "POST " + custAdmin + "/accounts/{id}/close", "PATCH " + custMe} {
		if !seen[want] {
			t.Errorf("%s was not looked at", want)
		}
	}
	for _, other := range []string{custMe + "/closer", custMe + "/close/x", custMe + "x", "/x" + custMe + "/close", "/api/merchant/v1/me/close"} {
		if ours.MatchString(other) {
			t.Errorf("%s comes here", other)
		}
	}
}
