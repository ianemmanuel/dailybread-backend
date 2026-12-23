package documents

import (
	"testing"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/ports"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/state"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/iamtest/admintest"
)

func TestWhoReadsDocuments(t *testing.T) {
	for _, c := range []struct {
		keys []iam.PermissionKey
		want bool
	}{
		{[]iam.PermissionKey{iam.PermMerchantsDocumentsView}, true},
		{[]iam.PermissionKey{iam.PermMerchantsDocumentsReview}, true},
		{[]iam.PermissionKey{iam.PermMerchantsApplicationsRead, iam.PermMerchantsApplicationsReview, iam.PermMerchantsApplicationsApprove, iam.PermMerchantsOutletApplicationsReview}, false},
		{nil, false},
	} {
		if got := reads(ports.Admin{Perms: admintest.PermissionSet(c.keys...)}); got != c.want {
			t.Errorf("%v reads documents: %v", c.keys, got)
		}
	}
	sum := "ab"
	d := &store.Document{ID: "1", Status: store.Pending, SHA256: &sum}
	if f := full(d, false); f.SHA256 != nil || f.ID != "1" {
		t.Error("the hash went to someone who may not read documents")
	}
	if full(d, true).SHA256 == nil {
		t.Error("a reader of documents is not given the hash")
	}
}

func TestActionStatusOfAMissingExpiry(t *testing.T) {
	date := time.Now()
	i := state.Item{Item: rules.Item{Requirement: rules.Requirement{Required: true, RequiresExpiry: true}, Standing: rules.ExpiryMissing}, Current: &store.Document{Status: "APPROVED"}}
	if s := actionStatus(i); s != "EXPIRY_MISSING" {
		t.Error(s)
	}
	i.Pending = &store.Document{Status: store.Pending}
	if s := actionStatus(i); s != "EXPIRY_MISSING" {
		t.Errorf("a replacement without the date either: %s", s)
	}
	i.Pending.ExpiryDate = &date
	if s := actionStatus(i); s != "PENDING_REVIEW" {
		t.Errorf("a complete replacement: %s", s)
	}
}
