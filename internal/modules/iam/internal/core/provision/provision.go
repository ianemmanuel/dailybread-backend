// Package provision is IAM's one writer of the principals it creates from
// Clerk (Go ADR-0002 §2.8–2.10, §3.2). The webhook and first-request
// provisioning both go through ApplyUser, so the two paths cannot diverge.
// It is realm-agnostic: each realm's table is reached through the Principals
// its realm package implements.
package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/clerkapi"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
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

// Principals is one realm's principal table as provisioning writes it,
// implemented by the realm's package. Every write touches only IAM's columns
// (ADR-0004 §2 exception, TestGoWritesOnlyItsColumns). A missing row is
// (nil, nil).
type Principals interface {
	// State is the principal of a Clerk user.
	State(ctx context.Context, db store.TxDB, externalAuthID string) (*State, error)
	// Insert creates the principal from a Clerk user (u.ID, PrimaryEmail,
	// Updated, and whatever else the realm takes at creation). inserted is
	// false when one already exists for the Clerk user (a concurrent
	// provisioning won); store.ErrEmailTaken when another live principal
	// holds the email.
	Insert(ctx context.Context, db store.TxDB, u *clerkapi.User) (inserted bool, err error)
	// UpdateFromClerk applies a newer profile (the email, never a name) to a
	// live principal; applied is false when it is deleted or the user is not
	// newer than the last applied (clerkUpdatedAt).
	UpdateFromClerk(ctx context.Context, db store.TxDB, u *clerkapi.User) (applied bool, err error)
	// Delete deletes the principal of a Clerk user that was deleted; false when
	// nothing live was deleted.
	Delete(ctx context.Context, db store.TxDB, externalAuthID string) (deleted bool, err error)
	// ReleaseOrphan deletes a live principal whose Clerk user no longer exists, and
	// records why in AuditLog, atomically: the email it holds is needed by forUser.
	// false when it was no longer live.
	ReleaseOrphan(ctx context.Context, db store.TxDB, holder Holder, email string, forUser *clerkapi.User) (released bool, err error)
	// LiveByEmail is the live principal holding email.
	LiveByEmail(ctx context.Context, db store.TxDB, email string) (*Holder, error)
}

// State is what provisioning needs to know about an existing principal.
type State struct {
	ID             string
	Deleted        bool
	ClerkUpdatedAt *time.Time
}

// Holder is a live principal found by email.
type Holder struct{ ID, ExternalAuthID string }

// Realm is what provisioning writes one realm with.
type Realm struct {
	Clerk      *clerkapi.Client // the realm's Clerk Backend API
	Principals Principals
}

// Provisioner writes principals, for the realms it is given.
type Provisioner struct {
	DB     store.TxDB
	Realms map[auth.Audience]Realm
	Now    func() time.Time // time.Now when nil

	mu       sync.Mutex
	fallback map[auth.Audience][]time.Time // first-request creations, newest last
	started  time.Time
}

// New builds a Provisioner.
func New(db store.TxDB, realms map[auth.Audience]Realm) *Provisioner {
	return &Provisioner{DB: db, Realms: realms, fallback: map[auth.Audience][]time.Time{}, started: time.Now().UTC()}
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
	rl, err := p.realm(realm)
	if err != nil {
		return "", err
	}
	for attempt := 0; ; attempt++ {
		st, err := rl.Principals.State(ctx, db, u.ID)
		if err != nil {
			return "", err
		}
		if st == nil {
			inserted, err := rl.Principals.Insert(ctx, db, u)
			switch {
			case errors.Is(err, store.ErrEmailTaken) && attempt == 0:
				if err := p.releaseEmail(ctx, db, realm, email, u); err != nil {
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
		applied, err := rl.Principals.UpdateFromClerk(ctx, db, u)
		switch {
		case errors.Is(err, store.ErrEmailTaken) && attempt == 0:
			if err := p.releaseEmail(ctx, db, realm, email, u); err != nil {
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
func (p *Provisioner) releaseEmail(ctx context.Context, db store.TxDB, realm auth.Audience, email string, u *clerkapi.User) error {
	rl, err := p.realm(realm)
	if err != nil {
		return err
	}
	holder, err := rl.Principals.LiveByEmail(ctx, db, email)
	if err != nil || holder == nil {
		return err // nil holder: freed meanwhile, retry
	}
	_, err = rl.Clerk.GetUser(ctx, holder.ExternalAuthID)
	switch {
	case errors.Is(err, clerkapi.ErrNotFound):
		released, err := rl.Principals.ReleaseOrphan(ctx, db, *holder, email, u)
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
	rl, err := p.realm(realm)
	if err != nil {
		return "", err
	}
	st, err := rl.Principals.State(ctx, db, u.ID)
	if err != nil {
		return "", err
	}
	if st != nil {
		return p.ApplyUser(ctx, db, realm, u)
	}
	current, err := rl.Clerk.GetUser(ctx, u.ID)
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
	rl, err := p.realm(realm)
	if err != nil {
		return "", err
	}
	ok, err := rl.Principals.Delete(ctx, db, clerkID)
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
	rl, err := p.realm(realm)
	if err != nil {
		return false, err
	}
	u, err := rl.Clerk.GetUser(ctx, clerkID)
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

func (p *Provisioner) realm(realm auth.Audience) (Realm, error) {
	rl, ok := p.Realms[realm]
	if !ok || rl.Principals == nil || rl.Clerk == nil {
		return Realm{}, errors.New("iam provision: realm " + string(realm) + " has no principal writes")
	}
	return rl, nil
}

// DeleteOrphan is ReleaseOrphan for a realm whose deletion is its Delete and nothing
// more: both in one savepoint, with an AuditLog entry of this entity and action.
func DeleteOrphan(ctx context.Context, db store.TxDB, pr Principals, entity, action string, holder Holder, newClerkUserID string) (released bool, err error) {
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		ok, err := pr.Delete(ctx, tx, holder.ExternalAuthID)
		if err != nil || !ok {
			return err
		}
		released = true
		changes, _ := json.Marshal(map[string]any{"before": map[string]any{"deleted": false}, "after": map[string]any{"deleted": true}})
		meta, _ := json.Marshal(map[string]any{
			"reason":                 "Clerk answered 404 resource_not_found for this principal's Clerk user; its email was needed by a new Clerk user",
			"clerkUserId":            holder.ExternalAuthID,
			"releasedForClerkUserId": newClerkUserID,
			"actor":                  "system:iam-webhook",
		})
		return store.InsertSystemAudit(ctx, tx, action, entity, holder.ID, changes, meta)
	})
	return released, err
}
