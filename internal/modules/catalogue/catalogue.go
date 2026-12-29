// Package catalogue is Menu & Catalogue (docs/menu, docs/catalogue.md): what a
// merchant sells (menu items, combos, their groups and add-ons), at which outlets
// and for which price, on which menus and when, and the platform's review of it. It is the only writer of the
// catalogue tables (docs/table-ownership.md). What customers are shown of it is
// Shelves; the Express backend reads a few of the tables for the offers a merchant
// writes there.
//
// This root package is the module's contract and wiring only (Go ADR-0001 rule
// 1); the implementation is in internal/.
package catalogue

import (
	"context"
	"log/slog"
	"time"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/addons"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/core"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/foodtags"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/groups"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/images"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/items"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/menus"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/moderation"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/offerings"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/outletmenu"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/rules"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/scheduled"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/sections"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/shelf"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/storefront"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/catalogue/internal/taxonomy"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/auth"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/httpx"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/outbox"
)

// What Catalogue asks of the other modules; internal/app wires who answers.
type (
	Merchants = core.Merchants
	Geography = core.Geography
	Admins    = core.Admins
	Reasons   = core.Reasons
	Member    = core.Member
	Outlet    = core.Outlet
	Country   = core.Country
	Currency  = core.Currency
	AdminRef  = core.AdminRef
	// Uploads is the private bucket, PublicMedia the one customers are served from.
	Uploads     = images.Private
	PublicMedia = images.Public
	// DB is a caller's connection.
	DB = store.DB
)

// ErrNoCountry is Geography's answer for a country there is none of.
var ErrNoCountry = core.ErrNoCountry

// Policies gate the merchant app's routes by Merchant Management's roles. The
// zero value refuses every caller.
type Policies struct {
	Read, Author auth.Policy
	// OutletRead and OutletSoldOut admit by the outlet named in the path.
	OutletRead, OutletSoldOut func(pathKey string) auth.Policy
}

// Deps is the module's configuration.
type Deps struct {
	Outbox *outbox.Outbox // nil: events are only recorded
	// Where the customer app is told that something was taken down; "" tells nobody.
	StorefrontURL, StorefrontSecret string
}

// Module is Catalogue as the app sees it.
type Module struct {
	flags    *store.Flags
	env      *core.Env
	policies Policies
}

// New returns the module over db (a pool, or a transaction in tests).
func New(db store.TxDB, d Deps) *Module {
	var out store.Dispatcher
	if d.Outbox != nil {
		d.Outbox.Handle(storefront.Topic, (&storefront.Purger{URL: d.StorefrontURL, Secret: d.StorefrontSecret}).Handle)
		out = d.Outbox
	}
	return &Module{flags: store.NewFlags(db), env: &core.Env{Store: store.New(db, out), Images: images.New()}}
}

// UseMerchants wires Merchant Management.
func (m *Module) UseMerchants(p Merchants) { m.env.Merchants = p }

// UseGeography wires Geography.
func (m *Module) UseGeography(g Geography) { m.env.Geography = g }

// UseAdmins wires IAM.
func (m *Module) UseAdmins(a Admins) { m.env.Admins = a }

// UseReasons wires the platform's controlled reasons.
func (m *Module) UseReasons(x Reasons) { m.env.Reasons = x }

// UsePolicies wires who may call the merchant app's routes.
func (m *Module) UsePolicies(p Policies) { m.policies = p }

// UseUploads and UsePublicMedia wire the two buckets; without both, adding a
// photo answers 503.
func (m *Module) UseUploads(u Uploads) { m.env.Images.Private = u }

// UsePublicMedia: see UseUploads.
func (m *Module) UsePublicMedia(p PublicMedia) { m.env.Images.Public = p }

// Name implements app.Module.
func (*Module) Name() string { return "catalogue" }

// RegisterRoutes implements app.Module.
func (m *Module) RegisterRoutes(r httpx.Routes) {
	m.merchantRoutes(r)
	m.adminRoutes(r)
	c := foodtags.Handlers{Env: m.env, Kind: foodtags.Cuisine}
	r.Customer.Handle("GET /api/customer/v1/catalog/cuisines", auth.Public, c.PublicList)
	r.Customer.Handle("GET /api/customer/v1/catalog/cuisines/{slug}", auth.Public, c.PublicGet)
}

func (m *Module) merchantRoutes(r httpx.Routes) {
	const p = " /api/merchant/v1/catalogue"
	read, author := m.policies.Read, m.policies.Author
	i, o, g, a, s := items.Handlers{Env: m.env}, offerings.Handlers{Env: m.env}, groups.Handlers{Env: m.env}, addons.Handlers{Env: m.env}, sections.Handlers{Env: m.env}
	n, x, c := menus.Handlers{Env: m.env}, outletmenu.Handlers{Env: m.env}, scheduled.Handlers{Env: m.env}

	r.Merchant.Handle("GET"+p+"/context", read, i.Context)
	r.Merchant.Handle("GET"+p+"/items", read, i.List)
	r.Merchant.Handle("POST"+p+"/items", author, i.Create)
	r.Merchant.Handle("PUT"+p+"/items/order", author, i.Order)
	r.Merchant.Handle("GET"+p+"/items/{itemId}", read, i.Get)
	r.Merchant.Handle("PUT"+p+"/items/{itemId}", author, i.Update)
	r.Merchant.Handle("DELETE"+p+"/items/{itemId}", author, i.Delete)
	r.Merchant.Handle("POST"+p+"/items/{itemId}/status", author, i.SetStatus)
	r.Merchant.Handle("PUT"+p+"/items/{itemId}/offerings", author, o.Save)
	r.Merchant.Handle("POST"+p+"/images/uploads", author, i.Upload)
	r.Merchant.Handle("DELETE"+p+"/images/uploads/{uploadId}", author, i.Discard)

	r.Merchant.Handle("GET"+p+"/modifier-groups", read, g.List)
	r.Merchant.Handle("POST"+p+"/modifier-groups", author, g.Create)
	r.Merchant.Handle("GET"+p+"/modifier-groups/{groupId}", read, g.Get)
	r.Merchant.Handle("PUT"+p+"/modifier-groups/{groupId}", author, g.Update)
	r.Merchant.Handle("DELETE"+p+"/modifier-groups/{groupId}", author, g.Delete)
	r.Merchant.Handle("POST"+p+"/modifier-groups/{groupId}/impact", author, g.Impact)

	r.Merchant.Handle("GET"+p+"/add-ons", read, a.List)
	r.Merchant.Handle("POST"+p+"/add-ons", author, a.Create)
	r.Merchant.Handle("GET"+p+"/add-ons/{addOnId}", read, a.Get)
	r.Merchant.Handle("PUT"+p+"/add-ons/{addOnId}", author, a.Update)
	r.Merchant.Handle("POST"+p+"/add-ons/{addOnId}/impact", author, a.Impact)
	r.Merchant.Handle("POST"+p+"/add-ons/{addOnId}/archive", author, a.Archive)
	r.Merchant.Handle("POST"+p+"/add-ons/{addOnId}/restore", author, a.Restore)

	r.Merchant.Handle("GET"+p+"/sections", read, s.List)
	r.Merchant.Handle("POST"+p+"/sections", author, s.Create)
	r.Merchant.Handle("PUT"+p+"/sections/order", author, s.Order)
	r.Merchant.Handle("PATCH"+p+"/sections/{sectionId}", author, s.Rename)
	r.Merchant.Handle("DELETE"+p+"/sections/{sectionId}", author, s.Delete)

	r.Merchant.Handle("GET"+p+"/menus", read, n.List)
	r.Merchant.Handle("POST"+p+"/menus", author, n.Create)
	r.Merchant.Handle("GET"+p+"/menus/{menuId}", read, n.Get)
	r.Merchant.Handle("PUT"+p+"/menus/{menuId}", author, n.Update)
	r.Merchant.Handle("POST"+p+"/menus/{menuId}/status", author, n.SetStatus)
	r.Merchant.Handle("POST"+p+"/menus/{menuId}/status/impact", author, n.Impact)

	r.Merchant.Handle("GET"+p+"/scheduled-changes", read, c.List)
	r.Merchant.Handle("POST"+p+"/scheduled-changes", author, c.Create)
	r.Merchant.Handle("DELETE"+p+"/scheduled-changes/{changeId}", author, c.Cancel)

	// One outlet. Sold out there is for whoever covers it; what it looks like, and
	// sold out everywhere, for who writes the menu.
	var see, outlet auth.Policy
	if m.policies.OutletRead != nil {
		see = m.policies.OutletRead("outletId")
	}
	if m.policies.OutletSoldOut != nil {
		outlet = m.policies.OutletSoldOut("outletId")
	}
	r.Merchant.Handle("GET"+p+"/outlets/{outletId}/menu", see, x.Get)
	r.Merchant.Handle("PUT"+p+"/outlets/{outletId}/sections", author, x.Arrange)
	r.Merchant.Handle("PUT"+p+"/outlets/{outletId}/offerings/{offeringId}/section", author, x.Move)
	r.Merchant.Handle("PATCH"+p+"/outlets/{outletId}/modifier-options/{optionId}/availability", outlet, x.SetChoice)
	r.Merchant.Handle("PATCH"+p+"/outlets/{outletId}/add-ons/{addOnId}/availability", outlet, x.SetAddOn)
	r.Merchant.Handle("PATCH"+p+"/outlets/{outletId}/offerings/{offeringId}/availability", outlet, o.SetAvailability)
	r.Merchant.Handle("PATCH"+p+"/modifier-options/{optionId}/availability", author, g.SetChoiceAvailability)
	r.Merchant.Handle("PATCH"+p+"/add-ons/{addOnId}/availability", author, a.SetAvailability)
}

func (m *Module) adminRoutes(r httpx.Routes) {
	const p = " /api/admin/v1/catalogue"
	read, moderate, enforce := iam.Permission(iam.PermMerchantsMealsRead), iam.Permission(iam.PermMerchantsMealsModerate), iam.Permission(iam.PermMerchantsMealsEnforce)
	h, t := moderation.Handlers{Env: m.env}, taxonomy.Handlers{Env: m.env}

	r.Admin.Handle("GET"+p+"/overview", read, h.Overview)
	r.Admin.Handle("GET"+p+"/items", read, h.Items)
	r.Admin.Handle("GET"+p+"/items/export", read, h.ExportItems)
	r.Admin.Handle("GET"+p+"/items/{itemId}", read, h.Item)
	r.Admin.Handle("POST"+p+"/items/{itemId}/approve", moderate, h.ApproveItem)
	r.Admin.Handle("POST"+p+"/items/{itemId}/send-back", moderate, h.SendBackItem)
	r.Admin.Handle("POST"+p+"/items/{itemId}/status", enforce, h.SanctionItem)

	r.Admin.Handle("GET"+p+"/modifier-groups", read, h.Groups)
	r.Admin.Handle("GET"+p+"/modifier-groups/{groupId}", read, h.Group)
	r.Admin.Handle("POST"+p+"/modifier-groups/{groupId}/approve", moderate, h.ApproveGroup)
	r.Admin.Handle("POST"+p+"/modifier-groups/{groupId}/send-back", moderate, h.SendBackGroup)
	r.Admin.Handle("GET"+p+"/add-ons", read, h.AddOns)
	r.Admin.Handle("POST"+p+"/add-ons/{addOnId}/approve", moderate, h.ApproveAddOn)
	r.Admin.Handle("POST"+p+"/add-ons/{addOnId}/send-back", moderate, h.SendBackAddOn)

	r.Admin.Handle("GET"+p+"/labels", read, h.Labels)
	r.Admin.Handle("POST"+p+"/labels/{kind}/{labelId}/approve", moderate, h.ApproveLabel)
	r.Admin.Handle("POST"+p+"/labels/{kind}/{labelId}/send-back", moderate, h.SendBackLabel)

	r.Admin.Handle("GET"+p+"/offerings", read, h.Offerings)
	r.Admin.Handle("GET"+p+"/offerings/{offeringId}", read, h.Offering)
	r.Admin.Handle("POST"+p+"/offerings/{offeringId}/hide", moderate, h.Control("hide"))
	r.Admin.Handle("POST"+p+"/offerings/{offeringId}/unhide", moderate, h.Control("unhide"))
	r.Admin.Handle("POST"+p+"/offerings/{offeringId}/suspend", enforce, h.Control("suspend"))
	r.Admin.Handle("POST"+p+"/offerings/{offeringId}/reinstate", enforce, h.Control("reinstate"))
	r.Admin.Handle("GET"+p+"/offerings/{offeringId}/escalation-recipients", moderate, h.Recipients)
	r.Admin.Handle("POST"+p+"/offerings/{offeringId}/escalate", moderate, h.Escalate)
	r.Admin.Handle("GET"+p+"/menus", read, h.Menus)
	r.Admin.Handle("GET"+p+"/menus/{menuId}", read, h.Menu)
	r.Admin.Handle("GET"+p+"/scheduled-changes", read, h.ScheduledChanges)
	r.Admin.Handle("GET"+p+"/history/{kind}", read, h.Histories)
	r.Admin.Handle("GET"+p+"/history/{kind}/{id}", read, h.History)
	r.Admin.Handle("GET"+p+"/escalations", read, h.Escalations)
	r.Admin.Handle("POST"+p+"/escalations/{id}/resolve", moderate, h.Resolve)

	lists, change := iam.Permission(iam.PermSettingsFoodTagsRead), iam.Permission(iam.PermSettingsFoodTagsWrite)
	r.Admin.Handle("GET"+p+"/item-types", lists, t.ItemTypes)
	r.Admin.Handle("POST"+p+"/item-types", change, t.CreateItemType)
	r.Admin.Handle("PATCH"+p+"/item-types/{typeId}", change, t.UpdateItemType)
	r.Admin.Handle("GET"+p+"/dish-types", lists, t.DishTypes)
	r.Admin.Handle("POST"+p+"/dish-types", change, t.CreateDishType)
	r.Admin.Handle("PUT"+p+"/dish-types/order", change, t.OrderDishTypes)
	r.Admin.Handle("PATCH"+p+"/dish-types/{typeId}", change, t.UpdateDishType)
	for path, kind := range map[string]foodtags.Kind{"cuisines": foodtags.Cuisine, "dietary-tags": foodtags.Dietary} {
		f, q := foodtags.Handlers{Env: m.env, Kind: kind}, p+"/"+path
		r.Admin.Handle("GET"+q, lists, f.List)
		r.Admin.Handle("POST"+q, change, f.Create)
		r.Admin.Handle("GET"+q+"/adoption", lists, f.Adoption)
		r.Admin.Handle("GET"+q+"/{tagId}", lists, f.Get)
		r.Admin.Handle("PATCH"+q+"/{tagId}", change, f.Update)
		r.Admin.Handle("PUT"+q+"/{tagId}/countries/{countryId}", change, f.Offer)
		r.Admin.Handle("PUT"+p+"/countries/{countryId}/"+path, change, f.OfferAll)
		if kind == foodtags.Cuisine {
			r.Admin.Handle("POST"+q+"/{tagId}/image/uploads", change, f.Upload)
			r.Admin.Handle("PUT"+q+"/{tagId}/image", change, f.SetImage)
			r.Admin.Handle("DELETE"+q+"/{tagId}/image", change, f.RemoveImage)
		}
	}
	r.Admin.Handle("GET"+p+"/allergens", lists, t.Allergens)
	r.Admin.Handle("POST"+p+"/allergens", change, t.CreateAllergen)
	r.Admin.Handle("PATCH"+p+"/allergens/{allergenId}", change, t.UpdateAllergen)
	r.Admin.Handle("GET"+p+"/countries/{countryId}/allergens", lists, t.CountryAllergens)
	r.Admin.Handle("PUT"+p+"/countries/{countryId}/allergens", change, t.SetCountryAllergens)
	r.Admin.Handle("POST"+p+"/countries/{countryId}/allergens/approve", iam.Permission(iam.PermSettingsAllergensApprove), t.ApproveCountryAllergens)
}

// RunJobs runs the module's scheduled work until ctx ends: the changes
// merchants set for later.
func (m *Module) RunJobs(ctx context.Context, log *slog.Logger) {
	(&scheduled.Handlers{Env: m.env}).Every(ctx, 30*time.Second, log)
}

// RunScheduledChanges makes the changes that are due, once.
func (m *Module) RunScheduledChanges(ctx context.Context) (made, failed int, err error) {
	return (&scheduled.Handlers{Env: m.env}).Run(ctx)
}

// ScreenLabels screens the names of menus and sections written before they were
// screened (cmd/screenlabels): once, at the release that shows menus.
func (m *Module) ScreenLabels(ctx context.Context) (screened, held int, err error) {
	return (&moderation.Handlers{Env: m.env}).ScreenLabels(ctx)
}

// PurgeStorefront asks, in the caller's transaction, for the customer app to stop
// showing what it kept of a merchant: whether it or one of its outlets may be shown
// changed.
func (*Module) PurgeStorefront(ctx context.Context, tx DB, merchantID string) error {
	return storefront.PurgeIn(ctx, tx, merchantID)
}

// HasFlaggedMeals implements iam.MealNavFlags.
func (m *Module) HasFlaggedMeals(ctx context.Context, countryIDs []string) (bool, error) {
	return m.flags.HasFlaggedMeals(ctx, countryIDs)
}

// SellableListings counts the offerings a customer could be shown at each
// outlet, by outlet id (menu architecture §11.2); one with none is absent. One
// sold out for today still counts, and one outside the hours of its menus: it
// never looks at a clock. Read on db.
func (*Module) SellableListings(ctx context.Context, db DB, outletIDs []string) (map[string]int, error) {
	return store.SellableListings(ctx, db, outletIDs)
}

// OutletCuisines are the ids of the cuisines of what each outlet lists,
// by outlet id. Read on db.
func (*Module) OutletCuisines(ctx context.Context, db DB, outletIDs []string) (map[string][]string, error) {
	return store.OutletCuisines(ctx, db, outletIDs)
}

// What customers are shown (package shelf).
type (
	ShelfAsk      = shelf.Ask
	ShelfPlace    = shelf.Place
	Shelf         = shelf.Outlet
	ShelfMenu     = shelf.Menu
	ShelfSection  = shelf.Section
	ShelfItem     = shelf.Item
	ShelfGroup    = shelf.Group
	ShelfChoice   = shelf.Choice
	ShelfSlot     = shelf.Slot
	ShelfPick     = shelf.Pick
	ShelfImage    = shelf.Image
	ShelfServing  = shelf.Serving
	ShelfAllergen = shelf.Allergen
	Tag           = shelf.Tag
	DescribedTag  = shelf.DescribedTag
	PricedItem    = shelf.PricedItem
)

// The headings of what is in no section, and of words that are held.
const Unsectioned = rules.Unsectioned

// Shelves is what customers are shown at outlets, by outlet id, and what can be
// had of it at an instant; an outlet with nothing listable is absent. Read on db.
func (m *Module) Shelves(ctx context.Context, db DB, ask ShelfAsk) (map[string]Shelf, error) {
	return shelf.Reader{Images: m.env.Images}.Read(ctx, db, ask)
}

// OutletOfOffering is the outlet an offering is at; "" when there is none.
func (*Module) OutletOfOffering(ctx context.Context, db DB, offeringID string) (string, error) {
	return shelf.OutletOf(ctx, db, offeringID)
}

// Cuisines names cuisines, by id. Read on db.
func (*Module) Cuisines(ctx context.Context, db DB, ids []string) (map[string]Tag, error) {
	return shelf.Cuisines(ctx, db, ids)
}

// TagsOffered are the cuisines and the dietary tags a country offers its
// merchants, by name. Read on db.
func (*Module) TagsOffered(ctx context.Context, db DB, countryID string) (cuisines, dietary []DescribedTag, err error) {
	return shelf.TagsOffered(ctx, db, countryID)
}

// TagsByID are cuisines and dietary tags, by name, withdrawn ones too: what chose
// one keeps it. Read on db.
func (*Module) TagsByID(ctx context.Context, db DB, ids []string) ([]DescribedTag, error) {
	return shelf.TagsByID(ctx, db, ids)
}

// DietaryTags names dietary tags, by id. Read on db.
func (*Module) DietaryTags(ctx context.Context, db DB, ids []string) (map[string]Tag, error) {
	return shelf.DietaryTags(ctx, db, ids)
}

// PricedItems are a merchant's own items with what each outlet lists them at, in
// the order asked; one that is not the merchant's is absent. Read on db.
func (*Module) PricedItems(ctx context.Context, db DB, merchantID string, itemIDs []string) ([]PricedItem, error) {
	return shelf.PricedItems(ctx, db, merchantID, itemIDs)
}

// AllergensApproved is whether the country's allergen list stands approved. Read
// on db.
func (*Module) AllergensApproved(ctx context.Context, db DB, countryID string) (bool, error) {
	return taxonomy.Approved(ctx, db, countryID)
}

// HoldAllergenApproval is the same, asked in a transaction: until that ends,
// nobody ends the approval.
func (*Module) HoldAllergenApproval(ctx context.Context, tx DB, countryID string) (bool, error) {
	return taxonomy.Hold(ctx, tx, countryID)
}

var _ iam.MealNavFlags = (*Module)(nil)
