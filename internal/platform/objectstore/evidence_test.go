package objectstore

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// storage is a minimal S3 endpoint: one bucket, conditional reads and copies.
type storage struct {
	objects map[string]string // path → body; the ETag is "v:<body>"
	types   map[string]string
}

func (s *storage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/bkt/")
	fail := func(code int, name string) {
		w.WriteHeader(code)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, `<Error><Code>`+name+`</Code></Error>`)
		}
	}
	if src, _ := url.PathUnescape(r.Header.Get("x-amz-copy-source")); src != "" {
		body, ok := s.objects[strings.TrimPrefix(src, "bkt/")]
		switch {
		case !ok:
			fail(404, "NoSuchKey")
		case r.Header.Get("x-amz-copy-source-if-match") != `"v:`+body+`"`:
			fail(412, "PreconditionFailed")
		default:
			s.objects[key], s.types[key] = body, r.Header.Get("Content-Type")
			_, _ = io.WriteString(w, `<CopyObjectResult><ETag>"v:`+body+`"</ETag></CopyObjectResult>`)
		}
		return
	}
	body, ok := s.objects[key]
	if !ok {
		fail(404, "NoSuchKey")
		return
	}
	if m := r.Header.Get("If-Match"); m != "" && m != `"v:`+body+`"` {
		fail(412, "PreconditionFailed")
		return
	}
	w.Header().Set("ETag", `"v:`+body+`"`)
	w.Header().Set("Content-Type", s.types[key])
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	} else {
		w.Header().Set("Content-Length", "5")
	}
}

func TestConditionalCopy(t *testing.T) {
	fake := &storage{objects: map[string]string{"staging/a b/1": "first"}, types: map[string]string{"staging/a b/1": "text/plain"}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	st := New(Config{Endpoint: srv.URL, AccessKeyID: "AKID" + "TEST", SecretAccessKey: strings.Repeat("s", 40), Bucket: "bkt", UploadExpiry: time.Minute, ViewExpiry: time.Minute})
	ctx := context.Background()

	o, err := st.Head(ctx, "staging/a b/1")
	if err != nil || o.Size != 5 || o.ContentType != "text/plain" {
		t.Fatalf("head: %+v %v", o, err)
	}
	if b, err := st.Get(ctx, "staging/a b/1", o.ETag, 5); err != nil || string(b) != "first" {
		t.Fatalf("get: %q %v", b, err)
	}
	if _, err := st.Get(ctx, "staging/a b/1", o.ETag, 4); !errors.Is(err, ErrObjectTooLarge) {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := st.Head(ctx, "staging/none"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := st.CopyIfMatch(ctx, "staging/a b/1", o.ETag, "evidence/x", "image/png"); err != nil || fake.types["evidence/x"] != "image/png" {
		t.Fatalf("copy: %v %q", err, fake.types["evidence/x"])
	}
	// The upload is replaced after it was read: neither a read nor a copy of
	// "the same" object succeeds.
	fake.objects["staging/a b/1"] = "other"
	if _, err := st.Get(ctx, "staging/a b/1", o.ETag, 100); !errors.Is(err, ErrObjectChanged) {
		t.Fatalf("changed, get: %v", err)
	}
	if _, err := st.CopyIfMatch(ctx, "staging/a b/1", o.ETag, "evidence/y", "image/png"); !errors.Is(err, ErrObjectChanged) {
		t.Fatalf("changed, copy: %v", err)
	}
	if _, ok := fake.objects["evidence/y"]; ok {
		t.Fatal("a changed object was copied")
	}
}

func TestEvidenceKeys(t *testing.T) {
	id := NewUploadID()
	if !IsUploadID(id) || IsUploadID("../"+id) || IsUploadID(strings.ToUpper(id)+"x") || IsUploadID("") {
		t.Fatal("upload id")
	}
	if got := StagingKey("merchant/m1/t1", id); got != "staging/merchant/m1/t1/"+id {
		t.Fatal(got)
	}
	a, b := EvidenceKey("merchant/m1/t1"), EvidenceKey("merchant/m1/t1")
	if a == b || !strings.HasPrefix(a, "evidence/merchant/m1/t1/") {
		t.Fatal(a, b)
	}
}
