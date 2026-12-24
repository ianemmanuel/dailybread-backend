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
	mailer := &mail.SMTP{Config: mail.Config{Host: d.Config.SMTP.Host, Port: d.Config.SMTP.Port,
		User: d.Config.SMTP.User, Pass: d.Config.SMTP.Pass, From: d.Config.SMTP.From}}
	m := modules{
		internal: auth.SharedSecret{Secret: d.Config.InternalAPISecret},
		outbox:   ob,
		merchant: merchant.New(d.DB, merchant.Deps{
			Outbox:         ob,
			Mail:           mailer,
			MerchantAppURL: d.Config.MerchantAppURL,
		}),
		meals:      meals.New(d.DB),
		compliance: compliance.New(d.DB, compliance.Deps{Outbox: ob, Mail: mailer, MerchantAppURL: d.Config.MerchantAppURL}),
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
			MerchantNav: merchantNav{m.merchant, m.compliance},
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
	// Compliance owns outlet clearance; Merchant reads it live before activating.
	m.merchant.UseClearance(outletClearance{m.compliance})
	// Applications: IAM answers who may review, Geography which countries take
	// merchants, Compliance which documents an application needs.
	m.merchant.UseReviewAdmins(m.iam)
	m.merchant.UseOnboarding(m.geography)
	m.merchant.UseApplicationDocuments(applicationDocuments{m.compliance})
	// Compliance: Merchant answers about applications, keeps the suspension
	// records and gates the merchant app's routes; IAM answers who may review.
	m.compliance.UseApplications(complianceApplications{m.merchant})
	m.compliance.UseMerchants(complianceMerchants{m.merchant})
	m.compliance.UseCountries(complianceCountries{m.geography})
	m.compliance.UseSuspensions(complianceSuspensions{m.merchant})
	m.compliance.UseAdmins(m.iam)
	m.compliance.UsePolicies(compliance.Policies{Applicant: m.merchant.ApplicantPolicy(), Documents: m.merchant.DocumentsPolicy(),
		OutletDocuments: m.merchant.OutletDocumentsPolicy, Outlets: m.merchant.OutletsPolicy, OutletApplications: m.merchant.OutletApplicationsPolicy()})
	// The platform's private bucket holds the evidence and the profile's images; disabled
	// (R2_* unset) it answers 503 STORAGE_NOT_CONFIGURED on upload only.
	if o := d.Config.ObjectStore; o.Enabled {
		bucket := objectstore.New(objectstore.Config{Endpoint: o.Endpoint, AccessKeyID: o.AccessKeyID,
			SecretAccessKey: o.SecretAccessKey, Bucket: o.Bucket, UploadExpiry: o.UploadExpiry, ViewExpiry: o.ViewExpiry})
		m.merchant.UseObjectStore(bucket)
		m.compliance.UseObjectStore(bucket)
	}
	return m
}

// outletGeography answers merchant.OutletGeography from Geography's point
// policy: whether ordering is effective at the point, and Geography's
// reasons when it is not.
type outletGeography struct{ g *geography.Module }

func (o outletGeography) OrderingAt(ctx context.Context, tx geography.Tx, lat, lng float64, at time.Time) (bool, []string, error) {
	rs, err := o.g.PointPolicyIn(ctx, tx, []geography.EvalPoint{{Latitude: lat, Longitude: lng}}, at)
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
// registration eligibility (§5.1), read on the caller's connection.
func (o outletGeography) RegistrationAt(ctx context.Context, db merchant.DB, countryID string, lat, lng float64, at time.Time) (bool, []string, error) {
	res, err := o.g.RegistrationEligibilityIn(ctx, db, countryID, geography.EvalPoint{Latitude: lat, Longitude: lng}, at)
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

func (o outletClearance) Status(ctx context.Context, tx compliance.Tx, outletID string, at time.Time) (string, error) {
	v, err := o.c.OutletClearance(ctx, tx, outletID, at)
	return v.Status, err
}

// InspectionValid answers merchant.OutletInspections from Compliance.
func (o outletClearance) InspectionValid(ctx context.Context, tx compliance.Tx, outletID string, at time.Time) (bool, error) {
	return o.c.OutletInspectionValid(ctx, tx, outletID, at)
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
