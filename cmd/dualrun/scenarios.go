package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The 8F-2a scenarios (8F plan §1.2 W1, W5-W8, W13): every outcome the
// Express service can produce, each from the actors who decide it. Steps run
// in order on both sides; state carries from one step to the next.
//
// Placeholders, resolved per side: {id:NAME} a fixture admin, {new:NAME} the
// admin whose email is NAME's (created by a step), {ver:NAME} that admin's
// current updatedAt as the ERP sends it, {role:ROLE} a role id ("-" for
// "_"), {email:NAME} a fixture email, {country} {areaA} {areaOff} {kenya}.

type scenario struct {
	name  string
	steps []step
}

// retired says why a scenario has no Express side any more ("" = run it).
func (r *runner) retired(sc scenario) string {
	switch sc.name {
	case cliScenario:
		return cliRetired(r.expressDir)
	case countriesScenario:
		return countryRetired(r.expressDir)
	}
	return iamRetired(r.expressDir)
}

const cliScenario = "8F-2e super-admin CLI"

func s(v string) *string { return &v }

const users = "/api/admin/v1/users"

func req(name, actor, method, path string, body *string) step {
	return step{name: name, actor: actor, method: method, path: path, body: body}
}

func (r *runner) scenarios() []scenario {
	countryScope := `[{"scopeType":"COUNTRY","countryId":"{country}"}]`
	marketScope := `[{"scopeType":"MARKET","countryId":"{country}","marketplaceAreaId":"{areaA}"}]`
	return []scenario{
		{"W1 create", []step{
			req("no body", "idglobal", "POST", users, nil),
			{name: "empty JSON body", actor: "idglobal", method: "POST", path: users, body: s("")},
			req("array body", "idglobal", "POST", users, s(`[]`)),
			req("missing fields", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B"}`)),
			req("falsy roleId", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":0}`)),
			req("non-string email", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":7,"roleId":"{role:finance}"}`)),
			req("permission keys", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","permissionKeys":["admin_users:accounts:create"]}`)),
			req("permission keys not array", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","permissionKeys":"x"}`)),
			req("empty permission keys", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"{email:w1-empty-keys}","roleId":"{role:finance}","permissionKeys":[],"scopes":[{"scopeType":"GLOBAL"}]}`)),
			req("no permission", "ops", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}"}`)),
			req("market-scoped provisioner", "opsmarket", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}"}`)),
			req("unknown role", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"nope","scopes":`+countryScope+`}`)),
			req("no scopes", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}"}`)),
			req("two scopes", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"GLOBAL"},{"scopeType":"GLOBAL"}]}`)),
			req("scope not array", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":{"scopeType":"GLOBAL"}}`)),
			req("scope entry a string", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":["GLOBAL"]}`)),
			req("unknown scope type", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"PLANET"}]}`)),
			req("global with country", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"GLOBAL","countryId":"{country}"}]}`)),
			req("country with market", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"COUNTRY","countryId":"{country}","marketplaceAreaId":"{areaA}"}]}`)),
			req("market without area", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"MARKET","countryId":"{country}"}]}`)),
			req("unknown country", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"COUNTRY","countryId":"nope"}]}`)),
			req("unknown market", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"MARKET","countryId":"{country}","marketplaceAreaId":"nope"}]}`)),
			req("market of another country", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"MARKET","countryId":"{kenya}","marketplaceAreaId":"{areaA}"}]}`)),
			req("draft market", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"MARKET","countryId":"{country}","marketplaceAreaId":"{areaOff}"}]}`)),
			req("a city is no scope", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"CITY","countryId":"{country}","cityId":"x"}]}`)),
			req("super_admin not assignable", "super", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:super-admin}","scopes":[{"scopeType":"GLOBAL"}]}`)),
			req("role/scope mismatch", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:identity-admin}","scopes":`+marketScope+`}`)),
			req("outside own scope", "idcountry", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":[{"scopeType":"GLOBAL"}]}`)),
			req("other country", "idkenya", "POST", users, s(`{"firstName":"A","lastName":"B","email":"x@y.z","roleId":"{role:finance}","scopes":`+countryScope+`}`)),
			req("duplicate email", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"  {email:t-ops}  ","roleId":"{role:finance}","scopes":`+countryScope+`}`)),
			req("duplicate employee id", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"{email:w1-dup-emp}","employeeId":"E-1","roleId":"{role:finance}","scopes":`+countryScope+`}`)),
			req("employee id not a string", "idglobal", "POST", users, s(`{"firstName":"A","lastName":"B","email":"{email:w1-emp-num}","employeeId":12,"roleId":"{role:finance}","scopes":`+countryScope+`}`)),
			req("created, country", "idcountry", "POST", users, s(`{"firstName":"  Ada ","middleName":"","lastName":"Lovelace","email":"{email:w1-country}","employeeId":"E-77","roleId":"{role:merchant-ops}","scopes":`+countryScope+`}`)),
			req("created, market, upper-case email", "idglobal", "POST", users, s(`{"firstName":"Grace","middleName":"B","lastName":"Hopper","email":" {upper:w1-market}","roleId":"{role:finance}","scopes":`+marketScope+`}`)),
			req("created, global", "super", "POST", users+"/", s(`{"firstName":"Alan","lastName":"Turing","email":"{email:w1-global}","roleId":"{role:identity-admin}","scopes":[{"scopeType":"GLOBAL","countryId":null}]}`)),
			req("unknown fields ignored", "idglobal", "POST", users, s(`{"firstName":"K","lastName":"J","email":"{email:w1-extra}","roleId":"{role:courier-ops}","scopes":`+countryScope+`,"status":"active","isActive":false}`)),
		}},
		{"W5 role", []step{
			req("no body", "idglobal", "PATCH", users+"/{id:t-ops}/role", nil),
			req("missing roleId", "idglobal", "PATCH", users+"/{id:t-ops}/role", s(`{}`)),
			req("permission keys refused", "idglobal", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:finance}","permissionKeys":[]}`)),
			req("scopes refused", "idglobal", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:finance}","scopes":[]}`)),
			req("no permission", "ops", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:finance}"}`)),
			req("unknown target", "idglobal", "PATCH", users+"/nope/role", s(`{"roleId":"{role:finance}"}`)),
			req("out-of-scope target is 404", "idkenya", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:finance}"}`)),
			req("self", "idglobal", "PATCH", users+"/{id:idglobal}/role", s(`{"roleId":"{role:finance}"}`)),
			req("super_admin target", "idglobal", "PATCH", users+"/{id:t-super}/role", s(`{"roleId":"{role:finance}"}`)),
			req("unknown role", "idglobal", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"nope"}`)),
			req("super_admin not assignable", "super", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:super-admin}"}`)),
			req("scope incompatible", "idglobal", "PATCH", users+"/{id:t-market}/role", s(`{"roleId":"{role:identity-admin}"}`)),
			req("deactivated", "idglobal", "PATCH", users+"/{id:t-deact}/role", s(`{"roleId":"{role:finance}"}`)),
			req("bad version", "idglobal", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:finance}","expectedUpdatedAt":"yesterday"}`)),
			req("version not a string", "idglobal", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:finance}","expectedUpdatedAt":5}`)),
			req("stale version", "idglobal", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:finance}","expectedUpdatedAt":"2020-01-01T00:00:00.000Z"}`)),
			req("same role", "idglobal", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:merchant-ops}","expectedUpdatedAt":"{ver:t-ops}"}`)),
			req("changed, grants cleared", "idcountry", "PATCH", users+"/{id:t-ops}/role", s(`{"roleId":"{role:finance}","expectedUpdatedAt":"{ver:t-ops}"}`)),
			req("changed, no role before", "idglobal", "PATCH", users+"/{id:t-norole}/role", s(`{"roleId":"{role:customer-care}"}`)),
			req("changed, no scope", "idglobal", "PATCH", users+"/{id:t-noscope}/role", s(`{"roleId":"{role:finance}"}`)),
			req("created admin", "idglobal", "PATCH", users+"/{new:w1-country}/role", s(`{"roleId":"{role:customer-care}","expectedUpdatedAt":"{ver:w1-country}"}`)),
		}},
		{"W6 scopes", []step{
			req("no body", "idglobal", "PATCH", users+"/{id:t-market}/scopes", nil),
			req("missing scopes", "idglobal", "PATCH", users+"/{id:t-market}/scopes", s(`{}`)),
			req("permission keys refused", "idglobal", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":`+countryScope+`,"permissionKeys":[]}`)),
			req("no permission", "opsmarket", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":`+countryScope+`}`)),
			req("out-of-scope target", "idkenya", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":`+countryScope+`}`)),
			req("self", "idcountry", "PATCH", users+"/{id:idcountry}/scopes", s(`{"scopes":`+countryScope+`}`)),
			req("outside own scope", "idcountry", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":[{"scopeType":"GLOBAL"}]}`)),
			req("into another country", "idcountry", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":[{"scopeType":"COUNTRY","countryId":"{kenya}"}]}`)),
			req("role does not allow", "idglobal", "PATCH", users+"/{id:t-idadmin}/scopes", s(`{"scopes":`+marketScope+`}`)),
			req("draft market", "idglobal", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":[{"scopeType":"MARKET","countryId":"{country}","marketplaceAreaId":"{areaOff}"}]}`)),
			req("same scope", "idglobal", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":`+marketScope+`}`)),
			req("stale version", "idglobal", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":`+countryScope+`,"expectedUpdatedAt":"2020-01-01T00:00:00.000Z"}`)),
			req("market to country", "idcountry", "PATCH", users+"/{id:t-market}/scopes", s(`{"scopes":`+countryScope+`,"expectedUpdatedAt":"{ver:t-market}"}`)),
			req("invalid market scope repaired", "idglobal", "PATCH", users+"/{id:t-market-off}/scopes", s(`{"scopes":`+marketScope+`}`)),
			req("none to global", "idglobal", "PATCH", users+"/{id:t-noscope}/scopes", s(`{"scopes":[{"scopeType":"GLOBAL"}]}`)),
			req("idadmin country to global", "super", "PATCH", users+"/{id:t-idadmin}/scopes", s(`{"scopes":[{"scopeType":"GLOBAL"}]}`)),
		}},
		{"W7 assignment", []step{
			req("no body", "idglobal", "PUT", users+"/{id:t-global}/assignment", nil),
			req("nothing", "idglobal", "PUT", users+"/{id:t-global}/assignment", s(`{}`)),
			req("permission keys refused", "idglobal", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:finance}","scopes":`+countryScope+`,"permissionKeys":["x"]}`)),
			req("missing scopes", "idglobal", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:finance}"}`)),
			req("no permission", "ops", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:finance}","scopes":`+countryScope+`}`)),
			req("unknown target", "idglobal", "PUT", users+"/nope/assignment", s(`{"roleId":"{role:finance}","scopes":`+countryScope+`}`)),
			req("country admin, global target", "idcountry", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:finance}","scopes":`+countryScope+`}`)),
			req("unchanged", "idglobal", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:finance}","scopes":[{"scopeType":"GLOBAL"}]}`)),
			req("role/scope mismatch", "idglobal", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:identity-admin}","scopes":`+marketScope+`}`)),
			req("stale version", "idglobal", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:finance}","scopes":`+countryScope+`,"expectedUpdatedAt":"2020-01-01T00:00:00.000Z"}`)),
			req("scope only", "idglobal", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:finance}","scopes":`+countryScope+`,"expectedUpdatedAt":"{ver:t-global}"}`)),
			req("role only", "idcountry", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:courier-ops}","scopes":`+countryScope+`}`)),
			req("both", "idcountry", "PUT", users+"/{id:t-global}/assignment", s(`{"roleId":"{role:merchant-ops}","scopes":`+marketScope+`}`)),
			req("created admin", "super", "PUT", users+"/{new:w1-global}/assignment", s(`{"roleId":"{role:identity-admin}","scopes":`+countryScope+`}`)),
			req("deactivated", "idglobal", "PUT", users+"/{id:t-deact}/assignment", s(`{"roleId":"{role:finance}","scopes":`+countryScope+`}`)),
		}},
		{"W8 profile", []step{
			req("no body", "idglobal", "PATCH", users+"/{id:t-edit}/profile", nil),
			req("email refused", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"email":"a@b.c"}`)),
			req("authority fields refused", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"roleId":"x","status":"active","firstName":"Z"}`)),
			req("nothing", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{}`)),
			req("no permission", "opsmarket", "PATCH", users+"/{id:t-edit}/profile", s(`{"firstName":"Z"}`)),
			req("out-of-scope", "idkenya", "PATCH", users+"/{id:t-edit}/profile", s(`{"firstName":"Z"}`)),
			req("deactivated", "idglobal", "PATCH", users+"/{id:t-deact}/profile", s(`{"firstName":"Z"}`)),
			req("first name blank", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"firstName":"   "}`)),
			req("first name not a string", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"firstName":4}`)),
			req("last name too long", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"lastName":"`+longName+`"}`)),
			req("astral characters count twice", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"lastName":"`+astral+`"}`)),
			req("duplicate employee id", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"employeeId":"E-1"}`)),
			req("stale version", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"firstName":"Z","expectedUpdatedAt":"2020-01-01T00:00:00.000Z"}`)),
			req("same values", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"firstName":"Dual","middleName":"Q","employeeId":"E-9"}`)),
			req("edited", "idcountry", "PATCH", users+"/{id:t-edit}/profile", s(`{"firstName":" Zed ","middleName":"","lastName":"Écrit","employeeId":" E-10 ","expectedUpdatedAt":"{ver:t-edit}"}`)),
			req("middle name null", "idglobal", "PATCH", users+"/{id:t-edit}/profile", s(`{"middleName":null,"employeeId":null}`)),
			req("own profile", "idglobal", "PATCH", users+"/{id:idglobal}/profile", s(`{"middleName":"Self"}`)),
			req("pending account", "idglobal", "PATCH", users+"/{id:t-pending}/profile", s(`{"lastName":"Waiting"}`)),
		}},
		{"W13 availability", []step{
			req("no body", "idglobal", "PATCH", users+"/{id:t-avail}/availability", nil),
			req("invalid value", "idglobal", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"AWAY"}`)),
			req("lower case", "idglobal", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"unavailable"}`)),
			req("no permission", "opsmarket", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"UNAVAILABLE"}`)),
			req("out-of-scope", "idkenya", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"UNAVAILABLE"}`)),
			req("unknown target", "idglobal", "PATCH", users+"/nope/availability", s(`{"availability":"UNAVAILABLE"}`)),
			req("bad date", "idglobal", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"UNAVAILABLE","unavailableFrom":"soon"}`)),
			req("until before from", "idglobal", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-02-01","unavailableUntil":"2027-01-01"}`)),
			req("unavailable with window", "idglobal", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-01-05T08:00:00Z","unavailableUntil":"2027-01-09 17:30","unavailableReason":"  Leave  "}`)),
			req("date forms", "idglobal", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-01-31T24:00:00.123456Z","unavailableUntil":1800000000000,"unavailableReason":""}`)),
			req("numeric reason", "idglobal", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"UNAVAILABLE","unavailableReason":12}`)),
			req("available again", "idcountry", "PATCH", users+"/{id:t-avail}/availability", s(`{"availability":"AVAILABLE","unavailableReason":"ignored"}`)),
			req("self", "idglobal", "PATCH", users+"/{id:idglobal}/availability", s(`{"availability":"UNAVAILABLE","unavailableReason":"Self"}`)),
			req("self back", "idglobal", "PATCH", users+"/{id:idglobal}/availability", s(`{"availability":"AVAILABLE"}`)),
			req("deactivated", "idglobal", "PATCH", users+"/{id:t-deact}/availability", s(`{"availability":"UNAVAILABLE"}`)),
		}},
		{"W3 permissions", w3()},
		{"W4 recovery", w4()},
		{"W2 invite", w2()},
		{"W9-W12 lifecycle", lifecycle()},
		{"8F-2d admin webhook", r.adminWebhook()},
		{"A1-A3 reviewer availability", reviewers()},
		// Last: fix27 sets its accounts aside for the rest of the run.
		{cliScenario, superadminCLI()},
		{countriesScenario, countrySteps()},
	}
}

// expressSuperadminCLI is the Express side of the 8F-2e scenario, relative to
// the Express backend's directory.
const expressSuperadminCLI = "../../packages/database/src/commands/create-super-admin.ts"

// cliRetired: the 8F-2 cutover deletes create-super-admin.ts (the Go CLI is
// the bootstrap from then on, proven by live-check step 1), so after it the
// scenario has nothing to compare. Before it, the file must be there.
func cliRetired(expressDir string) string {
	if _, err := os.Stat(filepath.Join(expressDir, filepath.FromSlash(expressSuperadminCLI))); err == nil {
		return ""
	}
	return "retired: the Express backend's create-super-admin.ts was removed by the 8F-2 cutover (the Go CLI is live-check's step 1)"
}

func w3() []step {
	put := func(name, actor, target string, body *string) step {
		return req(name, actor, "PUT", users+"/"+target+"/permissions", body)
	}
	return []step{
		put("no body", "ops", "{id:t-g1}", nil),
		put("mode refused", "ops", "{id:t-g1}", s(`{"permissionKeys":[],"mode":"recovery"}`)),
		put("keys missing", "ops", "{id:t-g1}", s(`{}`)),
		put("keys null", "ops", "{id:t-g1}", s(`{"permissionKeys":null}`)),
		put("keys a string", "ops", "{id:t-g1}", s(`{"permissionKeys":"merchants:accounts:read"}`)),
		put("bad key shape", "ops", "{id:t-g1}", s(`{"permissionKeys":["Merchants:accounts:read"]}`)),
		put("duplicate keys", "ops", "{id:t-g1}", s(`{"permissionKeys":["merchants:accounts:read","merchants:accounts:read"]}`)),
		put("baseline null", "ops", "{id:t-g1}", s(`{"permissionKeys":[],"expectedGrants":null}`)),
		put("baseline not strings", "ops", "{id:t-g1}", s(`{"permissionKeys":[],"expectedGrants":[1]}`)),
		put("unknown target", "ops", "nope", s(`{"permissionKeys":[]}`)),
		put("self", "ops", "{id:ops}", s(`{"permissionKeys":[]}`)),
		put("super_admin target", "ops", "{id:t-super}", s(`{"permissionKeys":[]}`)),
		put("market grantor", "opsmarket", "{id:t-g1}", s(`{"permissionKeys":[]}`)),
		put("no role", "ops", "{id:t-norole2}", s(`{"permissionKeys":[]}`)),
		put("other role", "ops", "{id:t-fin}", s(`{"permissionKeys":[]}`)),
		put("out of pool", "ops", "{id:t-g1}", s(`{"permissionKeys":["finance:tax:read"]}`)),
		put("not held", "lead", "{id:t-g1}", s(`{"permissionKeys":["merchants:accounts:ban"]}`)),
		put("deactivated (after policy)", "ops", "{id:t-gdeact}", s(`{"permissionKeys":["merchants:accounts:read"]}`)),
		put("stale baseline", "ops", "{id:t-g2}", s(`{"permissionKeys":[],"expectedGrants":["merchants:accounts:read"]}`)),
		put("granted, unsorted", "ops", "{id:t-g1}", s(`{"permissionKeys":["merchants:appeals:read","merchants:accounts:suspend","merchants:accounts:read"],"expectedGrants":[]}`)),
		put("removal not held", "lead", "{id:t-g1}", s(`{"permissionKeys":["merchants:accounts:read"]}`)),
		put("replaced", "ops", "{id:t-g1}", s(`{"permissionKeys":["merchants:accounts:ban","merchants:accounts:read"],"expectedGrants":["merchants:accounts:read","merchants:accounts:suspend","merchants:appeals:read"]}`)),
		put("duplicate baseline matches", "ops", "{id:t-g1}", s(`{"permissionKeys":["merchants:accounts:read"],"expectedGrants":["merchants:accounts:read","merchants:accounts:read"]}`)),
		put("lead within held keys", "lead", "{id:t-g1}", s(`{"permissionKeys":["merchants:accounts:read","merchants:accounts:suspend"]}`)),
		put("setup completed", "ops", "{id:t-setup}", s(`{"permissionKeys":["merchants:accounts:read"],"expectedGrants":[]}`)),
		put("someone completed the setup", "ops", "{id:t-setup}", s(`{"permissionKeys":["merchants:accounts:ban"],"expectedGrants":[]}`)),
		put("suspended target accepted", "ops", "{id:t-susp}", s(`{"permissionKeys":["merchants:accounts:read"]}`)),
		put("cleared", "ops", "{id:t-g2}", s(`{"permissionKeys":[]}`)),
		put("cleared again", "ops", "{id:t-g2}", s(`{"permissionKeys":[],"expectedGrants":[]}`)),
	}
}

func w4() []step {
	put := func(name, actor, target string, body *string) step {
		return req(name, actor, "PUT", users+"/"+target+"/permissions/recovery", body)
	}
	return []step{
		put("no body", "idglobal", "{id:t-fin}", nil),
		put("roleId refused", "idglobal", "{id:t-fin}", s(`{"permissionKeys":[],"roleId":"x"}`)),
		put("no permission", "opsmarket", "{id:t-fin}", s(`{"permissionKeys":[]}`)),
		put("self", "idglobal", "{id:idglobal}", s(`{"permissionKeys":[]}`)),
		put("super_admin target", "idglobal", "{id:t-super}", s(`{"permissionKeys":[]}`)),
		put("recovery-protected role", "idglobal", "{id:t-idadmin}", s(`{"permissionKeys":[]}`)),
		put("no role", "idglobal", "{id:t-norole2}", s(`{"permissionKeys":[]}`)),
		put("no scope, global actor", "idglobal", "{id:t-courier-noscope}", s(`{"permissionKeys":[]}`)),
		put("no scope, country actor", "idcountry", "{id:t-courier-noscope}", s(`{"permissionKeys":[]}`)),
		put("other country", "idkenya", "{id:t-fin}", s(`{"permissionKeys":[]}`)),
		put("out of pool", "idglobal", "{id:t-fin}", s(`{"permissionKeys":["merchants:accounts:ban"]}`)),
		put("deactivated", "idglobal", "{id:t-gdeact}", s(`{"permissionKeys":["merchants:accounts:read"]}`)),
		put("keys the actor lacks", "idglobal", "{id:t-fin}", s(`{"permissionKeys":["finance:tax:read","admin_users:permissions:manage","finance:payouts:read"],"expectedGrants":[]}`)),
		put("country recoverer replaces", "idcountry", "{id:t-fin}", s(`{"permissionKeys":["finance:tax:read"],"expectedGrants":["admin_users:permissions:manage","finance:payouts:read","finance:tax:read"]}`)),
		put("stale baseline", "idcountry", "{id:t-fin}", s(`{"permissionKeys":[],"expectedGrants":[]}`)),
	}
}

var (
	longName = func() string {
		b := make([]byte, 101)
		for i := range b {
			b[i] = 'n'
		}
		return string(b)
	}()
	// 50 astral characters: 50 code points, 100 UTF-16 units.
	astral = func() string {
		out := ""
		for range 51 {
			out += "😀"
		}
		return out
	}()
)

func w2() []step {
	post := func(name, actor, target string) step {
		return req(name, actor, "POST", users+"/"+target+"/invite", nil)
	}
	return []step{
		post("no permission", "ops", "{id:t-inv}"),
		post("unknown target", "idglobal", "nope"),
		post("self", "idglobal", "{id:idglobal}"),
		post("super_admin target", "idglobal", "{id:t-super}"),
		post("other country", "idkenya", "{id:t-inv}"),
		post("active account", "idglobal", "{id:t-life3}"),
		post("deactivated account", "idglobal", "{id:t-ldeact}"),
		post("sent", "idcountry", "{id:t-inv}"),
		post("resent (the first link revoked)", "idglobal", "{id:t-inv}"),
		post("no role", "idglobal", "{id:t-inv-norole}"),
		post("holding grants (no setup opened)", "idglobal", "{id:t-inv-granted}"),
	}
}

func lifecycle() []step {
	post := func(name, actor, target, action string, body *string) step {
		return req(name, actor, "POST", users+"/"+target+"/"+action, body)
	}
	reason := s(`{"reason":"Policy breach"}`)
	return []step{
		// W9 suspend: the controller's reason check, then the service.
		post("suspend: no body", "idglobal", "{id:t-life}", "suspend", nil),
		post("suspend: no reason", "idglobal", "{id:t-life}", "suspend", s(`{}`)),
		post("suspend: empty reason", "idglobal", "{id:t-life}", "suspend", s(`{"reason":""}`)),
		post("suspend: array body", "idglobal", "{id:t-life}", "suspend", s(`[1]`)),
		post("suspend: no permission", "ops", "{id:t-life}", "suspend", reason),
		post("suspend: unknown target", "idglobal", "nope", "suspend", reason),
		post("suspend: self", "idglobal", "{id:idglobal}", "suspend", reason),
		post("suspend: super_admin", "idglobal", "{id:t-super}", "suspend", reason),
		post("suspend: other country", "idkenya", "{id:t-life}", "suspend", reason),
		post("suspend: pending", "idglobal", "{id:t-inv-norole}", "suspend", reason),
		post("suspend: deactivated", "idglobal", "{id:t-ldeact}", "suspend", reason),
		post("suspend: reason not a string", "idglobal", "{id:t-life3}", "suspend", s(`{"reason":5}`)),
		post("suspended (Clerk ban)", "idcountry", "{id:t-life}", "suspend", reason),
		post("suspend: already", "idglobal", "{id:t-life}", "suspend", reason),
		post("suspended, unlinked", "idglobal", "{id:t-life3}", "suspend", s(`{"reason":"  spaced  "}`)),
		// W10 reinstate.
		post("reinstate: not suspended", "idglobal", "{id:t-inv-norole}", "reinstate", nil),
		post("reinstate: no permission", "ops", "{id:t-life}", "reinstate", nil),
		post("reinstated (Clerk unban)", "idglobal", "{id:t-life}", "reinstate", s(`{"ignored":true}`)),
		post("reinstated, unlinked", "idcountry", "{id:t-life3}", "reinstate", nil),
		post("reinstate: again", "idglobal", "{id:t-life}", "reinstate", nil),
		// W12 deactivate.
		post("deactivate: no body", "idglobal", "{id:t-life}", "deactivate", nil),
		post("deactivate: no reason", "idglobal", "{id:t-life}", "deactivate", s(`{"reason":null}`)),
		post("deactivate: reason an object", "idglobal", "{id:t-life3}", "deactivate", s(`{"reason":{"a":1}}`)),
		post("deactivate: no permission", "ops", "{id:t-life}", "deactivate", reason),
		post("deactivated (Clerk delete, grants cleared)", "idglobal", "{id:t-life}", "deactivate", s(`{"reason":"Left the company"}`)),
		post("deactivated while invited (setup cancelled)", "idcountry", "{id:t-life2}", "deactivate", reason),
		post("deactivate: already", "idglobal", "{id:t-life}", "deactivate", reason),
		// W11 reactivate.
		post("reactivate: not deactivated", "idglobal", "{id:t-life3}", "reactivate", nil),
		post("reactivate: no permission", "ops", "{id:t-life}", "reactivate", nil),
		post("reactivate: self", "idglobal", "{id:idglobal}", "reactivate", nil),
		post("reactivate: other country", "idkenya", "{id:t-life}", "reactivate", nil),
		post("reactivated", "idglobal", "{id:t-life}", "reactivate", nil),
		post("reactivated (setup reset)", "idcountry", "{id:t-life2}", "reactivate", nil),
		post("reactivate: again", "idglobal", "{id:t-life}", "reactivate", nil),
		post("invited again after reactivation", "idglobal", "{id:t-life}", "invite", nil),
	}
}

// adminWebhook walks admin.clerk.webhook.service.ts: every refusal (security
// audit + Clerk delete), the no-ops, the activation, and user.deleted, whose
// audit row is the declared fix #20 (expectations.go).
func (r *runner) adminWebhook() []step {
	uid := func(name string) string { return "user_dualrun_" + r.marker + "_" + strings.ReplaceAll(name, "-", "_") }
	created := func(name, fixture, email, verification string) step {
		return step{name: name, hook: "user.created", method: "POST", body: clerkUserJSON(uid(fixture), email, verification)}
	}
	deleted := func(name, fixture, expect string) step {
		return step{name: name, hook: "user.deleted", method: "POST", expect: expect,
			body: s(fmt.Sprintf(`{"id":%q,"object":"user","deleted":true}`, uid(fixture)))}
	}
	return []step{
		created("created: no admin row", "wh-nobody", "{email:wh-nobody}", "verified"),
		created("created: pending row", "wh-pending", "{email:wh-pending}", "verified"),
		created("created: invitation expired", "wh-expired", "{email:wh-expired}", "verified"),
		created("created: email unverified", "wh-unverified", "{email:wh-unverified}", "unverified"),
		created("created: already active", "wh-active-2", "{email:wh-active}", "verified"),
		created("created: activated (address normalised)", "wh-invited", "  {upper:wh-invited} ", "verified"),
		created("created: activated again", "wh-invited-2", "{email:wh-invited}", "verified"),
		// The plan's "Express invites, Go activates" (§7 risks): each side
		// invites with its own W2 (the step proves the invited rows equal),
		// then accepts by webhook, so Go activates a row equal to one Express
		// invited, with the invitation's real 30-day expiry.
		req("invite, then accept: invited", "idglobal", "POST", users+"/{id:wh-flow}/invite", nil),
		created("invite, then accept: accepted", "wh-flow", "{email:wh-flow}", "verified"),
		{name: "updated: not handled", hook: "user.updated", method: "POST", body: clerkUserJSON(uid("wh-invited"), "{email:wh-invited}", "verified")},
		deleted("deleted: active row", "wh-active", "fix20:wh-active"),
		deleted("deleted: suspended row", "wh-susp", "fix20:wh-susp"),
		deleted("deleted: the row just activated", "wh-invited", "fix20:wh-invited"),
		deleted("deleted: again", "wh-active", ""),
		deleted("deleted: unknown user", "wh-nobody", ""),
	}
}

// reviewers is A1-A3 (/merchant-reviewers): self-service availability for
// any admin, then the scoped write and list behind
// merchants:reviewers:manage_availability (identity_admin's pool), whose
// scope rule is its own: a COUNTRY admin reaches COUNTRY rows of its
// country, not MARKET rows (marketplaceAreaIds is empty for a COUNTRY scope).
func reviewers() []step {
	const rv = "/api/admin/v1/merchant-reviewers"
	me := func(name, actor string, body *string) step {
		return req(name, actor, "PATCH", rv+"/me/availability", body)
	}
	set := func(name, actor, target string, body *string) step {
		return req(name, actor, "PATCH", rv+"/"+target+"/availability", body)
	}
	list := func(name, actor string) step { return req(name, actor, "GET", rv+"/unavailable", nil) }
	away := s(`{"availability":"UNAVAILABLE"}`)
	return []step{
		// A1.
		me("me: no body", "idcountry", nil),
		me("me: invalid value", "ops", s(`{"availability":"AWAY"}`)),
		me("me: unavailable (no reviewer permission needed)", "ops", s(`{"availability":"UNAVAILABLE","unavailableReason":"  Leave  "}`)),
		me("me: market admin with a window", "opsmarket", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-01-02T08:00:00Z","unavailableUntil":"2027-01-06"}`)),
		me("me: until before from", "ops", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-02-01","unavailableUntil":"2027-01-01"}`)),
		me("me: available again", "ops", s(`{"availability":"AVAILABLE","unavailableReason":"ignored"}`)),
		// A2.
		set("no permission", "ops", "{id:t-rev1}", away),
		set("other country", "idkenya", "{id:t-rev1}", away),
		set("unknown target, scoped actor", "idcountry", "nope", away),
		set("unknown target, global actor", "idglobal", "nope", away),
		set("market row from a country admin", "idcountry", "{id:t-rev2}", away),
		set("invalid value", "idcountry", "{id:t-rev1}", s(`{"availability":"away"}`)),
		set("no body", "idcountry", "{id:t-rev1}", nil),
		set("unavailable with window", "idcountry", "{id:t-rev1}", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-01-05T08:00:00Z","unavailableUntil":"2027-01-09 17:30","unavailableReason":"Training"}`)),
		set("market row from a global admin", "idglobal", "{id:t-rev2}", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-01-03"}`)),
		set("reason not a string", "idkenya", "{id:t-rev-ke}", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-01-04","unavailableReason":12}`)),
		set("kenya row from the kenya admin", "idkenya", "{id:t-rev-ke}", s(`{"availability":"UNAVAILABLE","unavailableFrom":"2027-01-04","unavailableReason":"Travel"}`)),
		set("self through the reviewer route", "idcountry", "{id:idcountry}", away),
		set("deactivated row", "idglobal", "{id:t-deact}", away),
		// A3.
		list("list: no permission", "ops"),
		list("list: global", "idglobal"),
		list("list: country", "idcountry"),
		list("list: kenya", "idkenya"),
		set("available again", "idglobal", "{id:t-rev1}", s(`{"availability":"AVAILABLE"}`)),
		list("list: country after", "idcountry"),
	}
}

// superadminCLI runs create-super-admin.ts (copy A) and cmd/superadmin
// (copy B) with the same arguments and answers (cli.go): the refusals, a
// creation in each name style, the re-invitation of an account that never
// activated, and the declared fixes #25 (address case), #26 (expiry and
// revocation) and #27 (no re-invitation of a suspended or deactivated
// account), each a named rule in expectations.go.
func superadminCLI() []step {
	run := func(name, expect string, args []string, answers ...answer) step {
		return step{name: name, expect: expect, cli: args, answers: answers}
	}
	yes := func(prompt string) answer { return answer{waitFor: prompt, reply: "y"} }
	no := func(prompt string) answer { return answer{waitFor: prompt, reply: "n"} }
	const cont, resend = "Continue?", "Resend the Clerk invitation"
	return []step{
		run("invalid email", "", []string{"--email", "not-an-email", "--name", "Ann Bee"}),
		run("created (--name)", "fix26:sa-new", []string{"--email", "{email:sa-new}", "--name", "Sam Q New"}, yes(cont)),
		run("re-invited while invited", "fix26:sa-new", []string{"--email", "{email:sa-new}"}, yes(resend)),
		run("created, address in upper case", "fix25:sa-mixed,fix26:sa-mixed", []string{"--email", "{upper:sa-mixed}", "--name", "Mia Case"}, yes(cont)),
		run("created (--first/--middle/--last)", "fix26:sa-parts", []string{"--email", "{email:sa-parts}", "--first", "Pat", "--middle", "  ", "--last", "Parts"}, yes(cont)),
		run("active account refused", "", []string{"--email", "{email:idglobal}", "--name", "Id Global"}),
		run("aborted at the summary", "", []string{"--email", "{email:sa-abort}", "--name", "Abe Rt"}, no(cont)),
		run("--name of one word", "", []string{"--email", "{email:sa-one}", "--name", "Solo"}),
		run("pending account re-invited", "fix26:sa-pending", []string{"--email", "{email:sa-pending}"}, yes(resend)),
		run("re-invitation declined", "", []string{"--email", "{email:sa-pending}"}, no(resend)),
		run("suspended account", "fix27:sa-susp", []string{"--email", "{email:sa-susp}"}, yes(resend)),
		run("deactivated account", "fix27:sa-deact", []string{"--email", "{email:sa-deact}"}, yes(resend)),
	}
}
