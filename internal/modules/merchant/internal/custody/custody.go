// Package custody is what Merchant Management answers Compliance, in process
// (merchant PLAN Part 3): which application a document belongs to and who may
// decide on it. The suspension records it asks for are package suspensions'.
package custody

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/applications"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/outlets"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/review"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Contract answers Compliance.
type Contract struct {
	Merchants, Outlets *review.Engine
}

var errNone = httpx.NewError(404, "NOT_FOUND", "Application not found")

func (c *Contract) engine(kind string) *review.Engine {
	if kind == review.KindOutlet {
		return c.Outlets
	}
	return c.Merchants
}

// sent adds whether the application was ever sent for review, and its latest
// submission.
func sent(ctx context.Context, q *sqlc.Queries, s review.Subject) (review.Subject, error) {
	var k sqlc.ReviewCase
	var err error
	if s.Kind == review.KindOutlet {
		k, err = q.CaseOfOutletApplication(ctx, s.ID)
	} else {
		k, err = q.CaseOfMerchantApplication(ctx, s.ID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	subs, err := q.CaseSubmissions(ctx, k.ID)
	if err != nil {
		return s, err
	}
	if s.Submitted = len(subs) > 0; s.Submitted {
		s.SubmissionID = subs[len(subs)-1].ID
	}
	return s, nil
}

func read(ctx context.Context, q *sqlc.Queries, kind, id string, lock bool) (review.Subject, error) {
	if kind == review.KindOutlet {
		get := q.OutletApplicationByID
		if lock {
			get = q.OutletApplicationForUpdate
		}
		a, err := get(ctx, id)
		if err != nil {
			return review.Subject{}, err
		}
		m, err := q.MerchantForOutletApplication(ctx, a.MerchantId)
		if err != nil {
			return review.Subject{}, err
		}
		return sent(ctx, q, outlets.Subject(a, m.MerchantTypeId))
	}
	get := q.ApplicationByID
	if lock {
		get = q.ApplicationForUpdate
	}
	a, err := get(ctx, id)
	if err != nil {
		return review.Subject{}, err
	}
	return sent(ctx, q, applications.Subject(a))
}

// Applicant is the login's open merchant application, else its latest.
func (c *Contract) Applicant(ctx context.Context, db store.DB, merchantUserID string, lock bool) (review.Subject, error) {
	q := sqlc.New(db)
	a, err := q.CurrentApplicationOf(ctx, merchantUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return review.Subject{}, errNone
	}
	if err != nil {
		return review.Subject{}, err
	}
	return read(ctx, q, review.KindMerchant, a.ID, lock)
}

// OutletApplication is one of the merchant's outlet applications; another
// merchant's is 404.
func (c *Contract) OutletApplication(ctx context.Context, db store.DB, merchantID, id string, lock bool) (review.Subject, error) {
	s, err := read(ctx, sqlc.New(db), review.KindOutlet, id, lock)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && s.MerchantID != merchantID {
		return review.Subject{}, errNone
	}
	return s, err
}

func actor(admin *iam.Actor) review.Actor {
	au, _ := iam.AdminAuthorityOf(admin)
	return review.Actor{ID: admin.ID, Scope: au.Scope, Perms: au.Permissions}
}

// Reviewing locks an application for a decision on one of its documents. The
// admin must be the one reviewing it, now.
func (c *Contract) Reviewing(ctx context.Context, tx store.PgTx, admin *iam.Actor, kind, id string) (review.Subject, error) {
	t := store.Join(tx)
	if err := c.engine(kind).DecidingDocument(ctx, t, actor(admin), id); err != nil {
		return review.Subject{}, err
	}
	return read(ctx, t.Q, kind, id, false)
}

// Visible is an application the admin can see.
func (c *Contract) Visible(ctx context.Context, db store.DB, admin *iam.Actor, kind, id string, lock bool) (review.Subject, error) {
	s, err := read(ctx, sqlc.New(db), kind, id, lock)
	err = c.engine(kind).Visible(actor(admin), review.App{ID: s.ID, CountryID: s.CountryID, Status: s.Status}, err)
	return s, err
}

// OutletApproval is an outlet's latest approved application and when it was
// approved; "" for an outlet older than applications.
func (*Contract) OutletApproval(ctx context.Context, db store.DB, outletID string) (string, time.Time, error) {
	r, err := sqlc.New(db).OutletApproval(ctx, store.Text(outletID))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, nil
	}
	return r.ID, r.ReviewedAt.Time, err
}

// CountReached counts the live merchants and outlets a requirement with these
// facts reaches; an empty one is any. A merchant's reaches all its outlets.
func (*Contract) CountReached(ctx context.Context, db store.DB, s review.Subject) (merchants, outlets int, err error) {
	r, err := sqlc.New(db).CountReached(ctx, sqlc.CountReachedParams{CountryID: s.CountryID, MerchantTypeID: store.Text(s.MerchantTypeID), Outlets: s.Kind == review.KindOutlet,
		CityID: store.Text(s.CityID), OperatingFormatID: store.Text(s.FormatID)})
	return int(r.Merchants), int(r.Outlets), err
}

// Open pages the applications under way, by id.
func (c *Contract) Open(ctx context.Context, db store.DB, kind, afterID string, limit int) ([]review.Subject, error) {
	q := sqlc.New(db)
	var out []review.Subject
	if kind == review.KindOutlet {
		rows, err := q.OpenOutletApplicationsPage(ctx, sqlc.OpenOutletApplicationsPageParams{AfterID: afterID, PageSize: int32(limit)}) //nolint:gosec // a page
		if err != nil {
			return nil, err
		}
		for _, a := range rows {
			m, err := q.MerchantForOutletApplication(ctx, a.MerchantId)
			if err != nil {
				return nil, err
			}
			out = append(out, outlets.Subject(a, m.MerchantTypeId))
		}
		return out, nil
	}
	rows, err := q.OpenMerchantApplicationsPage(ctx, sqlc.OpenMerchantApplicationsPageParams{AfterID: afterID, PageSize: int32(limit)}) //nolint:gosec // a page
	for _, a := range rows {
		out = append(out, applications.Subject(a))
	}
	return out, err
}
