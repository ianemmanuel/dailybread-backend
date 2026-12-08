package main

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"testing"
	"time"
)

// whsec builds a whsec_ secret from raw key bytes at run time, so no
// secret-shaped literal sits in the source for scanners to flag (CLAUDE.md).
func whsec(t *testing.T, key []byte) string {
	t.Helper()
	return "whsec_" + base64.StdEncoding.EncodeToString(key)
}

// Svix's published verification example (docs.svix.com, "Verifying payloads
// manually"): its documentation key, given here as hex, not a real secret.
func TestSignSvix(t *testing.T) {
	docKey, err := hex.DecodeString("31f290f6bf06298aab4f08d43c3f082cf648a362da2da4b0")
	if err != nil {
		t.Fatal(err)
	}
	got, err := signSvix(whsec(t, docKey), "msg_p5jXN8AQM9LWM0D4loKWxJek",
		time.Unix(1614265330, 0), []byte(`{"test": 2432232314}`))
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; err != nil || got != want {
		t.Fatalf("signSvix = %q, %v; want %q", got, err, want)
	}
	if _, err := signSvix("", "m", time.Now(), nil); err == nil {
		t.Fatal("an empty secret must be refused")
	}
}

func TestOpenRehearsalRefusesTheRealDatabaseAsClone(t *testing.T) {
	t.Setenv("CLERK_ADMIN_WEBHOOK_SECRET", whsec(t, bytes.Repeat([]byte{0x42}, 24)))
	const real = "postgres://u:p@localhost:5432/dailybread"
	if _, err := openRehearsal(t.Context(), real, real+"?sslmode=disable"); err == nil {
		t.Fatal("a rehearsal writing the real database must be refused")
	}
	if _, err := openRehearsal(t.Context(), "postgres://u:p@db.example.com/x", "postgres://u:p@localhost/clone"); err == nil {
		t.Fatal("a non-local real database must be refused")
	}
}
