package admin

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type oneAdmin struct{ rec *Record }

func (d oneAdmin) Admin(context.Context, string) (*Record, error) { return d.rec, nil }

// recordingDB is a store.DB that records the statements it is sent.
type recordingDB struct {
	mu    sync.Mutex
	execs []string
	fail  error
}

func (d *recordingDB) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.execs = append(d.execs, sql)
	if d.fail != nil {
		return pgconn.CommandTag{}, d.fail
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (d *recordingDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("not used")
}

func (d *recordingDB) QueryRow(context.Context, string, ...any) pgx.Row { return nil }

// TestResolverWritesLastSeen: built WithLastSeen, the resolver writes
// lastSeenAt (TouchLastSeenSQL, which never sets updatedAt) for an active
// admin, off the request's path; a failure never fails the request; an
// account that is refused is not touched; and without WithLastSeen (the
// default until the 8F-2 cutover) nothing is written.
func TestResolverWritesLastSeen(t *testing.T) {
	active := &Record{ID: "adm_1", Status: StatusActive}
	resolve := func(r *Resolver, rec *Record) (chan error, error) {
		done := make(chan error, 1)
		r.dir = oneAdmin{rec}
		r.touched = func(_ string, _ bool, err error) { done <- err }
		_, err := r.Resolve(context.Background(), "user_x")
		return done, err
	}
	wait := func(t *testing.T, done chan error) (error, bool) {
		t.Helper()
		select {
		case err := <-done:
			return err, true
		case <-time.After(2 * time.Second):
			return nil, false
		}
	}

	t.Run("off by default", func(t *testing.T) {
		db := &recordingDB{}
		done, err := resolve(NewResolver(nil), active)
		if err != nil {
			t.Fatal(err)
		}
		if _, touched := wait(t, done); touched || len(db.execs) != 0 {
			t.Fatal("a resolver without WithLastSeen wrote lastSeenAt")
		}
	})

	t.Run("on: one throttled write without updatedAt", func(t *testing.T) {
		db := &recordingDB{}
		done, err := resolve(NewResolver(nil).WithLastSeen(db), active)
		if err != nil {
			t.Fatal(err)
		}
		if werr, touched := wait(t, done); !touched || werr != nil {
			t.Fatalf("touched %v, err %v", touched, werr)
		}
		if len(db.execs) != 1 || db.execs[0] != TouchLastSeenSQL || strings.Contains(db.execs[0], `"updatedAt"`) {
			t.Fatalf("statements %q", db.execs)
		}
	})

	t.Run("a failed write never fails the request", func(t *testing.T) {
		db := &recordingDB{fail: errors.New("connection refused")}
		done, err := resolve(NewResolver(nil).WithLastSeen(db), active)
		if err != nil {
			t.Fatalf("the request failed with the write: %v", err)
		}
		if werr, touched := wait(t, done); !touched || werr == nil {
			t.Fatalf("touched %v, err %v", touched, werr)
		}
	})

	t.Run("a refused account is not touched", func(t *testing.T) {
		db := &recordingDB{}
		done, err := resolve(NewResolver(nil).WithLastSeen(db), &Record{ID: "adm_2", Status: "suspended"})
		if !errors.Is(err, ErrSuspended) {
			t.Fatalf("err %v, want ErrSuspended", err)
		}
		if _, touched := wait(t, done); touched || len(db.execs) != 0 {
			t.Fatal("a suspended admin was touched")
		}
	})
}
