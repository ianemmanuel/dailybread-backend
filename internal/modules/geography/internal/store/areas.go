package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"
	"github.com/ianemmanuel/dailybread-backend/internal/platform/database"
)

// Area is one MarketplaceArea row with its country's name and code.
type Area struct {
	ID, CountryID, CountryName, CountryCode  string
	Name, PublicName, Slug, Timezone         string
	Boundaries                               []byte // GeoJSON as stored; nil while a draft has none
	OutletRegistrationEnabled                bool
	ExternalPlatformDeliveryEnabled          bool
	ExternalMerchantDeliveryEnabled          bool
	AuthorizedAt, RetiredAt                  *time.Time
	AuthorizedByID, RetiredByID, CreatedByID string
	CreatedAt                                time.Time
	UpdatedAt                                Version
}

// AreaCountry is the country an area is created in.
type AreaCountry struct{ ID, Name, Code string }

// AreaFilter narrows a list inside the scope ("" = any).
type AreaFilter struct{ CountryID, State string }

// Overlap is a non-retired area whose interior meets a candidate boundary.
type Overlap struct{ ID, CountryID, Name string }

// Revision is one GeographyRevision row with its actor's name.
type Revision struct {
	ID, Action, Reason string
	Snapshot           []byte
	ActorID            string
	ActorName          string
	ActorEmail         string
	CreatedAt          time.Time
}

// The store's refusals, mapped to API errors by the areas package.
var (
	ErrAreaNameTaken = errors.New("an area with this name already exists in the country")
	ErrAreaSlugTaken = errors.New("an area with this slug already exists")
	// ErrBadGeometry: PostGIS could not build or accept the geometry (the
	// GeoJSON passed the Go shape check but not ST_GeomFromGeoJSON, or the
	// validity CHECK refused it).
	ErrBadGeometry = errors.New("invalid geometry")
)

// Areas reads and writes MarketplaceArea and GeographyRevision.
type Areas struct {
	q  *sqlc.Queries
	tx TxDB
}

// NewAreas reads through db and writes through it when it can open a
// transaction (a pool, or a transaction in tests).
// AreaNames maps each id that names an area to its operations name; an id
// with no area is absent.
func (a *Areas) AreaNames(ctx context.Context, ids []string) (map[string]string, error) {
	rows, err := a.q.AreaNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, nil
}

// IDsOfCountries are the countries' areas, drafts and retired ones too.
func (a *Areas) IDsOfCountries(ctx context.Context, countryIDs []string) ([]string, error) {
	return a.q.AreaIDsOfCountries(ctx, countryIDs)
}

func NewAreas(db DB) *Areas {
	a := &Areas{q: sqlc.New(db)}
	if t, ok := db.(TxDB); ok {
		a.tx = t
	}
	return a
}

func tptr(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func areaFrom(r sqlc.GetAreaRow) Area {
	return Area{ID: r.ID, CountryID: r.CountryId, CountryName: r.CountryName, CountryCode: r.CountryCode,
		Name: r.Name, PublicName: r.PublicName, Slug: r.Slug, Timezone: r.Timezone, Boundaries: r.Boundaries,
		OutletRegistrationEnabled:       r.OutletRegistrationEnabled,
		ExternalPlatformDeliveryEnabled: r.ExternalPlatformDeliveryEnabled,
		ExternalMerchantDeliveryEnabled: r.ExternalMerchantDeliveryEnabled,
		AuthorizedAt:                    tptr(r.AuthorizedAt), RetiredAt: tptr(r.RetiredAt),
		AuthorizedByID: r.AuthorizedById.String, RetiredByID: r.RetiredById.String, CreatedByID: r.CreatedById.String,
		CreatedAt: r.CreatedAt.Time.UTC(), UpdatedAt: r.UpdatedAt}
}

// List is every area the scope sees, narrowed by f.
func (a *Areas) List(ctx context.Context, s Scope, f AreaFilter) ([]Area, error) {
	s = scopeArgs(s)
	ids := s.CountryIDs
	rows, err := a.q.ListAreas(ctx, sqlc.ListAreasParams{ScopeGlobal: s.Global, ScopeCountryIds: ids, ScopeAreaIds: s.AreaIDs,
		CountryID: f.CountryID, State: f.State})
	if err != nil {
		return nil, err
	}
	out := make([]Area, len(rows))
	for i, r := range rows {
		out[i] = areaFrom(sqlc.GetAreaRow(r))
	}
	return out, nil
}

// Get is one area by id (database.ErrNotFound when there is none).
func (a *Areas) Get(ctx context.Context, id string) (Area, error) {
	r, err := a.q.GetArea(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Area{}, database.ErrNotFound
	}
	if err != nil {
		return Area{}, err
	}
	return areaFrom(r), nil
}

// Country is the country an area is created in (database.ErrNotFound).
func (a *Areas) Country(ctx context.Context, id string) (AreaCountry, error) {
	r, err := a.q.GetAreaCountry(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return AreaCountry{}, database.ErrNotFound
	}
	return AreaCountry{ID: r.ID, Name: r.Name, Code: r.Code}, err
}

// Revisions is an area's history, newest first.
func (a *Areas) Revisions(ctx context.Context, entityType, entityID string) ([]Revision, error) {
	rows, err := a.q.ListRevisions(ctx, sqlc.ListRevisionsParams{EntityType: entityType, EntityID: entityID})
	if err != nil {
		return nil, err
	}
	out := make([]Revision, len(rows))
	for i, r := range rows {
		name := r.ActorFirstName.String
		if r.ActorLastName.String != "" {
			name += " " + r.ActorLastName.String
		}
		out[i] = Revision{ID: r.ID, Action: r.Action, Reason: r.Reason.String, Snapshot: r.Snapshot,
			ActorID: r.ActorAdminId, ActorName: name, ActorEmail: r.ActorEmail.String, CreatedAt: r.CreatedAt.Time.UTC()}
	}
	return out, nil
}

// AreaTx is one area write's transaction.
type AreaTx struct {
	Tx pgx.Tx // for outbox.Enqueue
	q  *sqlc.Queries
}

// Write runs fn in one transaction: the change, its GeographyRevision, its
// AuditLog row and its outbox message commit or roll back together.
func (a *Areas) Write(ctx context.Context, fn func(tx *AreaTx) error) error {
	if a.tx == nil {
		return errors.New("geography: the area store was built without a transaction-capable DB")
	}
	return mapAreaErr(database.WithTx(ctx, a.tx, func(tx pgx.Tx) error {
		return fn(&AreaTx{Tx: tx, q: sqlc.New(tx)})
	}))
}

// mapAreaErr turns the constraint and PostGIS errors a write can meet into
// the store's refusals.
func mapAreaErr(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == "23505" && pg.ConstraintName == "MarketplaceArea_countryId_name_active_key":
		return ErrAreaNameTaken
	case pg.Code == "23505" && pg.ConstraintName == "MarketplaceArea_slug_active_key":
		return ErrAreaSlugTaken
	case pg.Code == "23514" && (pg.ConstraintName == "MarketplaceArea_geom_valid_check" ||
		pg.ConstraintName == "MarketplaceArea_boundaries_type_check"):
		return ErrBadGeometry
	case pg.Code == "XX000" || pg.Code == "22023":
		// ST_GeomFromGeoJSON's refusals (ADR-0004 §6).
		return ErrBadGeometry
	}
	return err
}

// LockBoundaries takes the global area-boundary lock until the transaction ends.
func (t *AreaTx) LockBoundaries(ctx context.Context) error { return t.q.LockAreaBoundaries(ctx) }

// CheckGeometry reports whether boundaries (GeoJSON) is a valid geometry,
// and PostGIS's reason when it is not.
func (t *AreaTx) CheckGeometry(ctx context.Context, boundaries []byte) (bool, string, error) {
	r, err := t.q.CheckGeometry(ctx, string(boundaries))
	if err != nil {
		return false, "", mapAreaErr(err)
	}
	return r.Valid, r.Reason, nil
}

// Overlaps lists non-retired areas other than excludeID whose interior
// meets boundaries.
func (t *AreaTx) Overlaps(ctx context.Context, boundaries []byte, excludeID string) ([]Overlap, error) {
	rows, err := t.q.OverlappingAreas(ctx, sqlc.OverlappingAreasParams{Boundaries: string(boundaries), ExcludeID: excludeID})
	if err != nil {
		return nil, mapAreaErr(err)
	}
	out := make([]Overlap, len(rows))
	for i, r := range rows {
		out[i] = Overlap{ID: r.ID, CountryID: r.CountryId, Name: r.Name}
	}
	return out, nil
}

// NewArea is a create's columns.
type NewArea struct {
	CountryID, Name, PublicName, Slug, Timezone, CreatedByID string
	Boundaries                                               []byte // nil: a draft without a boundary
}

// Insert creates an area (a draft) and returns its id.
func (t *AreaTx) Insert(ctx context.Context, n NewArea, now time.Time) (string, error) {
	id, err := t.q.InsertArea(ctx, sqlc.InsertAreaParams{CountryID: n.CountryID, Name: n.Name, PublicName: n.PublicName,
		Slug: n.Slug, Timezone: n.Timezone, Boundaries: n.Boundaries,
		CreatedByID: pgtype.Text{String: n.CreatedByID, Valid: n.CreatedByID != ""}, Now: ts(now)})
	return id, mapAreaErr(err)
}

// AreaDetails are the editable names and settings.
type AreaDetails struct{ Name, PublicName, Slug, Timezone string }

// UpdateDetails writes the names, slug and timezone.
func (t *AreaTx) UpdateDetails(ctx context.Context, id string, expected Version, now time.Time, d AreaDetails) error {
	return mapAreaErr(stale(t.q.UpdateAreaDetails(ctx, sqlc.UpdateAreaDetailsParams{ID: id, Expected: expected, Now: ts(now),
		Name: d.Name, PublicName: d.PublicName, Slug: d.Slug, Timezone: d.Timezone})))
}

// SetBoundary writes (or, with nil, clears) the GeoJSON.
func (t *AreaTx) SetBoundary(ctx context.Context, id string, expected Version, now time.Time, boundaries []byte) error {
	return mapAreaErr(stale(t.q.SetAreaBoundary(ctx, sqlc.SetAreaBoundaryParams{ID: id, Expected: expected, Now: ts(now),
		Boundaries: boundaries})))
}

// AreaPolicy is the registration switch and the external delivery policy.
type AreaPolicy struct {
	OutletRegistration, ExternalPlatformDelivery, ExternalMerchantDelivery bool
}

// SetPolicy writes the three switches.
func (t *AreaTx) SetPolicy(ctx context.Context, id string, expected Version, now time.Time, p AreaPolicy) error {
	return stale(t.q.SetAreaPolicy(ctx, sqlc.SetAreaPolicyParams{ID: id, Expected: expected, Now: ts(now),
		OutletRegistrationEnabled:       p.OutletRegistration,
		ExternalPlatformDeliveryEnabled: p.ExternalPlatformDelivery,
		ExternalMerchantDeliveryEnabled: p.ExternalMerchantDelivery}))
}

// Authorize moves a draft with a boundary to AUTHORIZED.
func (t *AreaTx) Authorize(ctx context.Context, id string, expected Version, now time.Time, actorID string) error {
	return stale(t.q.AuthorizeArea(ctx, sqlc.AuthorizeAreaParams{ID: id, Expected: expected, Now: ts(now),
		ActorID: pgtype.Text{String: actorID, Valid: true}}))
}

// Retire moves an authorized area to RETIRED.
func (t *AreaTx) Retire(ctx context.Context, id string, expected Version, now time.Time, actorID string) error {
	return stale(t.q.RetireArea(ctx, sqlc.RetireAreaParams{ID: id, Expected: expected, Now: ts(now),
		ActorID: pgtype.Text{String: actorID, Valid: true}}))
}

// DeleteDraft deletes a draft.
func (t *AreaTx) DeleteDraft(ctx context.Context, id string, expected Version) error {
	return stale(t.q.DeleteDraftArea(ctx, sqlc.DeleteDraftAreaParams{ID: id, Expected: expected}))
}

// Snapshot is the row as JSON (without the generated geometry).
func (t *AreaTx) Snapshot(ctx context.Context, id string) ([]byte, error) {
	return t.q.AreaSnapshot(ctx, id)
}

// RevisionEntry is one history row.
type RevisionEntry struct {
	EntityType, EntityID, Action, Reason, ActorID string
	Snapshot                                      []byte
}

// Revise appends a GeographyRevision and returns its id.
func (t *AreaTx) Revise(ctx context.Context, e RevisionEntry, at time.Time) (string, error) {
	return t.q.InsertRevision(ctx, sqlc.InsertRevisionParams{EntityType: e.EntityType, EntityID: e.EntityID, Action: e.Action,
		Snapshot: e.Snapshot, Reason: pgtype.Text{String: e.Reason, Valid: e.Reason != ""}, ActorAdminID: e.ActorID,
		CreatedAt: ts(at)})
}

// Audit appends the AuditLog row (entityType MarketplaceArea).
func (t *AreaTx) Audit(ctx context.Context, actorID, action, areaID string, changes, metadata []byte, at time.Time) error {
	return t.q.InsertAreaAudit(ctx, sqlc.InsertAreaAuditParams{AdminUserID: pgtype.Text{String: actorID, Valid: true},
		Action: action, EntityID: pgtype.Text{String: areaID, Valid: true}, Changes: changes, Metadata: metadata,
		CreatedAt: ts(at)})
}
