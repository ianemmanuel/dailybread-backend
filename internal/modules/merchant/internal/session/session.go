// Package session is Merchant Management's part of the session endpoints:
// the lifecycle state, the go-live status and the admin sidebar's merchant
// dots (Go ADR-0002 §3.1). IAM calls it through the merchant Module.
package session

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/logger"
)

// Merchant Management's contributions to the sessions (Go ADR-0002 §3.1):
// the merchant lifecycle and go-live readiness for the merchant session, and
// three nav dots for the admin session. Read-only; the merchant it answers
// for is the principal's ACTIVE membership (merchant PLAN 1.2).

// The JSON shapes are @repo/types' MerchantSessionApplication,
// MerchantSessionAccount and MerchantGoLiveStatus, field for field and in the
// order Express builds them.

// Contributor answers IAM's MerchantSessions and two of its MerchantNavFlags.
type Contributor struct{ q *sqlc.Queries }

// New reads through db (a pool, or a transaction in tests).
func New(db sqlc.DBTX) *Contributor { return &Contributor{q: sqlc.New(db)} }

type sessionApplication struct {
	ID              string      `json:"id"`
	Status          string      `json:"status"`
	CountryID       string      `json:"countryId"`
	MerchantTypeID  string      `json:"merchantTypeId"`
	SubmittedAt     *httpx.Time `json:"submittedAt"`
	ReviewedAt      *httpx.Time `json:"reviewedAt"`
	ApprovedAt      *httpx.Time `json:"approvedAt"`
	RejectionReason *string     `json:"rejectionReason"`
	RevisionNotes   *string     `json:"revisionNotes"`
	ReasonCode      *string     `json:"reasonCode"`
}

type sessionAccount struct {
	ID                string      `json:"id"`
	CountryID         string      `json:"countryId"`
	MerchantTypeID    string      `json:"merchantTypeId"`
	LegalBusinessName string      `json:"legalBusinessName"`
	SuspensionReason  *string     `json:"suspensionReason"`
	Status            string      `json:"status"`
	SuspendedAt       *httpx.Time `json:"suspendedAt"`
	SuspensionUntil   *httpx.Time `json:"suspensionUntil"`
	// DocumentsOpen: Compliance alone suspended it, so its documents pages
	// stay open to it (access.Gate.Documents).
	DocumentsOpen bool `json:"documentsOpen"`
}

// membership is the session's answer about the member (PLAN 1.2): its role,
// the permissions the role holds, and the outlets it covers (ALL, or
// RESTRICTED to outletIds). Additive to the Express shape.
type membership struct {
	MerchantID  string   `json:"merchantId"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	OutletScope string   `json:"outletScope"`
	OutletIDs   []string `json:"outletIds"`
}

// GoLiveStatus is getMerchantGoLiveStatus's answer: whether an ACTIVE
// merchant may sell, and what is in the way.
type GoLiveStatus struct {
	HasVerifiedPayoutAccount bool     `json:"hasVerifiedPayoutAccount"`
	PayoutAccountState       string   `json:"payoutAccountState"`
	HasActiveOutlet          bool     `json:"hasActiveOutlet"`
	HasProfile               bool     `json:"hasProfile"`
	IsProfileReviewClear     bool     `json:"isProfileReviewClear"`
	IsPublished              bool     `json:"isPublished"`
	CanGoLive                bool     `json:"canGoLive"`
	Blockers                 []string `json:"blockers"`
}

// MerchantLifecycle implements iam.MerchantSessions: loadMerchantContext's
// stages 1 and 2 past the identity gates (IAM has already refused a deleted,
// inactive or banned principal), and the go-live status for an ACTIVE one.
func (c *Contributor) MerchantLifecycle(ctx context.Context, merchantUserID string) (iam.MerchantLifecycle, error) {
	user := pgtype.Text{String: merchantUserID, Valid: true}
	var out iam.MerchantLifecycle

	// The merchant it acts for is its ACTIVE membership's (PLAN 1.2), not
	// MerchantAccount.userId: that is the applicant, not the authority.
	members, err := c.q.ActiveMembershipsOf(ctx, user)
	if err != nil {
		return out, err
	}
	var acc sqlc.AccountByIDRow
	if len(members) > 0 {
		m := members[0]
		ms := membership{MerchantID: m.MerchantId, Role: string(m.Role),
			Permissions: access.PermissionsOf(access.Role(m.Role)), OutletScope: string(m.OutletScope), OutletIDs: []string{}}
		if m.OutletScope != sqlc.OutletScopeTypeALL {
			links, err := c.q.MemberOutletIDs(ctx, []string{m.ID})
			if err != nil {
				return out, err
			}
			for _, l := range links {
				ms.OutletIDs = append(ms.OutletIDs, l.OutletId)
			}
		}
		out.Membership = ms
		acc, err = c.q.AccountByID(ctx, m.MerchantId)
	} else {
		err = pgx.ErrNoRows
	}
	switch {
	case err == nil:
		open := false
		if acc.Status == "SUSPENDED" {
			if open, err = c.q.SuspendedOnlyByCompliance(ctx, sqlc.SuspendedOnlyByComplianceParams{MerchantID: acc.ID, Now: pgtype.Timestamp{Time: time.Now().UTC(), Valid: true}}); err != nil {
				return out, err
			}
		}
		out.Account = sessionAccount{DocumentsOpen: open,
			ID: acc.ID, Status: string(acc.Status), CountryID: acc.CountryId, MerchantTypeID: acc.MerchantTypeId,
			LegalBusinessName: acc.LegalBusinessName, SuspensionReason: text(acc.SuspensionReason),
			SuspendedAt: ts(acc.SuspendedAt), SuspensionUntil: ts(acc.SuspensionUntil),
		}
		out.State = lifecycleState("", string(acc.Status), true)
		if out.State == "ACTIVE" {
			live, err := c.goLiveStatus(ctx, acc.ID)
			if err != nil {
				return out, err
			}
			out.GoLiveStatus = live
		}
		return out, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return out, err
	}

	app, err := c.q.ApplicationForUser(ctx, user)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		out.State = lifecycleState("", "", false)
		return out, nil
	case err != nil:
		return out, err
	}
	if app.IdentityReleased { // an overturned ban: nothing is in progress, and they may apply again
		out.State = lifecycleState("", "", false)
		return out, nil
	}
	out.Application = sessionApplication{
		ID: app.ID, Status: string(app.Status), CountryID: app.CountryId, MerchantTypeID: app.MerchantTypeId,
		SubmittedAt: ts(app.SubmittedAt), ReviewedAt: ts(app.ReviewedAt), ApprovedAt: ts(app.ApprovedAt),
		RejectionReason: text(app.RejectionReason), RevisionNotes: text(app.RevisionNotes), ReasonCode: text(app.ReasonCode),
	}
	if app.Status == "APPROVED" {
		logger.FromContext(ctx).Error("Application is APPROVED but no MerchantAccount exists — data inconsistency",
			"merchantUserId", merchantUserID, "applicationId", app.ID)
	}
	out.State = lifecycleState(string(app.Status), "", false)
	return out, nil
}

// lifecycleState is loadMerchantContext's deriveState: an account decides,
// else the application's status; no application is NOT_STARTED. APPROVED with
// no account cannot happen (approval creates both) and reads PENDING_REVIEW.
func lifecycleState(applicationStatus, accountStatus string, hasAccount bool) string {
	if hasAccount {
		switch accountStatus {
		case "SUSPENDED":
			return "SUSPENDED"
		case "BANNED": // terminal (architecture §2.1); the merchant app's banned screen
			return "BANNED"
		}
		return "ACTIVE"
	}
	switch applicationStatus {
	case "":
		return "NOT_STARTED"
	case "DRAFT":
		return "DRAFT"
	case "SUBMITTED", "UNDER_REVIEW":
		return "PENDING_REVIEW"
	case "NEEDS_REVISION":
		return "NEEDS_REVISION"
	case "REJECTED":
		return "REJECTED"
	case "WITHDRAWN":
		return "WITHDRAWN"
	default:
		return "PENDING_REVIEW"
	}
}

// GoLive is getMerchantGoLiveStatus for a merchant (the ERP's account page
// shows the same answer the merchant's session does).
func (c *Contributor) GoLive(ctx context.Context, merchantID string) (GoLiveStatus, error) {
	return c.goLiveStatus(ctx, merchantID)
}

func (c *Contributor) goLiveStatus(ctx context.Context, merchantID string) (GoLiveStatus, error) {
	verified, err := c.q.VerifiedPayoutAccountCount(ctx, merchantID)
	if err != nil {
		return GoLiveStatus{}, err
	}
	payoutState, err := c.q.CurrentPayoutAccountState(ctx, merchantID)
	if errors.Is(err, pgx.ErrNoRows) {
		payoutState, err = "NONE", nil
	}
	if err != nil {
		return GoLiveStatus{}, err
	}
	outlets, err := c.q.SellingOutletCount(ctx, sqlc.SellingOutletCountParams{
		MerchantID: merchantID, Now: pgtype.Timestamp{Time: time.Now().UTC(), Valid: true},
	})
	if err != nil {
		return GoLiveStatus{}, err
	}
	var profile *sqlc.ProfileForAccountRow
	if p, err := c.q.ProfileForAccount(ctx, merchantID); err == nil {
		profile = &p
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return GoLiveStatus{}, err
	}
	return goLive(verified > 0, payoutState, outlets > 0, profile), nil
}

// goLive is the pure half of getMerchantGoLiveStatus.
func goLive(hasVerifiedPayout bool, payoutState string, hasActiveOutlet bool, profile *sqlc.ProfileForAccountRow) GoLiveStatus {
	s := GoLiveStatus{
		HasVerifiedPayoutAccount: hasVerifiedPayout,
		PayoutAccountState:       payoutState,
		HasActiveOutlet:          hasActiveOutlet,
		HasProfile:               profile != nil,
		Blockers:                 []string{},
	}
	if profile != nil {
		s.IsProfileReviewClear = profile.ReviewStatus == "AUTO_APPROVED" || profile.ReviewStatus == "MANUALLY_APPROVED"
		s.IsPublished = profile.IsPublished
	}
	if !s.HasVerifiedPayoutAccount {
		s.Blockers = append(s.Blockers, "VERIFIED_PAYOUT_ACCOUNT")
	}
	if !s.HasProfile {
		s.Blockers = append(s.Blockers, "PROFILE")
	} else if !s.IsProfileReviewClear {
		s.Blockers = append(s.Blockers, "PROFILE_UNDER_REVIEW")
	}
	if !s.HasActiveOutlet {
		s.Blockers = append(s.Blockers, "OUTLET")
	}
	s.CanGoLive = len(s.Blockers) == 0
	return s
}

// HasOpenAppealIssues implements two of iam.MerchantNavFlags with
// HasFlaggedProfiles; the third dot is Compliance's (internal/app).
func (c *Contributor) HasOpenAppealIssues(ctx context.Context, countryIDs []string) (bool, error) {
	if len(countryIDs) == 0 {
		return false, nil
	}
	return c.q.HasOpenAppeal(ctx, countryIDs)
}

// HasFlaggedProfiles implements iam.MerchantNavFlags.
func (c *Contributor) HasFlaggedProfiles(ctx context.Context, countryIDs []string) (bool, error) {
	if len(countryIDs) == 0 {
		return false, nil
	}
	return c.q.HasFlaggedProfile(ctx, countryIDs)
}

func text(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func ts(t pgtype.Timestamp) *httpx.Time {
	if !t.Valid {
		return nil
	}
	v := httpx.Time(t.Time)
	return &v
}

var (
	_ iam.MerchantSessions = (*Contributor)(nil)
)

// OpenApplicationCounts implements the caseload half of
// listUnavailableReviewersWithCaseload: open applications (SUBMITTED,
// UNDER_REVIEW, NEEDS_REVISION) per assigned reviewer; absent = none.
func (c *Contributor) OpenApplicationCounts(ctx context.Context, reviewerIDs []string) (map[string]int, error) {
	out := map[string]int{}
	if len(reviewerIDs) == 0 {
		return out, nil
	}
	rows, err := c.q.OpenApplicationCounts(ctx, reviewerIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ReviewerID] = int(r.OpenCount)
	}
	return out, nil
}
