package objectstore

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeKey builds the secret at run time: no secret-shaped literal in the tree.
func testStore() *Store {
	return New(Config{Endpoint: "https://acct.r2.example.test", AccessKeyID: "AKID" + "TEST",
		SecretAccessKey: strings.Repeat("s", 40), Bucket: "bkt", UploadExpiry: 5 * time.Minute, ViewExpiry: time.Hour})
}

func TestPresignedUploadSignsTheContentTypeAndNothingExtra(t *testing.T) {
	raw, err := testStore().PresignPut(context.Background(), "profile-media/logo/m1/a.png", "image/png")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	if u.Host != "acct.r2.example.test" || !strings.HasPrefix(u.Path, "/bkt/profile-media/logo/m1/a.png") {
		t.Fatalf("url: %s", u)
	}
	if q.Get("X-Amz-Expires") != "300" || q.Get("X-Amz-Signature") == "" {
		t.Fatalf("expiry or signature: %v", q)
	}
	if h := q.Get("X-Amz-SignedHeaders"); !strings.Contains(h, "content-type") {
		t.Fatalf("content type is not signed: %s", h)
	}
	for k := range q {
		if strings.Contains(strings.ToLower(k), "checksum") {
			t.Fatalf("a checksum parameter would break the browser's PUT: %s", k)
		}
	}
}

func TestPresignedDownloadExpiry(t *testing.T) {
	raw, err := testStore().PresignGet(context.Background(), "profile-media/cover/m1/a.png")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	if u.Query().Get("X-Amz-Expires") != "3600" {
		t.Fatalf("expires: %v", u.Query())
	}
}

func TestUnconfiguredStoreRefuses(t *testing.T) {
	var s *Store
	if _, err := s.PresignGet(context.Background(), "k"); !errors.Is(err, ErrNotConfigured) {
		t.Fatal(err)
	}
	if err := s.Delete(context.Background(), "k"); !errors.Is(err, ErrNotConfigured) {
		t.Fatal(err)
	}
}

func TestOwnedProfileMediaKey(t *testing.T) {
	good := ProfileMediaKey("logo", "m1", "png")
	cases := []struct {
		key  string
		want error
	}{
		{good, nil},
		{"", ErrMissingKey},
		{"profile-media/logo/m1/../m2/x.png", ErrInvalidKey},
		{"profile-media//logo/m1/x.png", ErrInvalidKey},
		{"profile-media/logo/m2/x.png", ErrNotOwned},       // another merchant's
		{"profile-media/gallery/m1/x.png", ErrNotOwned},    // not a kind a profile holds
		{"profile-media/logo/m1/a/b.png", ErrNotOwned},     // one segment only
		{"profile-media/logo/m1-extra/x.png", ErrNotOwned}, // a prefix collision
		{"merchants/u1/documents/f/x.pdf", ErrNotOwned},    // a document key
		{"profile-media/logo/m1/", ErrNotOwned},            // no file
	}
	for _, c := range cases {
		if err := OwnedProfileMediaKey(c.key, "m1"); !errors.Is(err, c.want) {
			t.Errorf("%q: %v, want %v", c.key, err, c.want)
		}
	}
}

// The size is part of what is signed, so storage refuses a longer file.
func TestPresignedUploadSignsTheSize(t *testing.T) {
	sign := func(n int64) url.Values {
		t.Helper()
		raw, err := testStore().PresignPutSized(context.Background(), "staging/a", "application/pdf", n)
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(raw)
		return u.Query()
	}
	small, big := sign(1000), sign(2000)
	if h := small.Get("X-Amz-SignedHeaders"); !strings.Contains(h, "content-length") || !strings.Contains(h, "content-type") {
		t.Fatalf("signed headers: %s", h)
	}
	if small.Get("X-Amz-Signature") == big.Get("X-Amz-Signature") {
		t.Fatal("the size does not change the signature")
	}
	if _, err := testStore().PresignPutSized(context.Background(), "staging/a", "application/pdf", 0); err == nil {
		t.Fatal("signed without a size")
	}
}
