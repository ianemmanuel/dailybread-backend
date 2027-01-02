package app

import (
	"github.com/ianemmanuel/dailybread-backend/internal/platform/objectstore"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/compliance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/customer"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/delivery"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/finance"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/merchant"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/promotions"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/reasons"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/storefront"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/tax"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/config"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/mail"
)

// modules holds every module the process builds, wired to each other.
type modules struct {
	iam        *iam.Module
	merchant   *merchant.Module
	catalogue  *catalogue.Module
	geography  *geography.Module
	customer   *customer.Module
	compliance *compliance.Module
	// reasons is why an admin acted: Catalogue's moderation and Merchant's
	// application review ask it.
	reasons *reasons.Module
	// storefront is what customers read, composed from the others.
	storefront *storefront.Module
	// finance holds only reads: a TEMPORARY readiness copy (Go ADR-0003 decision
	// 10), removed when Finance moves to Go, and merchants' prerequisites.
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
			Outbox:          ob,
			Mail:            mailer,
			MerchantAppURL:  d.Config.MerchantAppURL,
			LongestOverride: d.Config.LongestOutletOverride,
		}),
		catalogue:  catalogue.New(d.DB, catalogue.Deps{Outbox: ob, StorefrontURL: d.Config.Storefront.URL, StorefrontSecret: d.Config.Storefront.Secret}),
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
	m.customer = customer.New(d.DB, m.geography, d.Config.SupportEmail)
	m.reasons = reasons.New(d.DB, reasonCountries{m.geography})
	m.merchant.UseReasons(m.reasons)
	m.catalogue.UseReasons(m.reasons)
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
		// Customer Management decides whether an account IAM writes may be active.
		CustomerAdmission: m.customer.Admission(),
		// And closes the account when the customer's Clerk user is gone.
		CustomerClosure: m.customer.Closure(),
		SupportEmail:    d.Config.SupportEmail,
		Sessions: iam.SessionContributors{
			MerchantNav: merchantNav{m.merchant, m.compliance},
			MealNav:     m.catalogue,
			Markets:     m.geography,
			Merchant:    m.merchant,
			Customer:    m.customer,
		},
	})
	// IAM answers the verified email an invitation is accepted with.
	m.merchant.UseEmailVerifier(m.iam)
	m.customer.UseAdmins(m.iam)
	m.customer.UseSignIns(m.iam)
	// What an outlet trades on (outlets.go): Geography, Compliance, Finance and
	// Meals each answer for their part.
	m.merchant.UseRegistrationGeography(outletGeography{m.geography})
	m.merchant.UseSources(merchant.Sources{Geography: outletGeography{m.geography}, Compliance: outletCompliance{m.compliance},
		Finance: outletFinance{m.finance}, Catalogue: outletCatalogue{m.catalogue}, FoodTags: merchantFoodTags{m.catalogue}, Storefront: merchantStorefront{m.catalogue}})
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
	m.compliance.UsePayoutProofs(compliancePayoutProofs{m.finance})
	m.compliance.UseSuspensions(complianceSuspensions{m.merchant})
	m.compliance.UseAdmins(m.iam)
	m.compliance.UsePolicies(compliance.Policies{Applicant: m.merchant.ApplicantPolicy(), Documents: m.merchant.DocumentsPolicy(),
		OutletDocuments: m.merchant.OutletDocumentsPolicy, Outlets: m.merchant.OutletsPolicy, OutletApplications: m.merchant.OutletApplicationsPolicy()})
	// Catalogue: Merchant answers who may act and at which outlets, Geography where
	// a country and its markets are, IAM which admins take an escalation.
	m.catalogue.UseMerchants(catalogueMerchants{m.merchant})
	m.catalogue.UseGeography(catalogueGeography{m.geography, m.merchant})
	m.geography.UseAllergens(countryAllergens{m.catalogue})
	m.catalogue.UseAdmins(catalogueAdmins{m.iam})
	m.catalogue.UsePolicies(catalogue.Policies{Read: m.merchant.CatalogueReadPolicy(), Author: m.merchant.CatalogueAuthorPolicy(),
		OutletRead: m.merchant.OutletCatalogueReadPolicy, OutletSoldOut: m.merchant.OutletSoldOutPolicy})
	m.storefront = storefront.New(d.DB, storefront.Deps{Merchants: m.merchant, Catalogue: m.catalogue, Geography: m.geography, Customers: m.customer,
		Delivery: delivery.New(m.geography), Promotions: promotions.New(), Tax: tax.New()})
	// The platform's private bucket holds the evidence and the profile's images; disabled
	// (R2_* unset) it answers 503 STORAGE_NOT_CONFIGURED on upload only.
	if o := d.Config.ObjectStore; o.Enabled {
		bucket := objectstore.New(objectstore.Config{Endpoint: o.Endpoint, AccessKeyID: o.AccessKeyID,
			SecretAccessKey: o.SecretAccessKey, Bucket: o.Bucket, UploadExpiry: o.UploadExpiry, ViewExpiry: o.ViewExpiry})
		m.merchant.UseObjectStore(bucket)
		m.compliance.UseObjectStore(bucket)
		m.catalogue.UseUploads(bucket)
		m.storefront.UseMedia(bucket)
	}
	if o := d.Config.PublicStore; o.Enabled {
		m.catalogue.UsePublicMedia(objectstore.NewPublic(objectstore.PublicConfig{Endpoint: o.Endpoint, AccessKeyID: o.AccessKeyID,
			SecretAccessKey: o.SecretAccessKey, Bucket: o.Bucket, Origin: o.Origin}))
	}
	return m
}

// enabled is THE list of modules the process runs, in mount order.
// A module is enabled by adding it here and nowhere else.
func (m modules) enabled() []Module {
	return []Module{m.iam, m.merchant, m.catalogue, m.reasons, m.geography, m.customer, m.compliance, m.finance, m.storefront}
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
