package clerkapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A user counts as deleted only when Clerk says so itself.
func TestEnsureDeleted(t *testing.T) {
	const gone = `{"errors":[{"code":"resource_not_found"}]}`
	type answer struct {
		status int
		body   string
	}
	for name, c := range map[string]struct {
		del, get answer
		done     bool
	}{
		"deleted":                            {answer{200, `{"deleted":true}`}, answer{500, ""}, true},
		"gone already":                       {answer{404, gone}, answer{404, gone}, true},
		"a 404 of something else, but gone":  {answer{404, "<html>"}, answer{404, gone}, true},
		"a 404 of something else throughout": {answer{404, "<html>"}, answer{404, "<html>"}, false},
		"a 404, and the user is there":       {answer{404, gone}, answer{200, `{"id":"u"}`}, false},
		"a 404, and then no answer":          {answer{404, gone}, answer{503, ""}, false},
		"down":                               {answer{503, ""}, answer{404, gone}, false},
		"refused":                            {answer{403, `{"errors":[{"code":"authorization_invalid"}]}`}, answer{404, gone}, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				a := c.get
				if r.Method == http.MethodDelete {
					a = c.del
				}
				w.WriteHeader(a.status)
				_, _ = w.Write([]byte(a.body))
			}))
			defer srv.Close()
			if err := (&Client{BaseURL: srv.URL, SecretKey: "k"}).EnsureDeleted(context.Background(), "u"); (err == nil) != c.done {
				t.Fatalf("%v, want done %v", err, c.done)
			}
		})
	}
	t.Run("no answer in time", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { time.Sleep(200 * time.Millisecond) }))
		defer srv.Close()
		if err := (&Client{BaseURL: srv.URL, SecretKey: "k", HTTP: &http.Client{Timeout: 20 * time.Millisecond}}).EnsureDeleted(context.Background(), "u"); err == nil {
			t.Fatal("a timeout counted as deleted")
		}
	})
}
