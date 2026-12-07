package main

import (
	"testing"
	"time"
)

// Svix's published verification example.
func TestSignSvix(t *testing.T) {
	got, err := signSvix("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "msg_p5jXN8AQM9LWM0D4loKWxJek",
		time.Unix(1614265330, 0), []byte(`{"test": 2432232314}`))
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; err != nil || got != want {
		t.Fatalf("signSvix = %q, %v; want %q", got, err, want)
	}
	if _, err := signSvix("", "m", time.Now(), nil); err == nil {
		t.Fatal("an empty secret must be refused")
	}
}

func TestOpenRehearsalRefusesTheRealDatabaseAsClone(t *testing.T) {
	t.Setenv("CLERK_ADMIN_WEBHOOK_SECRET", "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	const real = "postgres://u:p@localhost:5432/dailybread"
	if _, err := openRehearsal(t.Context(), real, real+"?sslmode=disable"); err == nil {
		t.Fatal("a rehearsal writing the real database must be refused")
	}
	if _, err := openRehearsal(t.Context(), "postgres://u:p@db.example.com/x", "postgres://u:p@localhost/clone"); err == nil {
		t.Fatal("a non-local real database must be refused")
	}
}
