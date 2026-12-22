// Package members is a merchant's team (architecture §2.4; merchant PLAN
// 1.5, A.4, G-3, I-5): listing members, inviting, resending and revoking
// invitations, accepting one, changing a member's role or outlet scope,
// removing a member and leaving.
//
// Only a MERCHANT_ADMIN manages members. The last ACTIVE MERCHANT_ADMIN can
// never be removed, demoted or leave. Every change locks the merchant row
// first, so concurrent changes serialise and the last-admin count is exact.
// Every change is audited and emits merchant.member.changed in its own
// transaction.
package members

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/mail"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/access"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/events"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	mailer "github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
)

// InvitationTTL is how long an invitation can be accepted.
const InvitationTTL = 7 * 24 * time.Hour

// EmailVerifier answers a merchant user's primary email and whether Clerk
// verified it (IAM's VerifiedMerchantEmail).
type EmailVerifier interface {
	VerifiedMerchantEmail(ctx context.Context, merchantUserID string) (email string, verified bool, err error)
}

// Handlers serve the team routes.
type Handlers struct {
	Store    *store.Store
	Mail     mailer.Sender
	Verifier EmailVerifier
	// AppURL is the merchant app's origin, for the invitation link.
	AppURL string
	Now    func() time.Time
}

func (h *Handlers) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Refusals.
var (
	errMemberNotFound     = httpx.NewError(http.StatusNotFound, "MEMBER_NOT_FOUND", "Member not found")
	errLastAdmin          = httpx.NewError(http.StatusConflict, "LAST_MERCHANT_ADMIN", "A merchant must keep at least one active MERCHANT_ADMIN.")
	errInvitedImmutable   = httpx.NewError(http.StatusConflict, "INVITATION_IMMUTABLE", "An invitation cannot be changed: revoke it and invite again.")
	errNotInvited         = httpx.NewError(http.StatusConflict, "MEMBER_NOT_INVITED", "This member has no open invitation.")
	errAlreadyInvited     = httpx.NewError(http.StatusConflict, "ALREADY_INVITED", "This email already has an open invitation to your merchant.")
	errInvitationNotFound = httpx.NewError(http.StatusNotFound, "INVITATION_NOT_FOUND", "Invitation not found")
	errInvitationUsed     = httpx.NewError(http.StatusGone, "INVITATION_NO_LONGER_VALID", "This invitation is no longer valid.")
	errInvitationExpired  = httpx.NewError(http.StatusGone, "INVITATION_EXPIRED", "This invitation has expired. Ask for a new one.")
	errEmailMismatch      = httpx.NewError(http.StatusForbidden, "INVITATION_EMAIL_MISMATCH", "This invitation was sent to a different email address.")
	errEmailUnverified    = httpx.NewError(http.StatusForbidden, "EMAIL_NOT_VERIFIED", "Verify your email address before accepting the invitation.")
	errAlreadyMember      = httpx.NewError(http.StatusConflict, "ALREADY_A_MEMBER", "You already belong to a merchant. Leave it before joining another.")
	errApplicationOpen    = httpx.NewError(http.StatusConflict, "APPLICATION_IN_PROGRESS", "You have a merchant application in progress, so you cannot join another merchant.")
	errMerchantGone       = httpx.NewError(http.StatusGone, "INVITATION_NO_LONGER_VALID", "This merchant can no longer accept members.")
	errUseLeave           = httpx.NewError(http.StatusConflict, "USE_LEAVE", "To remove yourself, leave the merchant.")
)

// ─── Views ──────────────────────────────────────────────────────────────────

type invitationView struct {
	ID        string     `json:"id"`
	ExpiresAt httpx.Time `json:"expiresAt"`
	Expired   bool       `json:"expired"`
}

// Member is a team member as the merchant app shows it.
type Member struct {
	ID             string          `json:"id"`
	MerchantUserID *string         `json:"merchantUserId"`
	Email          string          `json:"email"`
	Role           string          `json:"role"`
	Status         string          `json:"status"`
	OutletScope    string          `json:"outletScope"`
	OutletIDs      []string        `json:"outletIds"`
	JoinedAt       *httpx.Time     `json:"joinedAt"`
	Invitation     *invitationView `json:"invitation"`
	IsYou          bool            `json:"isYou"`
	CreatedAt      httpx.Time      `json:"createdAt"`
	UpdatedAt      httpx.Time      `json:"updatedAt"`
}

// List serves GET /api/merchant/v1/members.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) error {
	c := access.From(r)
	out, err := h.list(r.Context(), c.MerchantID, c.MerchantUserID)
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Members fetched", map[string]any{"members": out})
}

func (h *Handlers) list(ctx context.Context, merchantID, you string) ([]Member, error) {
	rows, err := h.Store.Q.ListMembers(ctx, merchantID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, m := range rows {
		ids = append(ids, m.ID)
	}
	links, err := h.Store.Q.MemberOutletIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	scopes := map[string][]string{}
	for _, l := range links {
		scopes[l.MemberId] = append(scopes[l.MemberId], l.OutletId)
	}
	now := h.now()
	out := make([]Member, 0, len(rows))
	for _, m := range rows {
		v := Member{ID: m.ID, Email: m.Email, Role: string(m.Role), Status: string(m.Status),
			OutletScope: string(m.OutletScope), OutletIDs: append([]string{}, scopes[m.ID]...),
			CreatedAt: httpx.Time(m.CreatedAt.Time), UpdatedAt: httpx.Time(m.UpdatedAt.Time)}
		if m.MerchantUserId.Valid {
			id := m.MerchantUserId.String
			v.MerchantUserID, v.IsYou = &id, id == you
		}
		if m.JoinedAt.Valid {
			t := httpx.Time(m.JoinedAt.Time)
			v.JoinedAt = &t
		}
		if m.InvitationId.Valid {
			v.Invitation = &invitationView{ID: m.InvitationId.String, ExpiresAt: httpx.Time(m.InvitationExpiresAt.Time),
				Expired: !m.InvitationExpiresAt.Time.After(now)}
		}
		out = append(out, v)
	}
	return out, nil
}

// ─── Invite ─────────────────────────────────────────────────────────────────

type scopeInput struct {
	Role        string   `json:"role"`
	OutletScope string   `json:"outletScope"`
	OutletIDs   []string `json:"outletIds"`
}

// normalise validates a role and scope: MERCHANT_ADMIN is always ALL; a
// RESTRICTED scope names at least one outlet, without duplicates.
func (s *scopeInput) normalise(fields *[]httpx.FieldError) {
	s.Role = strings.TrimSpace(s.Role)
	s.OutletScope = strings.ToUpper(strings.TrimSpace(s.OutletScope))
	if !access.ValidRole(s.Role) {
		*fields = append(*fields, httpx.FieldError{Field: "role", Message: "must be MERCHANT_ADMIN, OUTLET_MANAGER or STAFF"})
		return
	}
	if s.OutletScope == "" {
		s.OutletScope = "ALL"
	}
	if s.Role == string(access.MerchantAdmin) && s.OutletScope != "ALL" {
		*fields = append(*fields, httpx.FieldError{Field: "outletScope", Message: "a MERCHANT_ADMIN always covers every outlet"})
		return
	}
	switch s.OutletScope {
	case "ALL":
		s.OutletIDs = nil
	case "RESTRICTED":
		seen := map[string]bool{}
		ids := s.OutletIDs[:0:0]
		for _, id := range s.OutletIDs {
			if id = strings.TrimSpace(id); id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		s.OutletIDs = ids
		if len(ids) == 0 {
			*fields = append(*fields, httpx.FieldError{Field: "outletIds", Message: "name at least one outlet for a restricted scope"})
		}
	default:
		*fields = append(*fields, httpx.FieldError{Field: "outletScope", Message: "must be ALL or RESTRICTED"})
	}
}

type inviteRequest struct {
	Email string `json:"email"`
	scopeInput
}

func (q *inviteRequest) Validate() []httpx.FieldError {
	var f []httpx.FieldError
	q.Email = strings.ToLower(strings.TrimSpace(q.Email))
	if a, err := mail.ParseAddress(q.Email); err != nil || a.Address != q.Email {
		f = append(f, httpx.FieldError{Field: "email", Message: "must be an email address"})
	}
	q.normalise(&f)
	return f
}

// checkOutlets refuses outlets that are not the merchant's live outlets
// (another merchant's id reads exactly like a missing one: 404).
func checkOutlets(ctx context.Context, q *sqlc.Queries, merchantID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	found, err := q.OutletsOfMerchant(ctx, sqlc.OutletsOfMerchantParams{MerchantID: merchantID, Ids: ids})
	if err != nil {
		return err
	}
	if len(found) != len(ids) {
		return access.ErrOutletNotFound
	}
	return nil
}

// Invite serves POST /api/merchant/v1/members/invitations: an INVITED member
// and its invitation, and the email.
func (h *Handlers) Invite(w http.ResponseWriter, r *http.Request) error {
	var in inviteRequest
	if err := httpx.DecodeValid(w, r, &in); err != nil {
		return err
	}
	c := access.From(r)
	ctx := r.Context()
	now := h.now()
	token, hash := newToken()
	var memberID string
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.LockMerchantForMembers(ctx, c.MerchantID); err != nil {
			return err
		}
		if err := checkOutlets(ctx, tx.Q, c.MerchantID, in.OutletIDs); err != nil {
			return err
		}
		var err error
		memberID, err = tx.Q.InsertInvitedMember(ctx, sqlc.InsertInvitedMemberParams{MerchantID: c.MerchantID,
			Role: sqlc.MerchantRole(in.Role), OutletScope: sqlc.OutletScopeType(in.OutletScope), Now: store.TS(now)})
		if err != nil {
			return err
		}
		if len(in.OutletIDs) > 0 {
			if err := tx.Q.AddMemberOutlets(ctx, sqlc.AddMemberOutletsParams{MemberID: memberID, MerchantID: c.MerchantID,
				OutletIds: in.OutletIDs, Now: store.TS(now)}); err != nil {
				return err
			}
		}
		invID, err := issue(ctx, tx, c, memberID, in.Email, in.scopeInput, hash, now)
		if err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "merchant_member.invited", "MerchantMember", memberID,
			map[string]any{"after": map[string]any{"email": in.Email, "role": in.Role, "outletScope": in.OutletScope,
				"outletIds": in.OutletIDs, "status": "INVITED"}},
			map[string]any{"merchantId": c.MerchantID, "invitationId": invID}, now); err != nil {
			return err
		}
		return tx.Enqueue(ctx, events.TopicMemberChanged, memberID,
			events.MemberChanged{MemberID: memberID, MerchantID: c.MerchantID, Action: "invited"})
	})
	if isUnique(err, "MerchantInvitation_merchantId_email_pending_key") {
		return errAlreadyInvited
	}
	if err != nil {
		return err
	}
	url := h.sendInvitation(ctx, c.MerchantID, in.Email, in.Role, token)
	return h.respondMember(w, r, http.StatusCreated, "Invitation sent", memberID, url)
}

// issue records an invitation for the member (I-5: what was offered, the
// token's hash, the expiry and the inviter).
func issue(ctx context.Context, tx *store.Tx, c access.Caller, memberID, email string, s scopeInput, hash string, now time.Time) (string, error) {
	invID, err := tx.Q.InsertInvitation(ctx, sqlc.InsertInvitationParams{MerchantID: c.MerchantID, MemberID: memberID,
		Email: email, Role: sqlc.MerchantRole(s.Role), OutletScope: sqlc.OutletScopeType(s.OutletScope),
		TokenHash: hash, ExpiresAt: store.TS(now.Add(InvitationTTL)), InvitedBy: c.MerchantUserID, Now: store.TS(now)})
	if err != nil {
		return "", err
	}
	if len(s.OutletIDs) > 0 {
		if err := tx.Q.AddInvitationOutlets(ctx, sqlc.AddInvitationOutletsParams{InvitationID: invID,
			MerchantID: c.MerchantID, OutletIds: s.OutletIDs}); err != nil {
			return "", err
		}
	}
	return invID, nil
}

// Resend serves POST /api/merchant/v1/members/{memberId}/invitation/resend:
// the open invitation is revoked and an identical one issued with a new
// token and expiry (an invitation is immutable).
func (h *Handlers) Resend(w http.ResponseWriter, r *http.Request) error {
	c := access.From(r)
	ctx := r.Context()
	memberID := r.PathValue("memberId")
	now := h.now()
	token, hash := newToken()
	var email, role string
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.LockMerchantForMembers(ctx, c.MerchantID); err != nil {
			return err
		}
		m, err := tx.Q.MemberForUpdate(ctx, sqlc.MemberForUpdateParams{ID: memberID, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.Status == sqlc.MerchantMemberStatusREMOVED) {
			return errMemberNotFound
		}
		if err != nil {
			return err
		}
		inv, err := tx.Q.PendingInvitationOfMember(ctx, memberID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotInvited
		}
		if err != nil {
			return err
		}
		outlets, err := tx.Q.InvitationOutletIDs(ctx, inv.ID)
		if err != nil {
			return err
		}
		if err := store.Stale(tx.Q.RevokeInvitation(ctx, sqlc.RevokeInvitationParams{ID: inv.ID, Now: store.TS(now),
			RevokedBy: store.Text(c.MerchantUserID)})); err != nil {
			return err
		}
		email, role = inv.Email, string(inv.Role)
		newID, err := issue(ctx, tx, c, memberID, inv.Email,
			scopeInput{Role: role, OutletScope: string(inv.OutletScope), OutletIDs: outlets}, hash, now)
		if err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "merchant_member.invitation_resent", "MerchantMember", memberID,
			nil, map[string]any{"merchantId": c.MerchantID, "revokedInvitationId": inv.ID, "invitationId": newID}, now); err != nil {
			return err
		}
		return tx.Enqueue(ctx, events.TopicMemberChanged, memberID,
			events.MemberChanged{MemberID: memberID, MerchantID: c.MerchantID, Action: "invitation_resent"})
	})
	if err != nil {
		return err
	}
	url := h.sendInvitation(ctx, c.MerchantID, email, role, token)
	return h.respondMember(w, r, http.StatusOK, "Invitation resent", memberID, url)
}

// Revoke serves DELETE /api/merchant/v1/members/{memberId}/invitation: the
// invitation is revoked and the INVITED member removed.
func (h *Handlers) Revoke(w http.ResponseWriter, r *http.Request) error {
	c := access.From(r)
	ctx := r.Context()
	memberID := r.PathValue("memberId")
	now := h.now()
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.LockMerchantForMembers(ctx, c.MerchantID); err != nil {
			return err
		}
		m, err := tx.Q.MemberForUpdate(ctx, sqlc.MemberForUpdateParams{ID: memberID, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.Status == sqlc.MerchantMemberStatusREMOVED) {
			return errMemberNotFound
		}
		if err != nil {
			return err
		}
		if m.Status != sqlc.MerchantMemberStatusINVITED {
			return errNotInvited
		}
		inv, err := tx.Q.PendingInvitationOfMember(ctx, memberID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			if err := store.Stale(tx.Q.RevokeInvitation(ctx, sqlc.RevokeInvitationParams{ID: inv.ID, Now: store.TS(now),
				RevokedBy: store.Text(c.MerchantUserID)})); err != nil {
				return err
			}
		}
		if err := store.Stale(tx.Q.RemoveMember(ctx, sqlc.RemoveMemberParams{ID: memberID, MerchantID: c.MerchantID,
			Now: store.TS(now), RemovedBy: store.Text(c.MerchantUserID)})); err != nil {
			return err
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), "merchant_member.invitation_revoked", "MerchantMember", memberID,
			map[string]any{"before": map[string]any{"status": "INVITED"}, "after": map[string]any{"status": "REMOVED"}},
			map[string]any{"merchantId": c.MerchantID, "invitationId": inv.ID}, now); err != nil {
			return err
		}
		return tx.Enqueue(ctx, events.TopicMemberChanged, memberID,
			events.MemberChanged{MemberID: memberID, MerchantID: c.MerchantID, Action: "invitation_revoked"})
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Invitation revoked", map[string]any{"memberId": memberID})
}

// ─── Change, remove, leave ──────────────────────────────────────────────────

type changeRequest struct{ scopeInput }

func (q *changeRequest) Validate() []httpx.FieldError {
	var f []httpx.FieldError
	q.normalise(&f)
	return f
}

// Change serves PATCH /api/merchant/v1/members/{memberId}: a new role and
// outlet scope for an ACTIVE member (both given; a MERCHANT_ADMIN is ALL).
func (h *Handlers) Change(w http.ResponseWriter, r *http.Request) error {
	var in changeRequest
	if err := httpx.DecodeValid(w, r, &in); err != nil {
		return err
	}
	c := access.From(r)
	ctx := r.Context()
	memberID := r.PathValue("memberId")
	now := h.now()
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.LockMerchantForMembers(ctx, c.MerchantID); err != nil {
			return err
		}
		m, err := tx.Q.MemberForUpdate(ctx, sqlc.MemberForUpdateParams{ID: memberID, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.Status == sqlc.MerchantMemberStatusREMOVED) {
			return errMemberNotFound
		}
		if err != nil {
			return err
		}
		if m.Status == sqlc.MerchantMemberStatusINVITED {
			return errInvitedImmutable
		}
		before, err := tx.Q.MemberOutletIDs(ctx, []string{memberID})
		if err != nil {
			return err
		}
		var beforeIDs []string
		for _, l := range before {
			beforeIDs = append(beforeIDs, l.OutletId)
		}
		roleChanged := string(m.Role) != in.Role
		scopeChanged := string(m.OutletScope) != in.OutletScope || !slices.Equal(beforeIDs, in.OutletIDs)
		if !roleChanged && !scopeChanged {
			return nil
		}
		if m.Role == sqlc.MerchantRoleMERCHANTADMIN && in.Role != string(access.MerchantAdmin) {
			if err := requireAnotherAdmin(ctx, tx, c.MerchantID); err != nil {
				return err
			}
		}
		if err := checkOutlets(ctx, tx.Q, c.MerchantID, in.OutletIDs); err != nil {
			return err
		}
		if err := store.Stale(tx.Q.SetMemberRoleScope(ctx, sqlc.SetMemberRoleScopeParams{ID: memberID, MerchantID: c.MerchantID,
			Role: sqlc.MerchantRole(in.Role), OutletScope: sqlc.OutletScopeType(in.OutletScope), Now: store.TS(now)})); err != nil {
			return err
		}
		if err := tx.Q.ClearMemberOutlets(ctx, memberID); err != nil {
			return err
		}
		if len(in.OutletIDs) > 0 {
			if err := tx.Q.AddMemberOutlets(ctx, sqlc.AddMemberOutletsParams{MemberID: memberID, MerchantID: c.MerchantID,
				OutletIds: in.OutletIDs, Now: store.TS(now)}); err != nil {
				return err
			}
		}
		action := "merchant_member.scope_changed"
		if roleChanged {
			action = "merchant_member.role_changed"
		}
		if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), action, "MerchantMember", memberID,
			map[string]any{
				"before": map[string]any{"role": m.Role, "outletScope": m.OutletScope, "outletIds": nonNil(beforeIDs)},
				"after":  map[string]any{"role": in.Role, "outletScope": in.OutletScope, "outletIds": nonNil(in.OutletIDs)},
			}, map[string]any{"merchantId": c.MerchantID}, now); err != nil {
			return err
		}
		return tx.Enqueue(ctx, events.TopicMemberChanged, memberID,
			events.MemberChanged{MemberID: memberID, MerchantID: c.MerchantID, Action: strings.TrimPrefix(action, "merchant_member.")})
	})
	if err != nil {
		return err
	}
	return h.respondMember(w, r, http.StatusOK, "Member updated", memberID, "")
}

// Remove serves DELETE /api/merchant/v1/members/{memberId}: an ACTIVE member
// is removed (a MERCHANT_ADMIN only while another remains). Removing an
// INVITED member is revoking its invitation; removing yourself is leaving.
func (h *Handlers) Remove(w http.ResponseWriter, r *http.Request) error {
	c := access.From(r)
	ctx := r.Context()
	memberID := r.PathValue("memberId")
	now := h.now()
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.LockMerchantForMembers(ctx, c.MerchantID); err != nil {
			return err
		}
		m, err := tx.Q.MemberForUpdate(ctx, sqlc.MemberForUpdateParams{ID: memberID, MerchantID: c.MerchantID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.Status == sqlc.MerchantMemberStatusREMOVED) {
			return errMemberNotFound
		}
		if err != nil {
			return err
		}
		if m.Status == sqlc.MerchantMemberStatusINVITED {
			return errInvitedImmutable
		}
		if m.MerchantUserId.String == c.MerchantUserID {
			return errUseLeave
		}
		return h.remove(ctx, tx, c, m.ID, m.Role, "merchant_member.removed", "removed", now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Member removed", map[string]any{"memberId": memberID})
}

// Leave serves POST /api/merchant/v1/members/leave: the caller leaves its
// merchant (allowed in any merchant state; never the last MERCHANT_ADMIN).
func (h *Handlers) Leave(w http.ResponseWriter, r *http.Request) error {
	c := access.From(r)
	ctx := r.Context()
	now := h.now()
	var memberID string
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Q.LockMerchantForMembers(ctx, c.MerchantID); err != nil {
			return err
		}
		m, err := tx.Q.MemberOfUser(ctx, sqlc.MemberOfUserParams{MerchantID: c.MerchantID, MerchantUserID: store.Text(c.MerchantUserID)})
		if errors.Is(err, pgx.ErrNoRows) {
			return errMemberNotFound
		}
		if err != nil {
			return err
		}
		memberID = m.ID
		return h.remove(ctx, tx, c, m.ID, m.Role, "merchant_member.left", "left", now)
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "You left the merchant", map[string]any{"memberId": memberID})
}

func (h *Handlers) remove(ctx context.Context, tx *store.Tx, c access.Caller, memberID string, role sqlc.MerchantRole,
	action, event string, now time.Time) error {
	if role == sqlc.MerchantRoleMERCHANTADMIN {
		if err := requireAnotherAdmin(ctx, tx, c.MerchantID); err != nil {
			return err
		}
	}
	if err := store.Stale(tx.Q.RemoveMember(ctx, sqlc.RemoveMemberParams{ID: memberID, MerchantID: c.MerchantID,
		Now: store.TS(now), RemovedBy: store.Text(c.MerchantUserID)})); err != nil {
		return err
	}
	if err := tx.Audit(ctx, store.MerchantUser(c.MerchantUserID), action, "MerchantMember", memberID,
		map[string]any{"before": map[string]any{"status": "ACTIVE", "role": role}, "after": map[string]any{"status": "REMOVED"}},
		map[string]any{"merchantId": c.MerchantID}, now); err != nil {
		return err
	}
	return tx.Enqueue(ctx, events.TopicMemberChanged, memberID,
		events.MemberChanged{MemberID: memberID, MerchantID: c.MerchantID, Action: event})
}

// requireAnotherAdmin refuses a change that would leave the merchant with
// no ACTIVE MERCHANT_ADMIN. The caller holds the merchant row lock.
func requireAnotherAdmin(ctx context.Context, tx *store.Tx, merchantID string) error {
	n, err := tx.Q.CountActiveAdmins(ctx, merchantID)
	if err != nil {
		return err
	}
	if n <= 1 {
		return errLastAdmin
	}
	return nil
}

// ─── Accept ─────────────────────────────────────────────────────────────────

type tokenRequest struct {
	Token string `json:"token"`
}

func (q *tokenRequest) Validate() []httpx.FieldError {
	q.Token = strings.TrimSpace(q.Token)
	if len(q.Token) < 20 || len(q.Token) > 200 {
		return []httpx.FieldError{{Field: "token", Message: "is not an invitation token"}}
	}
	return nil
}

// Preview serves POST /api/merchant/v1/invitations/preview: what the
// invitation offers, for the acceptance page. Never reveals more than the
// holder of the token already knows.
func (h *Handlers) Preview(w http.ResponseWriter, r *http.Request) error {
	var in tokenRequest
	if err := httpx.DecodeValid(w, r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	var out map[string]any
	err := h.Store.Write(ctx, func(tx *store.Tx) error {
		inv, err := tx.Q.InvitationByTokenHash(ctx, hashToken(in.Token))
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvitationNotFound
		}
		if err != nil {
			return err
		}
		state := string(inv.Status)
		if inv.Status == sqlc.MerchantInvitationStatusPENDING && !inv.ExpiresAt.Time.After(h.now()) {
			state = "EXPIRED"
		}
		out = map[string]any{"merchantName": inv.MerchantName, "email": inv.Email, "role": inv.Role,
			"outletScope": inv.OutletScope, "expiresAt": httpx.Time(inv.ExpiresAt.Time), "status": state}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Invitation fetched", out)
}

// Accept serves POST /api/merchant/v1/invitations/accept: a signed-in login
// whose verified email is the invitation's, with no ACTIVE membership and
// no application in progress, becomes an ACTIVE member (one transaction).
func (h *Handlers) Accept(w http.ResponseWriter, r *http.Request) error {
	var in tokenRequest
	if err := httpx.DecodeValid(w, r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	user, err := merchantUserID(r)
	if err != nil {
		return err
	}
	email, verified, err := h.Verifier.VerifiedMerchantEmail(ctx, user)
	if err != nil {
		return err
	}
	now := h.now()
	var memberID, merchantID string
	err = h.Store.Write(ctx, func(tx *store.Tx) error {
		inv, err := tx.Q.InvitationByTokenHash(ctx, hashToken(in.Token))
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvitationNotFound
		}
		if err != nil {
			return err
		}
		switch {
		case inv.Status != sqlc.MerchantInvitationStatusPENDING:
			return errInvitationUsed
		case !inv.ExpiresAt.Time.After(now):
			return errInvitationExpired
		case inv.MerchantStatus == "BANNED":
			return errMerchantGone
		case !strings.EqualFold(strings.TrimSpace(email), inv.Email):
			return errEmailMismatch
		case !verified:
			return errEmailUnverified
		}
		if active, err := tx.Q.HasActiveMembership(ctx, store.Text(user)); err != nil {
			return err
		} else if active {
			return errAlreadyMember
		}
		if open, err := tx.Q.HasOpenApplication(ctx, store.Text(user)); err != nil {
			return err
		} else if open {
			return errApplicationOpen
		}
		if _, err := tx.Q.LockMerchantForMembers(ctx, inv.MerchantId); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errMerchantGone
			}
			return err
		}
		if err := store.Stale(tx.Q.ActivateMember(ctx, sqlc.ActivateMemberParams{ID: inv.MemberId,
			MerchantUserID: store.Text(user), Now: store.TS(now)})); err != nil {
			if errors.Is(err, store.ErrStale) {
				return errInvitationUsed
			}
			return err
		}
		if err := store.Stale(tx.Q.AcceptInvitation(ctx, sqlc.AcceptInvitationParams{ID: inv.ID,
			MerchantUserID: store.Text(user), Now: store.TS(now)})); err != nil {
			return err
		}
		memberID, merchantID = inv.MemberId, inv.MerchantId
		if err := tx.Audit(ctx, store.MerchantUser(user), "merchant_member.joined", "MerchantMember", inv.MemberId,
			map[string]any{"before": map[string]any{"status": "INVITED"},
				"after": map[string]any{"status": "ACTIVE", "merchantUserId": user, "role": inv.Role, "outletScope": inv.OutletScope}},
			map[string]any{"merchantId": inv.MerchantId, "invitationId": inv.ID}, now); err != nil {
			return err
		}
		return tx.Enqueue(ctx, events.TopicMemberChanged, inv.MemberId,
			events.MemberChanged{MemberID: inv.MemberId, MerchantID: inv.MerchantId, Action: "joined"})
	})
	if isUnique(err, "MerchantMember_merchantUserId_active_key") || isUnique(err, "MerchantMember_merchantId_merchantUserId_key") {
		return errAlreadyMember
	}
	if err != nil {
		return err
	}
	return httpx.Success(w, http.StatusOK, "Invitation accepted", map[string]any{"memberId": memberID, "merchantId": merchantID})
}

// ─── Helpers ────────────────────────────────────────────────────────────────

func (h *Handlers) respondMember(w http.ResponseWriter, r *http.Request, status int, msg, memberID, inviteURL string) error {
	c := access.From(r)
	all, err := h.list(r.Context(), c.MerchantID, c.MerchantUserID)
	if err != nil {
		return err
	}
	for _, m := range all {
		if m.ID == memberID {
			body := map[string]any{"member": m}
			if inviteURL != "" {
				// The link may be shared by hand: only the invited, verified
				// email can accept it.
				body["inviteUrl"] = inviteURL
			}
			return httpx.Success(w, status, msg, body)
		}
	}
	return errMemberNotFound
}

// sendInvitation emails the link; a failed send is logged and the
// invitation stands (it can be resent, or the link shared).
func (h *Handlers) sendInvitation(ctx context.Context, merchantID, email, role, token string) string {
	url := h.AppURL + "/invitations/accept?token=" + token
	name, err := h.Store.Q.MerchantDisplayName(ctx, merchantID)
	if err != nil {
		name = "a merchant"
	}
	if h.Mail != nil {
		subject := fmt.Sprintf("You're invited to join %s on DailyBread", name)
		text := fmt.Sprintf("You have been invited to join %s on DailyBread as %s.\n\nAccept the invitation: %s\n\nThe link expires in 7 days.",
			name, roleLabel(role), url)
		body := fmt.Sprintf(`<p>You have been invited to join <strong>%s</strong> on DailyBread as %s.</p><p><a href="%s">Accept the invitation</a></p><p>The link expires in 7 days.</p>`,
			html.EscapeString(name), html.EscapeString(roleLabel(role)), html.EscapeString(url))
		_, _ = h.Mail.Send(context.WithoutCancel(ctx), mailer.Message{To: email, Subject: subject, HTML: body, Text: text})
	}
	return url
}

func roleLabel(role string) string {
	switch role {
	case string(access.MerchantAdmin):
		return "a merchant admin"
	case string(access.OutletManager):
		return "an outlet manager"
	default:
		return "staff"
	}
}

// newToken is a 256-bit random token and its SHA-256 (only the hash is stored).
func newToken() (token, hash string) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func isUnique(err error, constraint string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == constraint
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// merchantUserID is the signed-in merchant principal (the accept routes
// need no merchant: the invitee has none yet).
func merchantUserID(r *http.Request) (string, error) {
	a, ok := iam.ActorFrom(r.Context())
	if !ok || a.ID == "" {
		return "", iam.ErrMissingMerchantContext
	}
	return a.ID, nil
}
