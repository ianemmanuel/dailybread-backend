package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ianemmanuel/dailybread-backend/cmd/internal/harness"
)

// The normalisation rules (8F plan §3.2): these and nothing else.
//
//  1. Generated ids: an id that is not in the snapshot (a new row's id, in
//     any compared table) becomes a symbol "#1", "#2", … in order of first
//     appearance on that side, scanning the response body, then the tables
//     in comparedTables order, each in its natural-key order (U by email; S
//     by adminUserId, scopeType, countryId, marketplaceAreaId; P by adminUserId,
//     permission key; PS by adminUserId; AL by createdAt rank, action,
//     entityId), then the Clerk calls. Snapshot ids stay literal.
//  2. Timestamps: one inside this step's window on that side (request sent →
//     side quiet) becomes "NOW"; exactly 30 days later, "NOW+30d" (the
//     invitation expiry). The plan's rule, extended to the steps before: one
//     inside step n's window becomes "STEP<n>" ("STEP<n>+30d"), because the
//     two sides run each step at different instants, so a value written by
//     an earlier step (an updatedAt) can never be equal literally, yet must
//     still have been written by the same step on both sides. Snapshot
//     timestamps stay literal.
//  3. JSON columns (AuditLog changes/metadata) are compared semantically
//     (key order ignored); response bodies byte for byte, keeping key order.
//  4. The ACTORS' own AdminUser rows: "lastSeenAt" and "updatedAt" are
//     ignored, in rows and in response bodies. The Express backend writes
//     them fire-and-forget on every authenticated request
//     (checkIsActive.ts, 8F plan §8 #1); the Go backend gains that write in
//     8F-2d.
//  5. AuditLog: the rows this step wrote, of entityType AdminUser or
//     SecurityEvent: the Express backend's scheduled jobs run against copy A
//     and write rows of their own.
//  6. Clerk: the mutations each side sent are compared; the reads the fake
//     forwards to the development instance (GET /v1/users/{id}, /v1/jwks)
//     are authentication plumbing, not compared.
//
// And one retry rule, not a normalisation (8F plan §8 #1): when the Express
// backend answers 409 CONCURRENT_MODIFICATION and the Go backend does not,
// the Express request is sent again (at most maxRetries times, with a short pause). That 409 comes from
// rule 4's write racing lockVersions inside the same request; the 409 rolls
// back, so the state is unchanged. Each retry is counted in the summary.

// comparedTables, in scan order.
var comparedTables = []string{"AdminUser", "AdminUserScope", "AdminUserPermission", "AdminPermissionSetup", "Country", "AuditLog"}

// knownIDs are the snapshot's row ids of the compared tables.
func knownIDs(ctx context.Context, pool *pgxpool.Pool) (map[string]map[string]bool, error) {
	known := map[string]map[string]bool{}
	for _, t := range comparedTables {
		col := "id"
		if t == "AdminPermissionSetup" {
			col = "adminUserId"
		}
		rows, err := pool.Query(ctx, fmt.Sprintf(`SELECT %q FROM %q`, col, t))
		if err != nil {
			return nil, err
		}
		set := map[string]bool{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			set[id] = true
		}
		rows.Close()
		known[t] = set
	}
	return known, nil
}

var timestampRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z?`)

// symbols is rule 1's state on one side.
type symbols struct {
	sym  map[string]string
	next int
}

// assign gives every candidate id found in text, not yet symbolised, the
// next symbol in order of position.
func (y *symbols) assign(text string, cand map[string]bool) {
	type hit struct {
		at int
		id string
	}
	var hits []hit
	for id := range cand {
		if _, done := y.sym[id]; done {
			continue
		}
		if i := strings.Index(text, id); i >= 0 {
			hits = append(hits, hit{i, id})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int { return a.at - b.at })
	for _, h := range hits {
		y.next++
		y.sym[h.id] = fmt.Sprintf("#%d", y.next)
	}
}

// text applies rules 1 and 2.
func (s *side) text(v string) string {
	for id, tok := range s.ids.sym {
		v = strings.ReplaceAll(v, id, tok)
	}
	return timestampRe.ReplaceAllStringFunc(v, s.stamp)
}

func (s *side) stamp(v string) string {
	layout := "2006-01-02T15:04:05.999999999"
	if strings.HasSuffix(v, "Z") {
		layout += "Z"
	}
	t, err := time.Parse(layout, v)
	if err != nil {
		return v
	}
	label := func(i int) string {
		if i == len(s.windows)-1 {
			return "NOW"
		}
		return fmt.Sprintf("STEP%d", i+1)
	}
	for i, w := range s.windows {
		if !t.Before(w.from) && !t.After(w.to) {
			return label(i)
		}
		if t30 := t.Add(-30 * 24 * time.Hour); !t30.Before(w.from) && !t30.After(w.to) {
			return label(i) + "+30d"
		}
	}
	return v
}

// capture normalises one side's step: body, then rows, then Clerk calls,
// assigning symbols in that order.
func (r *runner) capture(s *side, body []byte, calls []clerkCall) (*result, error) {
	type table struct {
		name string
		rows []map[string]any
	}
	cand := map[string]bool{}
	var excused []map[string]any
	var tables []table
	for _, t := range comparedTables {
		q := fmt.Sprintf(`SELECT row_to_json(x)::text FROM %q x`, t)
		switch t {
		case "AdminUserPermission":
			q = `SELECT (to_jsonb(x) || jsonb_build_object('permissionKey', p."key"))::text
				FROM "AdminUserPermission" x JOIN "AdminPermission" p ON p."id" = x."permissionId"`
		case "AuditLog":
			q += ` WHERE "entityType" IN ('AdminUser', 'SecurityEvent', 'Country')`
		case "Country": // the run's own countries (slice 4)
			q += ` WHERE "slug" LIKE 'dualrun-` + r.marker + `%'`
		}
		rows, err := s.pool.Query(r.ctx, q)
		if err != nil {
			return nil, err
		}
		tb := table{name: t}
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				rows.Close()
				return nil, err
			}
			var row map[string]any
			if err := json.Unmarshal([]byte(raw), &row); err != nil {
				rows.Close()
				return nil, err
			}
			id, _ := row["id"].(string)
			if t == "AuditLog" {
				if s.seenAL[id] { // rule 5: this step's rows only
					continue
				}
				s.seenAL[id] = true
				if r.excuse != "" && row["action"] == r.excuse {
					excused = append(excused, row)
					continue
				}
			}
			if id != "" && !r.known[t][id] {
				cand[id] = true
			}
			if t == "AdminUser" && r.actorIDs[id] { // rule 4
				delete(row, "lastSeenAt")
				delete(row, "updatedAt")
			}
			tb.rows = append(tb.rows, row)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		tables = append(tables, tb)
	}

	res := &result{state: map[string][]string{}, excused: excused}
	obRows, err := s.pool.Query(r.ctx, `SELECT "id", "topic", coalesce("key", ''), "payload"::text FROM "OutboxMessage" ORDER BY "createdAt", "id"`)
	if err != nil {
		return nil, err
	}
	for obRows.Next() {
		var id, payload string
		var o outboxRow
		if err := obRows.Scan(&id, &o.Topic, &o.Key, &payload); err != nil {
			obRows.Close()
			return nil, err
		}
		if s.seenOB[id] {
			continue
		}
		s.seenOB[id] = true
		o.Payload = json.RawMessage(payload)
		res.outbox = append(res.outbox, o)
	}
	obRows.Close()
	s.ids.assign(string(body), cand)
	res.body = []byte(s.text(string(body)))
	for _, tb := range tables {
		key := func(row map[string]any) string {
			f := func(k string) string { v, _ := json.Marshal(row[k]); return string(v) }
			var k string
			switch tb.name {
			case "AdminUser":
				k = f("email")
			case "AdminUserScope":
				k = f("adminUserId") + f("scopeType") + f("countryId") + f("marketplaceAreaId")
			case "AdminUserPermission":
				k = f("adminUserId") + f("permissionKey")
			case "AdminPermissionSetup":
				k = f("adminUserId")
			case "AuditLog":
				k = f("createdAt") + f("action") + f("entityId")
			case "Country":
				k = f("slug")
			}
			return s.text(k)
		}
		slices.SortStableFunc(tb.rows, func(a, b map[string]any) int { return strings.Compare(key(a), key(b)) })
		for _, row := range tb.rows {
			b, _ := json.Marshal(row) // sorted keys: rule 3
			s.ids.assign(string(b), cand)
			res.state[tb.name] = append(res.state[tb.name], s.text(string(b)))
		}
	}
	for _, c := range calls {
		if c.Method == "GET" && (c.Path == "/v1/jwks" || strings.HasPrefix(c.Path, "/v1/users/")) {
			continue // rule 6
		}
		b := ""
		if len(c.Body) > 0 {
			var v any
			if json.Unmarshal(c.Body, &v) == nil {
				j, _ := json.Marshal(v)
				b = string(j)
			}
		}
		line := strings.TrimSpace(c.Method + " " + c.Path + "?" + c.Query + " " + b)
		s.ids.assign(line, cand)
		res.calls = append(res.calls, s.text(line))
	}
	return res, nil
}

var actorVolatile = regexp.MustCompile(`"(lastSeenAt|updatedAt)":(null|"[^"]*")`)

// compare names every difference without printing a value.
func compare(a, b *result, actors map[string]bool) []string {
	var d []string
	if a.status != b.status {
		d = append(d, fmt.Sprintf("status %d vs %d", a.status, b.status))
	}
	if string(a.body) != string(b.body) && !sameButActorFields(a.body, b.body, actors) {
		d = append(d, "body: "+strings.Join(harness.JSONDiff(a.body, b.body), ", "))
	}
	for _, t := range comparedTables {
		x, y := a.state[t], b.state[t]
		if slices.Equal(x, y) {
			continue
		}
		onlyA, onlyB := minus(x, y), minus(y, x)
		if len(onlyA) == 0 && len(onlyB) == 0 {
			d = append(d, t+": same rows, different natural-key order")
			continue
		}
		d = append(d, fmt.Sprintf("%s: %d row(s) only in express, %d only in go%s", t, len(onlyA), len(onlyB), columnsDiffering(onlyA, onlyB)))
	}
	if len(a.outbox) != len(b.outbox) {
		d = append(d, fmt.Sprintf("outbox: %d message(s) from express, %d from go", len(a.outbox), len(b.outbox)))
	}
	if !slices.Equal(a.calls, b.calls) {
		d = append(d, fmt.Sprintf("clerk calls: %d vs %d (%s)", len(a.calls), len(b.calls), callNames(a.calls, b.calls)))
	}
	return d
}

func minus(x, y []string) []string {
	count := map[string]int{}
	for _, v := range y {
		count[v]++
	}
	var out []string
	for _, v := range x {
		if count[v] > 0 {
			count[v]--
			continue
		}
		out = append(out, v)
	}
	return out
}

// columnsDiffering pairs single differing rows and names their columns.
func columnsDiffering(a, b []string) string {
	if len(a) != 1 || len(b) != 1 {
		return ""
	}
	var x, y map[string]any
	if json.Unmarshal([]byte(a[0]), &x) != nil || json.Unmarshal([]byte(b[0]), &y) != nil {
		return ""
	}
	var cols []string
	for k := range x {
		xv, _ := json.Marshal(x[k])
		yv, _ := json.Marshal(y[k])
		if string(xv) != string(yv) {
			cols = append(cols, k)
		}
	}
	for k := range y {
		if _, ok := x[k]; !ok {
			cols = append(cols, k)
		}
	}
	slices.Sort(cols)
	return " (columns: " + strings.Join(cols, ",") + ")"
}

// callNames is the method and path of each call (no bodies).
func callNames(a, b []string) string {
	short := func(cs []string) string {
		var o []string
		for _, c := range cs {
			f := strings.Fields(c)
			if len(f) >= 2 {
				o = append(o, f[0]+" "+strings.SplitN(f[1], "?", 2)[0])
			}
		}
		return "[" + strings.Join(o, ", ") + "]"
	}
	return "express " + short(a) + " go " + short(b)
}

// sameButActorFields: the bodies differ only in an actor's own lastSeenAt or
// updatedAt (rule 4).
func sameButActorFields(a, b []byte, actors map[string]bool) bool {
	if actorVolatile.ReplaceAllString(string(a), `"$1":0`) != actorVolatile.ReplaceAllString(string(b), `"$1":0`) {
		return false
	}
	x, err1 := harness.ParseOrdered(a)
	y, err2 := harness.ParseOrdered(b)
	if err1 != nil || err2 != nil {
		return false
	}
	blankActors(x, actors)
	blankActors(y, actors)
	return len(harness.DiffNodes("$", x, y)) == 0
}

func blankActors(n *harness.Node, actors map[string]bool) {
	if n.Kind == "object" {
		isActor := false
		for i, k := range n.Keys {
			if k == "id" && n.Vals[i].Kind == "string" && actors[n.Vals[i].Lit] {
				isActor = true
			}
		}
		for i, k := range n.Keys {
			if isActor && (k == "lastSeenAt" || k == "updatedAt") {
				n.Vals[i] = &harness.Node{Kind: "null"}
			}
		}
	}
	for _, c := range n.Vals {
		blankActors(c, actors)
	}
}
