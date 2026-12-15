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

// Zone is one OperationalZone row with its area's name and country.
type Zone struct {
	ID, AreaID, AreaName, CountryID, CountryName, CountryCode string
	Name, PublicName                                          string
	Boundaries                                                []byte // GeoJSON as stored; nil while a draft has none
	OrderingEnabled, PlatformDeliveryEnabled                  bool
	MerchantDeliveryEnabled, PickupEnabled, MealPlansEnabled  bool
	ActivatedAt, RetiredAt                                    *time.Time
	ActivatedByID, RetiredByID, CreatedByID                   string
	CreatedAt                                                 time.Time
	UpdatedAt                                                 Version
	// The area's lifecycle, and whether the zone's history holds an activation.
	AreaAuthorized, AreaRetired, EverActivated bool
}

// ZoneFilter narrows a list inside the scope ("" = any).
type ZoneFilter struct{ AreaID, CountryID, State string }

// ZoneArea is the area a zone belongs to, as the write transaction sees it.
type ZoneArea struct {
	ID, CountryID string
	Authorized    bool
	Retired       bool
	HasBoundary   bool
}

// ZoneRef names a zone in a refusal.
type ZoneRef struct{ ID, Name string }

// ZoneCounts are an area's zones: the non-retired ones, those with a
// boundary, the active ones, and every zone ever created in it.
type ZoneCounts struct{ Live, WithBoundary, Active, Every int64 }

// ErrZoneNameTaken: another non-retired zone of the area has this name.
var ErrZoneNameTaken = errors.New("a zone with this name already exists in the area")

// Zones reads and writes OperationalZone.
type Zones struct {
	q  *sqlc.Queries
	tx TxDB
}

// NewZones reads through db and writes through it when it can open a
// transaction (a pool, or a transaction in tests).
func NewZones(db DB) *Zones {
	z := &Zones{q: sqlc.New(db)}
	if t, ok := db.(TxDB); ok {
		z.tx = t
	}
	return z
}

func zoneFrom(r sqlc.GetZoneRow) Zone {
	return Zone{ID: r.ID, AreaID: r.MarketplaceAreaId, AreaName: r.AreaName, CountryID: r.CountryId,
		CountryName: r.CountryName, CountryCode: r.CountryCode, Name: r.Name, PublicName: r.PublicName, Boundaries: r.Boundaries,
		OrderingEnabled: r.OrderingEnabled, PlatformDeliveryEnabled: r.PlatformDeliveryEnabled,
		MerchantDeliveryEnabled: r.MerchantDeliveryEnabled, PickupEnabled: r.PickupEnabled, MealPlansEnabled: r.MealPlansEnabled,
		ActivatedAt: tptr(r.ActivatedAt), RetiredAt: tptr(r.RetiredAt),
		ActivatedByID: r.ActivatedById.String, RetiredByID: r.RetiredById.String, CreatedByID: r.CreatedById.String,
		CreatedAt: r.CreatedAt.Time.UTC(), UpdatedAt: r.UpdatedAt,
		AreaAuthorized: r.AreaAuthorizedAt.Valid && !r.AreaRetiredAt.Valid, AreaRetired: r.AreaRetiredAt.Valid, EverActivated: r.EverActivated}
}

// List is every zone the scope sees, narrowed by f.
func (z *Zones) List(ctx context.Context, s Scope, f ZoneFilter) ([]Zone, error) {
	ids := s.CountryIDs
	if ids == nil {
		ids = []string{}
	}
	rows, err := z.q.ListZones(ctx, sqlc.ListZonesParams{ScopeGlobal: s.Global, ScopeCountryIds: ids,
		AreaID: f.AreaID, CountryID: f.CountryID, State: f.State})
	if err != nil {
		return nil, err
	}
	out := make([]Zone, len(rows))
	for i, r := range rows {
		out[i] = zoneFrom(sqlc.GetZoneRow(r))
	}
	return out, nil
}

// Get is one zone by id (database.ErrNotFound when there is none).
func (z *Zones) Get(ctx context.Context, id string) (Zone, error) {
	r, err := z.q.GetZone(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Zone{}, database.ErrNotFound
	}
	if err != nil {
		return Zone{}, err
	}
	return zoneFrom(r), nil
}

// Area is the area a zone would be created in, by id, for scope checks
// (database.ErrNotFound when there is none).
func (z *Zones) Area(ctx context.Context, id string) (ZoneArea, error) {
	return zoneAreaOf(z.q.GetZoneArea(ctx, id))
}

func zoneAreaOf(r sqlc.GetZoneAreaRow, err error) (ZoneArea, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return ZoneArea{}, database.ErrNotFound
	}
	if err != nil {
		return ZoneArea{}, err
	}
	return ZoneArea{ID: r.ID, CountryID: r.CountryId, Authorized: r.AuthorizedAt.Valid && !r.RetiredAt.Valid,
		Retired: r.RetiredAt.Valid, HasBoundary: r.HasBoundary}, nil
}

// Revisions is a zone's history, newest first.
func (z *Zones) Revisions(ctx context.Context, entityID string) ([]Revision, error) {
	rows, err := z.q.ListRevisions(ctx, sqlc.ListRevisionsParams{EntityType: "OPERATIONAL_ZONE", EntityID: entityID})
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

// ZoneTx is one zone write's transaction.
type ZoneTx struct {
	Tx pgx.Tx // for outbox.Enqueue
	q  *sqlc.Queries
}

// Write runs fn in one transaction: the change, its GeographyRevision, its
// AuditLog row and its outbox message commit or roll back together.
func (z *Zones) Write(ctx context.Context, fn func(tx *ZoneTx) error) error {
	if z.tx == nil {
		return errors.New("geography: the zone store was built without a transaction-capable DB")
	}
	return mapZoneErr(database.WithTx(ctx, z.tx, func(tx pgx.Tx) error {
		return fn(&ZoneTx{Tx: tx, q: sqlc.New(tx)})
	}))
}

func mapZoneErr(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == "23505" && pg.ConstraintName == "OperationalZone_marketplaceAreaId_name_active_key":
		return ErrZoneNameTaken
	case pg.Code == "23514" && (pg.ConstraintName == "OperationalZone_geom_valid_check" ||
		pg.ConstraintName == "OperationalZone_boundaries_type_check"):
		return ErrBadGeometry
	case pg.Code == "XX000" || pg.Code == "22023":
		return ErrBadGeometry
	}
	return err
}

// LockBoundaries takes the global boundary lock (the one the area writes
// take) until the transaction ends: zone writes, area boundary changes, area
// retirement and zone activation all serialise on it.
func (t *ZoneTx) LockBoundaries(ctx context.Context) error { return t.q.LockAreaBoundaries(ctx) }

// Area reads the zone's area inside the transaction.
func (t *ZoneTx) Area(ctx context.Context, id string) (ZoneArea, error) {
	return zoneAreaOf(t.q.GetZoneArea(ctx, id))
}

// CheckGeometry reports whether boundaries (GeoJSON) is a valid geometry.
func (t *ZoneTx) CheckGeometry(ctx context.Context, boundaries []byte) (bool, string, error) {
	r, err := t.q.CheckGeometry(ctx, string(boundaries))
	if err != nil {
		return false, "", mapZoneErr(err)
	}
	return r.Valid, r.Reason, nil
}

// OutsideArea reports whether boundaries (GeoJSON) is not covered by the area.
func (t *ZoneTx) OutsideArea(ctx context.Context, areaID string, boundaries []byte) (bool, error) {
	r, err := t.q.ZoneOutsideArea(ctx, sqlc.ZoneOutsideAreaParams{Boundaries: string(boundaries), AreaID: areaID})
	if err != nil {
		return false, mapZoneErr(err)
	}
	return r.Bool, nil
}

// SiblingOverlaps lists non-retired zones of the area, other than excludeID,
// whose interior meets boundaries.
func (t *ZoneTx) SiblingOverlaps(ctx context.Context, areaID string, boundaries []byte, excludeID string) ([]ZoneRef, error) {
	rows, err := t.q.OverlappingZones(ctx, sqlc.OverlappingZonesParams{Boundaries: string(boundaries), AreaID: areaID, ExcludeID: excludeID})
	if err != nil {
		return nil, mapZoneErr(err)
	}
	out := make([]ZoneRef, len(rows))
	for i, r := range rows {
		out[i] = ZoneRef{r.ID, r.Name}
	}
	return out, nil
}

// WasActivated reports whether the zone's history holds an activation.
func (t *ZoneTx) WasActivated(ctx context.Context, id string) (bool, error) {
	return t.q.ZoneWasActivated(ctx, id)
}

// NewZone is a create's columns.
type NewZone struct {
	AreaID, Name, PublicName, CreatedByID string
	Boundaries                            []byte // nil: a draft without a boundary
}

// Insert creates a zone (a draft) and returns its id.
func (t *ZoneTx) Insert(ctx context.Context, n NewZone, now time.Time) (string, error) {
	id, err := t.q.InsertZone(ctx, sqlc.InsertZoneParams{AreaID: n.AreaID, Name: n.Name, PublicName: n.PublicName,
		Boundaries: n.Boundaries, CreatedByID: pgtype.Text{String: n.CreatedByID, Valid: n.CreatedByID != ""}, Now: ts(now)})
	return id, mapZoneErr(err)
}

// InsertFromAreaBoundary creates a draft zone whose boundary is a copy of its
// area's. database.ErrNotFound: the area has no boundary.
func (t *ZoneTx) InsertFromAreaBoundary(ctx context.Context, n NewZone, now time.Time) (string, error) {
	id, err := t.q.InsertZoneFromAreaBoundary(ctx, sqlc.InsertZoneFromAreaBoundaryParams{AreaID: n.AreaID, Name: n.Name,
		PublicName: n.PublicName, CreatedByID: pgtype.Text{String: n.CreatedByID, Valid: n.CreatedByID != ""}, Now: ts(now)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", database.ErrNotFound
	}
	return id, mapZoneErr(err)
}

// ZoneDetails are the editable names.
type ZoneDetails struct{ Name, PublicName string }

// UpdateDetails writes the names.
func (t *ZoneTx) UpdateDetails(ctx context.Context, id string, expected Version, now time.Time, d ZoneDetails) error {
	return mapZoneErr(stale(t.q.UpdateZoneDetails(ctx, sqlc.UpdateZoneDetailsParams{ID: id, Expected: expected, Now: ts(now),
		Name: d.Name, PublicName: d.PublicName})))
}

// SetBoundary writes (or, with nil, clears) the GeoJSON.
func (t *ZoneTx) SetBoundary(ctx context.Context, id string, expected Version, now time.Time, boundaries []byte) error {
	return mapZoneErr(stale(t.q.SetZoneBoundary(ctx, sqlc.SetZoneBoundaryParams{ID: id, Expected: expected, Now: ts(now),
		Boundaries: boundaries})))
}

// ZoneCapabilities are the five operating capability flags (§3).
type ZoneCapabilities struct {
	Ordering, PlatformDelivery, MerchantDelivery, Pickup, MealPlans bool
}

// SetCapabilities writes the five flags.
func (t *ZoneTx) SetCapabilities(ctx context.Context, id string, expected Version, now time.Time, c ZoneCapabilities) error {
	return stale(t.q.SetZoneCapabilities(ctx, sqlc.SetZoneCapabilitiesParams{ID: id, Expected: expected, Now: ts(now),
		OrderingEnabled: c.Ordering, PlatformDeliveryEnabled: c.PlatformDelivery, MerchantDeliveryEnabled: c.MerchantDelivery,
		PickupEnabled: c.Pickup, MealPlansEnabled: c.MealPlans}))
}

// Activate moves a draft with a boundary to ACTIVE.
func (t *ZoneTx) Activate(ctx context.Context, id string, expected Version, now time.Time, actorID string) error {
	return stale(t.q.ActivateZone(ctx, sqlc.ActivateZoneParams{ID: id, Expected: expected, Now: ts(now),
		ActorID: pgtype.Text{String: actorID, Valid: true}}))
}

// Deactivate moves an active zone back to a draft.
func (t *ZoneTx) Deactivate(ctx context.Context, id string, expected Version, now time.Time) error {
	return stale(t.q.DeactivateZone(ctx, sqlc.DeactivateZoneParams{ID: id, Expected: expected, Now: ts(now)}))
}

// Retire moves a zone to RETIRED.
func (t *ZoneTx) Retire(ctx context.Context, id string, expected Version, now time.Time, actorID string) error {
	return stale(t.q.RetireZone(ctx, sqlc.RetireZoneParams{ID: id, Expected: expected, Now: ts(now),
		ActorID: pgtype.Text{String: actorID, Valid: true}}))
}

// DeleteDraft deletes a draft.
func (t *ZoneTx) DeleteDraft(ctx context.Context, id string, expected Version) error {
	return stale(t.q.DeleteDraftZone(ctx, sqlc.DeleteDraftZoneParams{ID: id, Expected: expected}))
}

// Snapshot is the row as JSON (without the generated geometry).
func (t *ZoneTx) Snapshot(ctx context.Context, id string) ([]byte, error) {
	return t.q.ZoneSnapshot(ctx, id)
}

// Revise appends a GeographyRevision (entityType OPERATIONAL_ZONE) and returns its id.
func (t *ZoneTx) Revise(ctx context.Context, e RevisionEntry, at time.Time) (string, error) {
	return t.q.InsertRevision(ctx, sqlc.InsertRevisionParams{EntityType: e.EntityType, EntityID: e.EntityID, Action: e.Action,
		Snapshot: e.Snapshot, Reason: pgtype.Text{String: e.Reason, Valid: e.Reason != ""}, ActorAdminID: e.ActorID,
		CreatedAt: ts(at)})
}

// Audit appends the AuditLog row (entityType OperationalZone).
func (t *ZoneTx) Audit(ctx context.Context, actorID, action, zoneID string, changes, metadata []byte, at time.Time) error {
	return t.q.InsertZoneAudit(ctx, sqlc.InsertZoneAuditParams{AdminUserID: pgtype.Text{String: actorID, Valid: true},
		Action: action, EntityID: pgtype.Text{String: zoneID, Valid: true}, Changes: changes, Metadata: metadata,
		CreatedAt: ts(at)})
}

// ---- what the area writes need to know about their zones ---------------------

// ZoneCounts is the area's zones (inside the area's write transaction).
func (t *AreaTx) ZoneCounts(ctx context.Context, areaID string) (ZoneCounts, error) {
	r, err := t.q.CountAreaZones(ctx, areaID)
	return ZoneCounts{r.Live, r.WithBoundary, r.Active, r.Every}, err
}

// ZonesOutside lists the area's non-retired zones that boundaries (GeoJSON)
// would not cover.
func (t *AreaTx) ZonesOutside(ctx context.Context, areaID string, boundaries []byte) ([]ZoneRef, error) {
	rows, err := t.q.ZonesOutsideBoundary(ctx, sqlc.ZonesOutsideBoundaryParams{Boundaries: string(boundaries), AreaID: areaID})
	if err != nil {
		return nil, mapAreaErr(err)
	}
	out := make([]ZoneRef, len(rows))
	for i, r := range rows {
		out[i] = ZoneRef{r.ID, r.Name}
	}
	return out, nil
}
