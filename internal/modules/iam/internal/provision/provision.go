// Package provision is IAM's one writer of merchant and customer principals
// (Go ADR-0002 §2.8–2.10, §3.2). The webhook and first-request provisioning
// both go through ApplyUser, so the two paths cannot diverge.
package provision

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Outcome says what a write did, for the log and the tests.
type Outcome string

const (
	Created          Outcome = "created"
	Updated          Outcome = "updated"
	Stale            Outcome = "stale: not newer than the last event applied"
	PrincipalDeleted Outcome = "ignored: the principal is deleted"
	NotAtClerk       Outcome = "skipped: Clerk has no such user (deleted, or a test event)"
	Deleted          Outcome = "deleted"
	NothingToDelete  Outcome = "ignored: no live principal to delete"
)

// Permanent wraps a failure that retrying cannot fix (an unprocessable
// payload, an email held by another live Clerk user). The webhook answers 200
// and marks the delivery failed.
type Permanent struct{ Err error }

func (p *Permanent) Error() string { return p.Err.Error() }
func (p *Permanent) Unwrap() error { return p.Err }

func permanent(format string, a ...any) error { return &Permanent{fmt.Errorf(format, a...)} }

// Provisioner writes principals. Clerk is the realm's Backend API client.
type Provisioner struct {
	DB    store.TxDB
	Clerk map[auth.Audience]*clerkapi.Client
	Now   func() time.Time // time.Now when nil

	mu       sync.Mutex
	fallback map[auth.Audience][]time.Time // first-request creations, newest last
	started  time.Time
}

// New builds a Provisioner.
func New(db store.TxDB, clerk map[auth.Audience]*clerkapi.Client) *Provisioner {
	return &Provisioner{DB: db, Clerk: clerk, fallback: map[auth.Audience][]time.Time{}, started: time.Now().UTC()}
}

func (p *Provisioner) now() time.Time {
	if p.Now != nil {
		return p.Now().UTC()
	}
	return time.Now().UTC()
}

// ApplyUser is THE upsert: create the realm's principal for a Clerk user, or
// apply a newer profile to it. Out-of-order tolerant: an event not newer than
// the last applied (clerkUpdatedAt) changes nothing. A deleted principal is
// never revived; a new Clerk identity always gets a new principal (§2.9).
func (p *Provisioner) ApplyUser(ctx context.Context, db store.TxDB, realm auth.Audience, u *clerkapi.User) (Outcome, error) {
	email, at := u.PrimaryEmail(), u.Updated()
	switch {
	case u.ID == "" || email == "":
		return "", permanent("clerk user has no id or no email address")
	case at.IsZero():
		return "", permanent("clerk user has no updated_at")
	}
	for attempt := 0; ; attempt++ {
		st, err := store.State(ctx, db, realm, u.ID)
		if err != nil {
			return "", err
		}
		if st == nil {
			np := store.NewPrincipal{ExternalAuthID: u.ID, Email: email, ClerkUpdatedAt: at}
			if realm == auth.Customer { // name and phone: at creation only (§3.2c)
				np.FullName, np.Phone = u.FullName(), u.PrimaryPhone()
			}
			_, inserted, err := store.Insert(ctx, db, realm, np)
			switch {
			case errors.Is(err, store.ErrEmailTaken) && attempt == 0:
				if err := p.releaseEmail(ctx, db, realm, email, u.ID); err != nil {
					return "", err
				}
				continue
			case err != nil:
				return "", emailErr(err)
			case inserted:
				return Created, nil
			}
			continue // a concurrent provisioning created it: apply as an update
		}
		if st.Deleted {
			return PrincipalDeleted, nil
		}
		applied, err := store.UpdateFromClerk(ctx, db, realm, u.ID, email, at)
		switch {
		case errors.Is(err, store.ErrEmailTaken) && attempt == 0:
			if err := p.releaseEmail(ctx, db, realm, email, u.ID); err != nil {
				return "", err
			}
			continue
		case err != nil:
			return "", emailErr(err)
		case applied:
			return Updated, nil
		default:
			return Stale, nil
		}
	}
}

func emailErr(err error) error {
	if errors.Is(err, store.ErrEmailTaken) {
		return &Permanent{err}
	}
	return err
}

// releaseEmail handles an email held by another live principal. Clerk allows
// one user per email in an instance, so the holder's Clerk user may be gone
// with its user.deleted lost (e.g. delivered to the Express backend before
// the cutover). ONLY a definitive Clerk 404 (resource_not_found) releases it:
// the principal is marked deleted and an AuditLog entry written, atomically.
// Any other Clerk answer (5xx, timeout, an ambiguous 404) leaves it untouched
// and fails the event as transient, so Svix retries. If the holder exists at
// Clerk the conflict is real and permanent.
func (p *Provisioner) releaseEmail(ctx context.Context, db store.TxDB, realm auth.Audience, email, newID string) error {
	holder, err := store.LiveByEmail(ctx, db, realm, email)
	if err != nil || holder == nil {
		return err // nil holder: freed meanwhile, retry
	}
	_, err = p.client(realm).GetUser(ctx, holder.ExternalAuthID)
	switch {
	case errors.Is(err, clerkapi.ErrNotFound):
		released, err := store.ReleaseOrphan(ctx, db, realm, *holder, newID)
		if err != nil {
			return err
		}
		if released {
			logger.FromContext(ctx).Warn("Email was held by a principal whose Clerk user no longer exists — marked it deleted (audited)",
				slog.String("realm", string(realm)), slog.String("deletedPrincipalId", holder.ID))
		}
		return nil
	case err != nil:
		return fmt.Errorf("checking the email's current holder at Clerk (left untouched): %w", err)
	default:
		return permanent("email belongs to another live principal (%s) whose Clerk user exists", holder.ID)
	}
}

// FromEvent applies a user.created or user.updated payload. A Clerk user IAM
// has no principal for is first confirmed at Clerk, and its CURRENT profile
// is used: a stale user.created for a user deleted since (or a dashboard test
// event with a made-up id) creates nothing.
func (p *Provisioner) FromEvent(ctx context.Context, db store.TxDB, realm auth.Audience, u *clerkapi.User) (Outcome, error) {
	if u.ID == "" {
		return "", permanent("payload has no user id")
	}
	st, err := store.State(ctx, db, realm, u.ID)
	if err != nil {
		return "", err
	}
	if st != nil {
		return p.ApplyUser(ctx, db, realm, u)
	}
	current, err := p.client(realm).GetUser(ctx, u.ID)
	if errors.Is(err, clerkapi.ErrNotFound) {
		return NotAtClerk, nil
	}
	if err != nil {
		return "", err
	}
	return p.ApplyUser(ctx, db, realm, current)
}

// Delete applies user.deleted.
func (p *Provisioner) Delete(ctx context.Context, db store.TxDB, realm auth.Audience, clerkID string) (Outcome, error) {
	if clerkID == "" {
		return "", permanent("user.deleted has no user id")
	}
	ok, err := store.Delete(ctx, db, realm, clerkID)
	if err != nil {
		return "", err
	}
	if !ok {
		return NothingToDelete, nil
	}
	return Deleted, nil
}

// Provision is first-request provisioning (§2.8): a verified token whose
// Clerk user has no principal. The profile comes from the Backend API, never
// from the token. exists reports whether the realm now has a principal for
// the user. Each creation here means a webhook did not arrive: it is counted
// and logged at warn.
func (p *Provisioner) Provision(ctx context.Context, realm auth.Audience, clerkID string) (exists bool, err error) {
	u, err := p.client(realm).GetUser(ctx, clerkID)
	if errors.Is(err, clerkapi.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	out, err := p.ApplyUser(ctx, p.DB, realm, u)
	if err != nil {
		return false, err
	}
	if out == Created {
		p.mu.Lock()
		list := append(p.fallback[realm], p.now())
		if len(list) > 10000 {
			list = list[len(list)-10000:]
		}
		p.fallback[realm] = list
		total := len(list)
		p.mu.Unlock()
		logger.FromContext(ctx).Warn("Principal provisioned on first request — its webhook has not arrived",
			slog.String("metric", "iam_provisioned_without_webhook"), slog.String("realm", string(realm)),
			slog.Int("countSinceStart", total))
	}
	return out != PrincipalDeleted, nil
}

// FallbackSince counts first-request creations since t, and returns when the
// count started (process start: the counter is in memory).
func (p *Provisioner) FallbackSince(realm auth.Audience, t time.Time) (n int, countingSince time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, at := range p.fallback[realm] {
		if !at.Before(t) {
			n++
		}
	}
	return n, p.started
}

func (p *Provisioner) client(realm auth.Audience) *clerkapi.Client { return p.Clerk[realm] }
