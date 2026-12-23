package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
)

// Merchant Management and Compliance need each other and import neither: each
// declares what it asks, and these adapters answer it with the other.

// merchantNav is the ERP's merchant dots: two from Merchant Management, and
// Compliance's.
type merchantNav struct {
	*merchant.Module
	c *compliance.Module
}

func (n merchantNav) HasOpenComplianceIssues(ctx context.Context, countryIDs []string) (bool, error) {
	return n.c.HasOpenComplianceIssues(ctx, countryIDs)
}

var (
	_ iam.MerchantNavFlags          = merchantNav{}
	_ merchant.ApplicationDocuments = applicationDocuments{}
	_ compliance.Applications       = complianceApplications{}
	_ compliance.Merchants          = complianceMerchants{}
	_ compliance.Suspensions        = complianceSuspensions{}
)

// ─── Merchant asks Compliance ────────────────────────────────────────────────

func toCompliance(a merchant.Application) compliance.Application {
	return compliance.Application{Kind: compliance.Kind(a.Kind), ID: a.ID, Name: a.Name, Status: a.Status, MerchantID: a.MerchantID, OutletID: a.OutletID,
		Facts:     compliance.Facts{CountryID: a.CountryID, CityID: a.CityID, MerchantTypeID: a.MerchantTypeID, OperatingFormatID: a.FormatID},
		Submitted: a.Submitted, SubmissionID: a.SubmissionID}
}

// applicationDocuments answers merchant.ApplicationDocuments from Compliance.
type applicationDocuments struct{ c *compliance.Module }

func text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func instant(t *time.Time) *httpx.Time {
	if t == nil {
		return nil
	}
	v := httpx.Time(*t)
	return &v
}

func toRequirements(rs []compliance.ApplicationRequirement) []merchant.ApplicationRequirement {
	out := make([]merchant.ApplicationRequirement, len(rs))
	for i, r := range rs {
		out[i] = merchant.ApplicationRequirement{DocumentTypeID: r.DocumentTypeID, Name: r.Name, Description: text(r.Description), Instructions: text(r.Instructions),
			RequiresExpiry: r.RequiresExpiry, Required: r.Required, LegallyMandatory: r.LegallyMandatory, Overridable: r.Overridable(), Standing: r.Standing}
		if d := r.Document; d != nil {
			out[i].Uploaded = true
			out[i].Document = &merchant.ApplicationDocument{ID: d.ID, DocumentTypeID: d.TypeID, DocumentNumber: d.Number, DocumentName: d.Name, FileSize: d.Size,
				MimeType: d.MimeType, Status: d.Status, IssueDate: instant(d.IssueDate), ExpiryDate: instant(d.ExpiryDate), CreatedAt: httpx.Time(d.UploadedAt),
				ReviewedAt: instant(d.ReviewedAt), RejectionReason: d.RejectionReason, RevisionNotes: d.Notes, Version: d.Version, ContentSHA256: d.SHA256}
		}
	}
	return out
}

// For implements merchant.ApplicationDocuments.
func (d applicationDocuments) For(ctx context.Context, db merchant.DB, a merchant.Application, now time.Time) ([]merchant.ApplicationRequirement, error) {
	rs, err := d.c.ApplicationRequirements(ctx, db, toCompliance(a), now)
	return toRequirements(rs), err
}

// Freeze implements merchant.ApplicationDocuments.
func (d applicationDocuments) Freeze(ctx context.Context, tx merchant.Tx, a merchant.Application, merchantUserID string, now time.Time) (string, []merchant.ApplicationRequirement, error) {
	set, rs, err := d.c.FreezeRequirements(ctx, tx, toCompliance(a), merchantUserID, now)
	return set, toRequirements(rs), err
}

// Attach implements merchant.ApplicationDocuments.
func (d applicationDocuments) Attach(ctx context.Context, tx merchant.Tx, a merchant.Application, ownerID, adminID string, now time.Time) error {
	return d.c.ApplicationApproved(ctx, tx, toCompliance(a), ownerID, adminID, now)
}

// DiscardDraft implements merchant.ApplicationDocuments.
func (d applicationDocuments) DiscardDraft(ctx context.Context, db merchant.DB, applicationID string) ([]string, error) {
	return d.c.DiscardDraftDocuments(ctx, db, applicationID)
}

// TypeInCountry implements merchant.ApplicationDocuments.
func (d applicationDocuments) TypeInCountry(ctx context.Context, db merchant.DB, documentTypeID, countryID string) (bool, error) {
	return d.c.DocumentTypeInCountry(ctx, db, documentTypeID, countryID)
}

// TypeNames implements merchant.ApplicationDocuments.
func (d applicationDocuments) TypeNames(ctx context.Context, db merchant.DB, ids []string) (map[string]string, error) {
	return d.c.DocumentTypeNames(ctx, db, ids)
}

// Counts implements merchant.ApplicationDocuments.
func (d applicationDocuments) Counts(ctx context.Context, db merchant.DB, applicationIDs []string) (map[string]int, error) {
	return d.c.ApplicationDocumentCounts(ctx, db, applicationIDs)
}

// ─── Compliance asks Merchant ────────────────────────────────────────────────

type complianceApplications struct{ m *merchant.Module }

func (c complianceApplications) Applicant(ctx context.Context, db compliance.DB, merchantUserID string, lock bool) (compliance.Application, error) {
	a, err := c.m.ApplicationOf(ctx, db, merchantUserID, lock)
	return toCompliance(a), err
}

func (c complianceApplications) OutletApplication(ctx context.Context, db compliance.DB, merchantID, id string, lock bool) (compliance.Application, error) {
	a, err := c.m.OutletApplicationOf(ctx, db, merchantID, id, lock)
	return toCompliance(a), err
}

func (c complianceApplications) Reviewing(ctx context.Context, tx compliance.Tx, admin *iam.Actor, kind compliance.Kind, id string) (compliance.Application, error) {
	a, err := c.m.ReviewingApplication(ctx, tx, admin, string(kind), id)
	return toCompliance(a), err
}

func (c complianceApplications) Visible(ctx context.Context, db compliance.DB, admin *iam.Actor, kind compliance.Kind, id string, lock bool) (compliance.Application, error) {
	a, err := c.m.VisibleApplication(ctx, db, admin, string(kind), id, lock)
	return toCompliance(a), err
}

func (c complianceApplications) Open(ctx context.Context, db compliance.DB, kind compliance.Kind, afterID string, limit int) ([]compliance.Application, error) {
	as, err := c.m.OpenApplications(ctx, db, string(kind), afterID, limit)
	out := make([]compliance.Application, len(as))
	for i, a := range as {
		out[i] = toCompliance(a)
	}
	return out, err
}

type complianceMerchants struct{ m *merchant.Module }

func (c complianceMerchants) OutletApproval(ctx context.Context, db compliance.DB, outletID string) (string, time.Time, error) {
	return c.m.OutletApproval(ctx, db, outletID)
}

func (c complianceMerchants) CountReached(ctx context.Context, db compliance.DB, kind compliance.Kind, f compliance.Facts) (merchants, outlets int, err error) {
	return c.m.CountReached(ctx, db, merchant.Application{Kind: string(kind), CountryID: f.CountryID, CityID: f.CityID, MerchantTypeID: f.MerchantTypeID, FormatID: f.OperatingFormatID})
}

type complianceSuspensions struct{ m *merchant.Module }

func (c complianceSuspensions) Apply(ctx context.Context, tx compliance.Tx, kind compliance.Kind, id, reason string, by compliance.Actor, now time.Time) (bool, error) {
	return c.m.ApplyComplianceSuspension(ctx, tx, string(kind), id, reason, merchant.Actor(by), now)
}

func (c complianceSuspensions) Lift(ctx context.Context, tx compliance.Tx, kind compliance.Kind, id, reason string, by compliance.Actor, now time.Time) (bool, error) {
	return c.m.LiftComplianceSuspension(ctx, tx, string(kind), id, reason, merchant.Actor(by), now)
}

// BackfillCompliance runs Compliance's one-off backfill with the modules wired
// as the server wires them (cmd/compliancebackfill).
func BackfillCompliance(ctx context.Context, cfg config.Config, log *slog.Logger) (compliance.BackfillReport, error) {
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return compliance.BackfillReport{}, err
	}
	defer pool.Close()
	return newModules(Deps{Config: cfg, Log: log, DB: pool}).compliance.Backfill(ctx, log)
}
