package state

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
)

const permManage = iam.PermMerchantsComplianceManage

// AdminNotice puts a notice in an admin's list, in the write's transaction.
func AdminNotice(ctx context.Context, tx *store.Tx, adminID, typ, title, msg string, meta map[string]any, now time.Time) error {
	m, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return tx.Q.InsertAdminNotification(ctx, sqlc.InsertAdminNotificationParams{AdminUserID: adminID, Type: sqlc.AdminNotificationType(typ), Title: title, Message: msg,
		Metadata: m, CreatedAt: store.TS(now)})
}
