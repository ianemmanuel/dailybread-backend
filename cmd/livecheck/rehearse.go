package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A rehearsal (`livecheck run -rehearse-db URL`) runs every step against a
// second gateway in front of a test Go server on a cloned database, while the
// real gateway stays pre-cutover. Two things differ from a real run:
//
//   - Clerk still delivers the admin webhook through the tunnel to the real
//     gateway, i.e. to the Express backend on the real database. Express
//     deletes the Clerk user of a user.created whose email has no AdminUser
//     row, so before each sign-up the rehearsal puts a placeholder row there:
//     status active, no Clerk id, which Express's handler skips ("already
//     active") and its user.deleted cannot match. Removed and counted at the end.
//   - The same event reaches Go by relay: the real Clerk user object, signed
//     with the real CLERK_ADMIN_WEBHOOK_SECRET, posted through the rehearsal
//     gateway. Everything after Svix's own delivery is the real path.
type rehearsal struct {
	real   *pgxpool.Pool // the real dev database, for the placeholders only
	secret string        // CLERK_ADMIN_WEBHOOK_SECRET; never logged
}

// placeholder makes Express's handler skip the real delivery for email.
func (r *run) placeholder(email string) error {
	if r.rh == nil {
		return nil
	}
	_, err := r.rh.real.Exec(r.ctx, `INSERT INTO "AdminUser" ("email","firstName","lastName","status","isActive")
		VALUES ($1,'Livecheck','Placeholder','active',true) ON CONFLICT ("email") DO NOTHING`, email)
	return err
}

// relay sends Go the event Clerk sent the real gateway: user.created with
// the real user object, user.deleted with Clerk's deleted-object stub.
func (r *run) relay(typ, clerkID string) error {
	if r.rh == nil {
		return nil
	}
	var data json.RawMessage
	if typ == "user.deleted" {
		data, _ = json.Marshal(map[string]any{"id": clerkID, "object": "user", "deleted": true})
	} else {
		var err error
		if data, err = r.clerk.UserJSON(clerkID); err != nil {
			return err
		}
	}
	body, err := json.Marshal(map[string]any{"object": "event", "type": typ, "data": data, "timestamp": time.Now().UnixMilli()})
	if err != nil {
		return err
	}
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	msgID, now := "msg_rehearsal_"+hex.EncodeToString(id), time.Now()
	sig, err := signSvix(r.rh.secret, msgID, now, body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(r.ctx, http.MethodPost, r.gw+"/webhooks/clerk/admin", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("svix-id", msgID)
	req.Header.Set("svix-timestamp", strconv.FormatInt(now.Unix(), 10))
	req.Header.Set("svix-signature", sig)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if by := servedBy(res.Header); by != "go" || res.StatusCode != http.StatusOK {
		return fmt.Errorf("relayed %s: %d from %s: %s", typ, res.StatusCode, by, b)
	}
	return nil
}

// signSvix is Svix's v1 signature: base64(HMAC-SHA256(key, "id.ts.body")),
// key being the secret's base64 after "whsec_".
func signSvix(secret, msgID string, ts time.Time, body []byte) (string, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || len(key) == 0 {
		return "", errors.New("CLERK_ADMIN_WEBHOOK_SECRET is not a whsec_ secret")
	}
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "%s.%d.", msgID, ts.Unix())
	_, _ = mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// endRehearsal removes the placeholders and proves the real database holds
// nothing of the run.
func endRehearsal(ctx context.Context, rh *rehearsal, marker string) error {
	like := "livecheck-" + marker + "-%"
	if _, err := rh.real.Exec(ctx, `DELETE FROM "AdminUser" WHERE "email" LIKE $1 AND "externalAuthId" IS NULL`, like); err != nil {
		return err
	}
	var rows, audit int
	if err := rh.real.QueryRow(ctx, `SELECT (SELECT count(*) FROM "AdminUser" WHERE "email" LIKE $1),
		(SELECT count(*) FROM "AuditLog" WHERE "metadata"::text LIKE $2)`, like, "%livecheck-"+marker+"%").Scan(&rows, &audit); err != nil {
		return err
	}
	if rows != 0 || audit != 0 {
		return fmt.Errorf("the real database still holds %d placeholder row(s) and %d audit row(s) of the rehearsal", rows, audit)
	}
	return nil
}

// openRehearsal connects to the real database, which must be local and must
// not be the one the run writes (clone).
func openRehearsal(ctx context.Context, realURL, cloneURL string) (*rehearsal, error) {
	ru, err1 := url.Parse(realURL)
	cu, err2 := url.Parse(cloneURL)
	if err1 != nil || err2 != nil {
		return nil, errors.New("-rehearse-db and DATABASE_URL must be URLs")
	}
	if h := ru.Hostname(); h != "localhost" && h != "127.0.0.1" {
		return nil, fmt.Errorf("-rehearse-db points at %q, not the local dev database", h)
	}
	if ru.Host == cu.Host && ru.Path == cu.Path {
		return nil, errors.New("a rehearsal's DATABASE_URL must be the clone, not the real database (-rehearse-db)")
	}
	secret := os.Getenv("CLERK_ADMIN_WEBHOOK_SECRET")
	if _, err := signSvix(secret, "probe", time.Now(), nil); err != nil {
		return nil, err
	}
	db, err := pgxpool.New(ctx, realURL)
	if err != nil {
		return nil, err
	}
	return &rehearsal{real: db, secret: secret}, nil
}
