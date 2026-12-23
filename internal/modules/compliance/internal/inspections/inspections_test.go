package inspections

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
)

func TestWhoReassignsAVisit(t *testing.T) {
	ann := pgtype.Text{String: "ann", Valid: true}
	inspector := ports.Admin{ID: "ben", Perms: admintest.PermissionSet(iam.PermMerchantsOutletsInspect)}
	boss := ports.Admin{ID: "sue", Perms: admintest.PermissionSet(iam.PermMerchantsOutletsInspect, iam.PermMerchantsInspectionsWaive)}
	for _, c := range []struct {
		name       string
		by         ports.Admin
		of         pgtype.Text
		to, reason string
		want       error
	}{
		{"nobody's", inspector, pgtype.Text{}, "ben", "", nil},
		{"one's own", inspector, pgtype.Text{String: "ben", Valid: true}, "cat", "", nil},
		{"another's date", inspector, ann, "ann", "", nil},
		{"another's, for oneself", inspector, ann, "ben", "She is on leave", errNotReassigner},
		{"another's, for a third", inspector, ann, "cat", "She is on leave", errNotReassigner},
		{"with the permission but no reason", boss, ann, "sue", "leave", errTakeReason},
		{"with both", boss, ann, "sue", "She is on leave", nil},
	} {
		if err := mayReassign(c.by, c.of, c.to, c.reason); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

func TestWhoCancelsAVisit(t *testing.T) {
	ann := pgtype.Text{String: "ann", Valid: true}
	inspector := func(id string, keys ...iam.PermissionKey) ports.Admin {
		return ports.Admin{ID: id, Perms: admintest.PermissionSet(append(keys, iam.PermMerchantsOutletsInspect)...)}
	}
	for _, c := range []struct {
		name   string
		by     ports.Admin
		of     pgtype.Text
		reason string
		want   error
	}{
		{"one's own", inspector("ann"), ann, "", nil},
		{"nobody's", inspector("ben"), pgtype.Text{}, "", nil},
		{"another's, by an inspector", inspector("ben"), ann, "The outlet has moved away", errNotCanceller},
		{"another's, with the permission but no reason", inspector("sue", iam.PermMerchantsInspectionsWaive), ann, "moved", errCancelReason},
		{"another's, with both", inspector("sue", iam.PermMerchantsInspectionsWaive), ann, "The outlet has moved away", nil},
	} {
		if err := mayCancel(c.by, c.of, c.reason); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}
