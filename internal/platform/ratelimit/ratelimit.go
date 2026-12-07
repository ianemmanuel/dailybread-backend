// Package ratelimit is the Go port of the Express backend's rate limiting
// (apps/backend/src/config/rateLimit.ts and rateLimitKey.ts, recon 05 PR C):
// the routes moved to Go lost it at the gateway switch.
//
// Who a request is charged to (Key), in order, exactly as Express:
//
//   - identity: a VERIFIED Clerk user (Identify: signature, issuer, expiry,
//     azp; no database), keyed by realm + user id;
//   - client: no identity, one of our servers proves itself with the shared
//     secret (x-db-internal-key, constant-time) and names the visitor in
//     x-db-client-ip;
//   - server: the secret but no valid client address (a cache fill);
//   - direct: everything else, by connection address (TRUST_PROXY decides
//     which X-Forwarded-For hops are believed; none by default).
//
// Each Limiter is a fixed window per key, starting at the key's first hit,
// in memory (one instance today; a shared store waits for a second replica).
// A refusal is 429 with Express's body {"status":"error","message":…} and
// the draft-6 RateLimit-* headers plus Retry-After, as express-rate-limit 8
// with standardHeaders: true.
package ratelimit

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Kind is who a request is charged to.
type Kind string

// The kinds, as rateLimitKey.ts names them.
const (
	Identity Kind = "identity"
	Client   Kind = "client"
	Server   Kind = "server"
	Direct   Kind = "direct"
)

// Headers of the internal-proxy convention (rateLimitKey.ts).
const (
	InternalKeyHeader = "x-db-internal-key"
	ClientIPHeader    = "x-db-client-ip"
)

// Budget is the requests per window for each kind.
type Budget map[Kind]int

// Uniform is the same budget for every kind.
func Uniform(n int) Budget { return Budget{Identity: n, Client: n, Server: n, Direct: n} }

// Caller is a verified identity: the realm (Clerk app) and its user id.
type Caller struct{ App, UserID string }

// Key is what a request is charged to.
type Key struct {
	Key  string
	Kind Kind
}

// Resolver turns a request into its Key.
type Resolver struct {
	// Identify verifies the request's bearer token, if any (nil: never).
	Identify func(r *http.Request) (Caller, bool)
	// InternalSecret is INTERNAL_PROXY_SECRET ("" = the client/server kinds
	// are never granted).
	InternalSecret string
	// Trust is TRUST_PROXY.
	Trust TrustProxy
}

// Resolve is resolveRateLimitKey.
func (rv Resolver) Resolve(r *http.Request) Key {
	if rv.Identify != nil {
		if c, ok := rv.Identify(r); ok {
			return Key{Key: "user:" + c.App + ":" + c.UserID, Kind: Identity}
		}
	}
	return rv.resolveAnonymous(r)
}

func (rv Resolver) resolveAnonymous(r *http.Request) Key {
	peer := FoldIP(rv.Trust.ClientIP(r))
	if SecretMatches(single(r, InternalKeyHeader), rv.InternalSecret) {
		if c := single(r, ClientIPHeader); c != "" {
			if a, err := netip.ParseAddr(c); err == nil {
				return Key{Key: "client:" + FoldIP(a.String()), Kind: Client}
			}
		}
		return Key{Key: "server:" + peer, Kind: Server}
	}
	return Key{Key: "ip:" + peer, Kind: Direct}
}

// single is a header's one value; a repeated header is ambiguous and ignored.
func single(r *http.Request, name string) string {
	v := r.Header.Values(name)
	if len(v) != 1 {
		return ""
	}
	return strings.TrimSpace(v[0])
}

// SecretMatches compares in constant time, hashing both sides first so
// neither the comparison nor a length check leaks the secret.
func SecretMatches(presented, secret string) bool {
	if presented == "" || secret == "" {
		return false
	}
	a, b := sha256.Sum256([]byte(presented)), sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// FoldIP is express-rate-limit's ipKeyGenerator: an IPv4 address as is, an
// IPv6 address folded to its /56, so one household cannot mint keys by
// rotating its suffix.
func FoldIP(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is4() {
		return a.String()
	}
	p, _ := a.Prefix(56)
	return p.String()
}

// Limiter is one tier with its own store.
type Limiter struct {
	Name    string
	Window  time.Duration
	Budget  Budget
	Message string
	// AppliesTo charges only matching requests (nil: every request the
	// middleware sees).
	AppliesTo func(r *http.Request) bool
	// KeyFor overrides the resolver (the webhook tier is by address only).
	KeyFor func(r *http.Request) Key

	mu      sync.Mutex
	windows map[string]*window
	swept   time.Time
	now     func() time.Time
}

type window struct {
	count int
	reset time.Time
}

// Decision is one request's accounting.
type Decision struct {
	Allowed   bool
	Limit     int
	Remaining int
	Reset     time.Duration
}

// take charges key once.
func (l *Limiter) take(k Key) Decision {
	now := time.Now
	if l.now != nil {
		now = l.now
	}
	t := now()
	limit := l.Budget[k.Kind]
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.windows == nil {
		l.windows = map[string]*window{}
	}
	if t.Sub(l.swept) > l.Window { // drop expired windows now and then
		for key, w := range l.windows {
			if !t.Before(w.reset) {
				delete(l.windows, key)
			}
		}
		l.swept = t
	}
	w := l.windows[k.Key]
	if w == nil || !t.Before(w.reset) {
		w = &window{reset: t.Add(l.Window)}
		l.windows[k.Key] = w
	}
	w.count++
	return Decision{Allowed: w.count <= limit, Limit: limit, Remaining: max(limit-w.count, 0), Reset: w.reset.Sub(t)}
}

// Middleware charges each request to every limiter that applies, in order,
// and refuses the first one exhausted. skip exempts paths (health probes).
func Middleware(rv Resolver, skip func(r *http.Request) bool, limiters ...*Limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if skip != nil && skip(r) {
				next.ServeHTTP(w, r)
				return
			}
			var key *Key
			for _, l := range limiters {
				if l.AppliesTo != nil && !l.AppliesTo(r) {
					continue
				}
				var k Key
				if l.KeyFor != nil {
					k = l.KeyFor(r)
				} else {
					if key == nil { // verify the token once per request
						v := rv.Resolve(r)
						key = &v
					}
					k = *key
				}
				d := l.take(k)
				setHeaders(w, l, d)
				if !d.Allowed {
					refuse(w, l, d)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// setHeaders writes the draft-6 headers (the last applying limiter's win,
// as stacked express-rate-limit instances overwrite each other's).
func setHeaders(w http.ResponseWriter, l *Limiter, d Decision) {
	h := w.Header()
	h.Set("RateLimit-Policy", fmt.Sprintf("%d;w=%d", d.Limit, int(l.Window/time.Second)))
	h.Set("RateLimit-Limit", strconv.Itoa(d.Limit))
	h.Set("RateLimit-Remaining", strconv.Itoa(d.Remaining))
	h.Set("RateLimit-Reset", strconv.Itoa(ceilSeconds(d.Reset)))
}

func refuse(w http.ResponseWriter, l *Limiter, d Decision) {
	w.Header().Set("Retry-After", strconv.Itoa(ceilSeconds(d.Reset)))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}{"error", l.Message})
}

func ceilSeconds(d time.Duration) int {
	s := int((d + time.Second - 1) / time.Second)
	return max(s, 0)
}

// TrustProxy is TRUST_PROXY, as Express's `trust proxy` (parseTrustProxy):
// off, a hop count (1-3), or the proxies' addresses, subnets and the named
// ranges loopback / linklocal / uniquelocal.
type TrustProxy struct {
	hops     int
	prefixes []netip.Prefix
}

// MaxTrustedHops bounds a hop count, as Express's MAX_TRUSTED_HOPS.
const MaxTrustedHops = 3

var namedRanges = map[string][]string{
	"loopback":    {"127.0.0.1/8", "::1/128"},
	"linklocal":   {"169.254.0.0/16", "fe80::/10"},
	"uniquelocal": {"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"},
}

// ParseTrustProxy parses TRUST_PROXY. Never "true" (any caller would pick
// its own address), never more than MaxTrustedHops hops.
func ParseTrustProxy(raw string) (TrustProxy, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "false" || raw == "0" {
		return TrustProxy{}, nil
	}
	if raw == "true" {
		return TrustProxy{}, fmt.Errorf("TRUST_PROXY=true would trust any X-Forwarded-For; give a hop count or the proxy's addresses")
	}
	if n, err := strconv.Atoi(raw); err == nil {
		if n < 0 || n > MaxTrustedHops {
			return TrustProxy{}, fmt.Errorf("TRUST_PROXY hop count must be 1-%d", MaxTrustedHops)
		}
		return TrustProxy{hops: n}, nil
	}
	var t TrustProxy
	var bad []string
	for e := range strings.SplitSeq(raw, ",") {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		entries := namedRanges[e]
		if entries == nil {
			entries = []string{e}
		}
		for _, s := range entries {
			p, err := parsePrefix(s)
			if err != nil {
				bad = append(bad, e)
				break
			}
			t.prefixes = append(t.prefixes, p)
		}
	}
	if len(bad) > 0 {
		return TrustProxy{}, fmt.Errorf("TRUST_PROXY entries must be IPs, CIDR subnets or loopback/linklocal/uniquelocal: %s", strings.Join(bad, ", "))
	}
	return t, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		return netip.ParsePrefix(s)
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func (t TrustProxy) trusted(a netip.Addr, hop int) bool {
	if t.hops > 0 {
		return hop < t.hops
	}
	for _, p := range t.prefixes {
		if p.Contains(a.Unmap()) || p.Contains(a) {
			return true
		}
	}
	return false
}

// ClientIP is Express's req.ip: the connection address, then, while that
// hop is trusted, the next X-Forwarded-For entry from the right.
func (t TrustProxy) ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr := host
	if t.hops == 0 && len(t.prefixes) == 0 {
		return addr
	}
	var chain []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for p := range strings.SplitSeq(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				chain = append(chain, p)
			}
		}
	}
	for hop := 0; ; hop++ {
		a, err := netip.ParseAddr(addr)
		if err != nil || !t.trusted(a, hop) || len(chain) == 0 {
			return addr
		}
		addr, chain = chain[len(chain)-1], chain[:len(chain)-1]
	}
}
