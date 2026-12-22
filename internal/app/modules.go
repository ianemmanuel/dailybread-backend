package app

import (
	"context"
	"fmt"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/platform/objectstore"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/meals"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
)

// modules holds every module the process builds, wired to each other.
type modules struct {
	iam        *iam.Module
	merchant   *merchant.Module
	meals      *meals.Module
	geography  *geography.Module
	customer   *customer.Module
	compliance *compliance.Module
	// finance holds only a TEMPORARY read-only readiness copy (Go ADR-0003
	// decision 10), removed when Finance moves to Go.
	finance *finance.Module
	// outbox delivers the modules' side effects on other systems after their
	// commit (platform/outbox); App.Run runs its worker.
	outbox *outbox.Outbox
	// internal authenticates the /internal/v1 group (INTERNAL_API_SECRET).
	internal auth.SharedSecret
}

// newModules builds the modules. It touches no database (connections are
// used lazily), so the route tests can call it with zero Deps.
func newModules(d Deps) modules {
	ob := outbox.New(d.DB, d.Log)
	m := modules{
		internal: auth.SharedSecret{Secret: d.Config.InternalAPISecret},
		outbox:   ob,
		merchant: merchant.New(d.DB, merchant.Deps{
			Outbox: ob,
			Mail: &mail.SMTP{Config: mail.Config{Host: d.Config.SMTP.Host, Port: d.Config.SMTP.Port,
				User: d.Config.SMTP.User, Pass: d.Config.SMTP.Pass, From: d.Config.SMTP.From}},
			MerchantAppURL: d.Config.MerchantAppURL,
		}),
		meals:      meals.New(d.DB),
		compliance: compliance.New(d.DB, compliance.Deps{Outbox: ob}),
		finance: finance.New(d.DB, finance.Environment{
			Production:   d.Config.IsProduction(),
			SecretNames:  d.Config.FinanceProviderSecretNames,
			SecretPrefix: config.FinanceProviderSecretPrefix,
		}),
	}
	m.geography = geography.New(d.DB, geography.Deps{
		Merchants: m.merchant, DocumentTypes: m.compliance, Finance: m.finance, Outbox: m.outbox,
		MerchantCountries: m.merchant, OutletLocations: m.merchant,
		CityOutlets: m.merchant, CityDocumentTypes: m.compliance,
		OSMUserAgent: d.Config.OSMUserAgent,
	})
	m.customer = customer.New(d.DB, m.geography)
	// IAM declares what it needs (TenantResolver, the session contributors);
	// the owning modules answer it.
	m.iam = iam.New(d.Config.Clerk, iam.Deps{
		Directory:   iam.NewPostgresDirectory(d.DB),
		DB:          d.DB,
		ClerkAPIURL: iam.ClerkBackendURL(d.Config.ClerkAPIURL),
		// The admin lifecycle writes (8F-2c) send Clerk invitations.
		AdminInviteRedirectURL: d.Config.ClerkAdminInviteRedirectURL,
		Tenants:                m.merchant,
		Caseload:               m.merchant,
		// Off until the 8F-2 cutover (Express writes lastSeenAt until then).
		AdminLastSeen: d.Config.AdminLastSeen,
		Outbox:        m.outbox,
		Log:           d.Log,
		Sessions: iam.SessionContributors{
			MerchantNav: m.merchant,
			MealNav:     m.meals,
			Markets:     m.geography,
			Merchant:    m.merchant,
			Customer:    m.customer,
		},
	})
	// IAM answers the verified email an invitation is accepted with.
	m.merchant.UseEmailVerifier(m.iam)
	// Geography answers what an outlet's point permits (manual activation).
	m.merchant.UseGeography(outletGeography{m.geography})
	m.merchant.UseRegistrationGeography(outletGeography{m.geography})
	// Compliance owns outlet clearance; Merchant reads it live and asks for it to be decided.
	m.merchant.UseClearance(outletClearance{m.compliance})
	// Applications: IAM answers who may review, Geography which countries take
	// merchants, Compliance which documents an application needs.
	m.merchant.UseReviewAdmins(m.iam)
	m.merchant.UseOnboarding(m.geography)
	m.merchant.UseApplicationDocuments(applicationDocuments{m.compliance})
	// The platform's private bucket serves the profile's images; disabled
	// (R2_* unset) it answers 503 STORAGE_NOT_CONFIGURED on upload only.
	if o := d.Config.ObjectStore; o.Enabled {
		m.merchant.UseObjectStore(objectstore.New(objectstore.Config{Endpoint: o.Endpoint, AccessKeyID: o.AccessKeyID,
			SecretAccessKey: o.SecretAccessKey, Bucket: o.Bucket, UploadExpiry: o.UploadExpiry, ViewExpiry: o.ViewExpiry}))
	}
	return m
}

// outletGeography answers merchant.OutletGeography from Geography's point
// policy: whether ordering is effective at the point, and Geography's
// reasons when it is not.
type outletGeography struct{ g *geography.Module }

func (o outletGeography) OrderingAt(ctx context.Context, lat, lng float64, at time.Time) (bool, []string, error) {
	rs, err := o.g.PointPolicy(ctx, []geography.EvalPoint{{Latitude: lat, Longitude: lng}}, at)
	if err != nil {
		return false, nil, err
	}
	if len(rs) != 1 {
		return false, nil, fmt.Errorf("point policy: %d results for 1 point", len(rs))
	}
	st := rs[0].Capabilities[geography.CapabilityOrdering]
	reasons := make([]string, len(st.Reasons))
	for i, r := range st.Reasons {
		reasons[i] = string(r)
	}
	return st.Effective, reasons, nil
}

// RegistrationAt answers merchant.RegistrationGeography from Geography's
// registration eligibility (§5.1).
func (o outletGeography) RegistrationAt(ctx context.Context, countryID string, lat, lng float64, at time.Time) (bool, []string, error) {
	res, err := o.g.RegistrationEligibility(ctx, countryID, geography.EvalPoint{Latitude: lat, Longitude: lng}, at)
	if err != nil {
		return false, nil, err
	}
	reasons := make([]string, len(res.Reasons))
	for i, r := range res.Reasons {
		reasons[i] = string(r)
	}
	return res.Allowed, reasons, nil
}

// outletClearance answers merchant.OutletClearance from Compliance.
type outletClearance struct{ c *compliance.Module }

func (o outletClearance) Status(ctx context.Context, outletID string, at time.Time) (string, error) {
	v, err := o.c.OutletClearance(ctx, outletID, at)
	return v.Status, err
}

func (o outletClearance) Recompute(ctx context.Context, outletID string, at time.Time) (string, error) {
	v, err := o.c.RecomputeOutletClearance(ctx, outletID, at)
	return v.Status, err
}

// InspectionValid answers merchant.OutletInspections from Compliance.
func (o outletClearance) InspectionValid(ctx context.Context, outletID string, at time.Time) (bool, error) {
	return o.c.OutletInspectionValid(ctx, outletID, at)
}

// applicationDocuments answers merchant.ApplicationDocuments from Compliance.
type applicationDocuments struct{ c *compliance.Module }

func toRequirements(rs []compliance.ApplicationRequirement, err error) ([]merchant.ApplicationRequirement, error) {
	if err != nil {
		return nil, err
	}
	text := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	at := func(t *time.Time) *httpx.Time {
		if t == nil {
			return nil
		}
		v := httpx.Time(*t)
		return &v
	}
	out := make([]merchant.ApplicationRequirement, len(rs))
	for i, r := range rs {
		out[i] = merchant.ApplicationRequirement{DocumentTypeID: r.DocumentTypeID, Name: r.Name, Description: text(r.Description),
			Instructions: text(r.Instructions), RequiresExpiry: r.RequiresExpiry, Required: r.Required, Overridable: r.Overridable, Standing: r.Standing}
		if d := r.Document; d != nil {
			out[i].Uploaded = true
			out[i].Document = &merchant.ApplicationDocument{ID: d.ID, DocumentTypeID: d.DocumentTypeID, DocumentNumber: text(d.DocumentNumber),
				StorageKey: d.StorageKey, DocumentName: text(d.DocumentName), FileSize: d.FileSize, MimeType: text(d.MimeType), Status: d.Status,
				IssueDate: at(d.IssueDate), ExpiryDate: at(d.ExpiryDate), CreatedAt: httpx.Time(d.UploadedAt), ReviewedAt: at(d.ReviewedAt),
				RejectionReason: text(d.RejectionReason), RevisionNotes: text(d.RevisionNotes), Version: d.Version}
		}
	}
	return out, nil
}

func (a applicationDocuments) ForMerchant(ctx context.Context, db merchant.DB, applicationID, countryID, merchantTypeID string, now time.Time) ([]merchant.ApplicationRequirement, error) {
	return toRequirements(a.c.MerchantApplicationRequirements(ctx, db, applicationID, countryID, merchantTypeID, now))
}

func (a applicationDocuments) ForOutlet(ctx context.Context, db merchant.DB, applicationID, outletID, countryID, cityID, merchantTypeID string, now time.Time) ([]merchant.ApplicationRequirement, error) {
	return toRequirements(a.c.OutletApplicationRequirements(ctx, db, applicationID, outletID, countryID, cityID, merchantTypeID, now))
}

func (a applicationDocuments) AttachToMerchant(ctx context.Context, db merchant.DB, applicationID, merchantID string, now time.Time) error {
	return a.c.AttachToMerchant(ctx, db, applicationID, merchantID, now)
}

func (a applicationDocuments) AttachToOutlet(ctx context.Context, db merchant.DB, applicationID, outletID string, now time.Time) error {
	return a.c.AttachToOutlet(ctx, db, applicationID, outletID, now)
}

func (a applicationDocuments) DiscardDraft(ctx context.Context, db merchant.DB, applicationID string) ([]string, error) {
	return a.c.DiscardDraftDocuments(ctx, db, applicationID)
}

// enabled is THE list of modules the process runs, in mount order.
// A module is enabled by adding it here and nowhere else.
func (m modules) enabled() []Module {
	return []Module{m.iam, m.merchant, m.meals, m.geography, m.customer, m.compliance, m.finance}
}

// authenticators returns one Authenticator per audience (one Clerk instance
// each): IAM's for every configured realm, auth.DenyAll for the rest
// (Required routes answer 401, Public routes work); and the shared secret
// for auth.Internal, which is no Clerk realm.
func (m modules) authenticators() map[auth.Audience]auth.Authenticator {
	out := map[auth.Audience]auth.Authenticator{auth.Internal: m.internal}
	for _, a := range auth.Audiences {
		out[a] = auth.DenyAll{}
	}
	for a, authn := range m.iam.Authenticators() {
		out[a] = authn
	}
	return out
}
