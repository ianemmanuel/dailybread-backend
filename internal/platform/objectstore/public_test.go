package objectstore

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicBucket(t *testing.T) {
	var got struct{ method, path, kind, cache, body string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.method, got.path, got.kind, got.cache, got.body = r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("Cache-Control"), string(b)
	}))
	defer srv.Close()
	p := NewPublic(PublicConfig{Endpoint: srv.URL, AccessKeyID: "AKID" + "TEST", SecretAccessKey: strings.Repeat("s", 40), Bucket: "pub", Origin: "https://media.example/"})
	ctx := context.Background()
	if err := p.Put(ctx, "meals/a.jpg", "image/jpeg", []byte("bytes")); err != nil {
		t.Fatal(err)
	}
	if got.method != "PUT" || got.path != "/pub/meals/a.jpg" || got.kind != "image/jpeg" || got.cache != forever || got.body != "bytes" {
		t.Errorf("%+v", got)
	}
	if u := p.URL("meals/a.jpg"); u != "https://media.example/meals/a.jpg" {
		t.Error(u)
	}
	if err := p.Delete(ctx, "meals/a.jpg"); err != nil || got.method != "DELETE" {
		t.Error(err, got.method)
	}
	var none *Public
	if none.Enabled() || none.URL("x") != "" || !errors.Is(none.Put(ctx, "x", "y", []byte("z")), ErrNotConfigured) || !errors.Is(none.Delete(ctx, "x"), ErrNotConfigured) {
		t.Error("an unset bucket")
	}
	if p.Put(ctx, "meals/a.jpg", "image/jpeg", nil) == nil {
		t.Error("published an empty file")
	}
}
