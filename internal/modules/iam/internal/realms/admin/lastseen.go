package admin

import (
	"context"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
)

// LastSeenThrottle: an admin's lastSeenAt is written at most once per window.
const LastSeenThrottle = 5 * time.Minute

// TouchLastSeenSQL is the only statement that writes AdminUser.lastSeenAt.
//
// It deliberately does NOT set "updatedAt" — the one documented exception to
// "every UPDATE sets updatedAt" (Go CLAUDE.md schema rule 8; ADR-0002 §3.5 as
// amended 2026-12-05). lastSeenAt is telemetry, not a change to the account,
// and updatedAt is the version every optimistic lock compares
// (identity.lockVersions → 409 CONCURRENT_MODIFICATION,
// identity.assertVersion → 409 ACCOUNT_CHANGED). Bumping it from a
// background write is what makes Express answer spurious 409s (8F plan §8 #1);
// this write can never cause one (TestLastSeenNeverCausesAVersionConflict).
const TouchLastSeenSQL = `UPDATE "AdminUser" SET "lastSeenAt" = $2
	WHERE "id" = $1 AND ("lastSeenAt" IS NULL OR "lastSeenAt" < $3)`

// TouchLastSeen records that an admin was seen at now, at most once per
// LastSeenThrottle, and reports whether it wrote. It is best-effort: callers
// ignore its error.
//
// The admin Resolver calls it when built WithLastSeen (IAM_ADMIN_LAST_SEEN),
// which stays off while Express writes lastSeenAt on every admin request: a
// second writer would break the one-writer rule (ADR-0004 §2). The 8F-2
// cutover turns it on and removes Express's write in one step.
func TouchLastSeen(ctx context.Context, db store.DB, id string, now time.Time) (bool, error) {
	now = now.UTC().Truncate(time.Millisecond)
	tag, err := db.Exec(ctx, TouchLastSeenSQL, id, now, now.Add(-LastSeenThrottle))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}
