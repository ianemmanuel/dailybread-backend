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

// Restriction is one GeographicRestriction row with its country and, for an
// area or zone target, the target's name and lifecycle.
type Restriction struct {
	ID, CountryID, CountryName, CountryCode string
	// OwnBoundaries is the restriction's own GeoJSON (target kind BOUNDARY);
	// EffectiveBoundaries is that, or the area's or zone's current one: read,
	// never stored (ADR-0003 §2.6).
	OwnBoundaries, EffectiveBoundaries   []byte
	AreaID, AreaName                     string // the area target
	AreaAuthorized, AreaRetired          bool
	ZoneID, ZoneName                     string // the zone target
	ZoneAreaID, ZoneAreaName             string
	ZoneActive, ZoneRetired              bool
	Category, Reason                     string
	BlocksRegistration, BlocksOrdering   bool
	BlocksPlatformDelivery               bool
	BlocksMerchantDelivery, BlocksPickup bool
	StartsAt                             time.Time
	EndsAt, LiftedAt                     *time.Time
	LiftedByID, LiftReason, CreatedByID  string
	CreatedAt                            time.Time
	UpdatedAt                            Version
}

// RestrictionFilter narrows a list inside the scope ("" = any). State is
// SCHEDULED, ACTIVE, EXPIRED or LIFTED, judged at Now; TargetKind is
// BOUNDARY, MARKETPLACE_AREA or OPERATIONAL_ZONE; AreaID matches a
// restriction on the area or on one of its zones.
type RestrictionFilter struct {
	CountryID, State, TargetKind, AreaID, ZoneID string
	Now                                          time.Time
}

// RestrictionLock is the locked row a modify or a lift decides on.
type RestrictionLock struct {
	UpdatedAt        Version
	StartsAt         time.Time
	EndsAt, LiftedAt *time.Time
}

// RestrictionTarget is an area or zone a new restriction points at, as the
// write transaction sees it (share-locked).
type RestrictionTarget struct {
	CountryID string
	Retired   bool // the target, or for a zone its area, is retired
}

// Restrictions reads and writes GeographicRestriction.
type Restrictions struct {
	q  *sqlc.Queries
	tx TxDB
}

// NewRestrictions reads through db and writes through it when it can open a
// transaction (a pool, or a transaction in tests).
func NewRestrictions(db DB) *Restrictions {
	s := &Restrictions{q: sqlc.New(db)}
	if t, ok := db.(TxDB); ok {
		s.tx = t
	}
	return s
}

func restrictionFrom(r sqlc.GetRestrictionRow) Restriction {
	return Restriction{ID: r.ID, CountryID: r.CountryId, CountryName: r.CountryName, CountryCode: r.CountryCode,
		OwnBoundaries: r.OwnBoundaries, EffectiveBoundaries: r.EffectiveBoundaries,
		AreaID: r.MarketplaceAreaId.String, AreaName: r.TargetAreaName.String,
		AreaAuthorized: r.TargetAreaAuthorizedAt.Valid && !r.TargetAreaRetiredAt.Valid, AreaRetired: r.TargetAreaRetiredAt.Valid,
		ZoneID: r.OperationalZoneId.String, ZoneName: r.TargetZoneName.String,
		ZoneAreaID: r.TargetZoneAreaId.String, ZoneAreaName: r.TargetZoneAreaName.String,
		ZoneActive: r.TargetZoneActivatedAt.Valid && !r.TargetZoneRetiredAt.Valid, ZoneRetired: r.TargetZoneRetiredAt.Valid,
		Category: r.Category, Reason: r.Reason,
		BlocksRegistration: r.BlocksRegistration, BlocksOrdering: r.BlocksOrdering, BlocksPlatformDelivery: r.BlocksPlatformDelivery,
		BlocksMerchantDelivery: r.BlocksMerchantDelivery, BlocksPickup: r.BlocksPickup,
		StartsAt: r.StartsAt.Time.UTC(), EndsAt: tptr(r.EndsAt), LiftedAt: tptr(r.LiftedAt),
		LiftedByID: r.LiftedById.String, LiftReason: r.LiftReason.String, CreatedByID: r.CreatedById.String,
		CreatedAt: r.CreatedAt.Time.UTC(), UpdatedAt: r.UpdatedAt}
}

// List is every restriction the scope sees, narrowed by f.
func (s *Restrictions) List(ctx context.Context, sc Scope, f RestrictionFilter) ([]Restriction, error) {
	sc = scopeArgs(sc)
	ids := sc.CountryIDs
	rows, err := s.q.ListRestrictions(ctx, sqlc.ListRestrictionsParams{ScopeGlobal: sc.Global, ScopeCountryIds: ids, ScopeAreaIds: sc.AreaIDs,
		CountryID: f.CountryID, TargetKind: f.TargetKind, AreaID: f.AreaID, ZoneID: f.ZoneID, State: f.State, Now: ts(f.Now)})
	if err != nil {
		return nil, err
	}
	out := make([]Restriction, len(rows))
	for i, r := range rows {
		out[i] = restrictionFrom(sqlc.GetRestrictionRow(r))
	}
	return out, nil
}

// Get is one restriction by id (database.ErrNotFound when there is none).
func (s *Restrictions) Get(ctx context.Context, id string) (Restriction, error) {
	r, err := s.q.GetRestriction(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Restriction{}, database.ErrNotFound
	}
	if err != nil {
		return Restriction{}, err
	}
	return restrictionFrom(r), nil
}

// Country is a country by id (database.ErrNotFound).
func (s *Restrictions) Country(ctx context.Context, id string) (AreaCountry, error) {
	r, err := s.q.GetAreaCountry(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return AreaCountry{}, database.ErrNotFound
	}
	return AreaCountry{ID: r.ID, Name: r.Name, Code: r.Code}, err
}

// Area is the area a restriction would target, for scope checks, without
// locking it (database.ErrNotFound).
func (s *Restrictions) Area(ctx context.Context, id string) (string, error) {
	r, err := s.q.GetArea(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", database.ErrNotFound
	}
	return r.CountryId, err
}

// Zone is the zone a restriction would target, for scope checks, without
// locking it: its country (the area's) (database.ErrNotFound).
func (s *Restrictions) Zone(ctx context.Context, id string) (string, error) {
	r, err := s.q.GetZone(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", database.ErrNotFound
	}
	return r.CountryId, err
}

// Revisions is a restriction's history, newest first.
func (s *Restrictions) Revisions(ctx context.Context, entityID string) ([]Revision, error) {
	rows, err := s.q.ListRevisions(ctx, sqlc.ListRevisionsParams{EntityType: "RESTRICTION", EntityID: entityID})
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

// RestrictionTx is one restriction write's transaction.
type RestrictionTx struct {
	Tx pgx.Tx // for outbox.Enqueue
	q  *sqlc.Queries
}

// Write runs fn in one transaction: the change, its GeographyRevision, its
// AuditLog row and its outbox message commit or roll back together.
func (s *Restrictions) Write(ctx context.Context, fn func(tx *RestrictionTx) error) error {
	if s.tx == nil {
		return errors.New("geography: the restriction store was built without a transaction-capable DB")
	}
	return mapRestrictionErr(database.WithTx(ctx, s.tx, func(tx pgx.Tx) error {
		return fn(&RestrictionTx{Tx: tx, q: sqlc.New(tx)})
	}))
}

func mapRestrictionErr(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == "23514" && (pg.ConstraintName == "GeographicRestriction_geom_valid_check" ||
		pg.ConstraintName == "GeographicRestriction_boundaries_type_check"):
		return ErrBadGeometry
	case pg.Code == "XX000" || pg.Code == "22023":
		return ErrBadGeometry
	}
	return err
}

// Lock locks the restriction row until the transaction ends and returns it
// as it is now (database.ErrNotFound when there is none).
func (t *RestrictionTx) Lock(ctx context.Context, id string) (RestrictionLock, error) {
	r, err := t.q.LockRestriction(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return RestrictionLock{}, database.ErrNotFound
	}
	if err != nil {
		return RestrictionLock{}, err
	}
	return RestrictionLock{UpdatedAt: r.UpdatedAt, StartsAt: r.StartsAt.Time.UTC(), EndsAt: tptr(r.EndsAt), LiftedAt: tptr(r.LiftedAt)}, nil
}

// ShareLockArea share-locks the area a new restriction targets
// (database.ErrNotFound when there is none).
func (t *RestrictionTx) ShareLockArea(ctx context.Context, id string) (RestrictionTarget, error) {
	r, err := t.q.ShareLockAreaTarget(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return RestrictionTarget{}, database.ErrNotFound
	}
	return RestrictionTarget{CountryID: r.CountryId, Retired: r.RetiredAt.Valid}, err
}

// ShareLockZone share-locks the zone a new restriction targets.
func (t *RestrictionTx) ShareLockZone(ctx context.Context, id string) (RestrictionTarget, error) {
	r, err := t.q.ShareLockZoneTarget(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return RestrictionTarget{}, database.ErrNotFound
	}
	return RestrictionTarget{CountryID: r.CountryId, Retired: r.RetiredAt.Valid || r.AreaRetiredAt.Valid}, err
}

// CheckGeometry reports whether boundaries (GeoJSON) is a valid geometry.
func (t *RestrictionTx) CheckGeometry(ctx context.Context, boundaries []byte) (bool, string, error) {
	r, err := t.q.CheckGeometry(ctx, string(boundaries))
	if err != nil {
		return false, "", mapRestrictionErr(err)
	}
	return r.Valid, r.Reason, nil
}

// RestrictionColumns are a restriction's writable columns: a create's, and
// an update's whole new value.
type RestrictionColumns struct {
	CountryID                                      string
	Boundaries                                     []byte // GeoJSON; nil unless the target is an own boundary
	AreaID, ZoneID                                 string // at most one; "" = none
	Category, Reason                               string
	BlocksRegistration, BlocksOrdering             bool
	BlocksPlatformDelivery, BlocksMerchantDelivery bool
	BlocksPickup                                   bool
	StartsAt                                       time.Time
	EndsAt                                         *time.Time
	CreatedByID                                    string
}

func optText(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func optTs(t *time.Time) pgtype.Timestamp {
	if t == nil {
		return pgtype.Timestamp{}
	}
	return ts(*t)
}

// Insert creates a restriction and returns its id.
func (t *RestrictionTx) Insert(ctx context.Context, c RestrictionColumns, now time.Time) (string, error) {
	id, err := t.q.InsertRestriction(ctx, sqlc.InsertRestrictionParams{CountryID: c.CountryID, Boundaries: c.Boundaries,
		MarketplaceAreaID: optText(c.AreaID), OperationalZoneID: optText(c.ZoneID), Category: c.Category, Reason: c.Reason,
		BlocksRegistration: c.BlocksRegistration, BlocksOrdering: c.BlocksOrdering, BlocksPlatformDelivery: c.BlocksPlatformDelivery,
		BlocksMerchantDelivery: c.BlocksMerchantDelivery, BlocksPickup: c.BlocksPickup,
		StartsAt: ts(c.StartsAt), EndsAt: optTs(c.EndsAt), CreatedByID: optText(c.CreatedByID), Now: ts(now)})
	return id, mapRestrictionErr(err)
}

// Update writes a restriction that is neither lifted nor expired at now.
func (t *RestrictionTx) Update(ctx context.Context, id string, expected Version, now time.Time, c RestrictionColumns) error {
	return mapRestrictionErr(stale(t.q.UpdateRestriction(ctx, sqlc.UpdateRestrictionParams{ID: id, Expected: expected, Now: ts(now),
		Boundaries: c.Boundaries, Category: c.Category, Reason: c.Reason,
		BlocksRegistration: c.BlocksRegistration, BlocksOrdering: c.BlocksOrdering, BlocksPlatformDelivery: c.BlocksPlatformDelivery,
		BlocksMerchantDelivery: c.BlocksMerchantDelivery, BlocksPickup: c.BlocksPickup,
		StartsAt: ts(c.StartsAt), EndsAt: optTs(c.EndsAt)})))
}

// Lift lifts a restriction that is neither lifted nor expired at now.
func (t *RestrictionTx) Lift(ctx context.Context, id string, expected Version, now time.Time, actorID, reason string) error {
	return stale(t.q.LiftRestriction(ctx, sqlc.LiftRestrictionParams{ID: id, Expected: expected, Now: ts(now),
		ActorID: optText(actorID), LiftReason: optText(reason)}))
}

// Snapshot is the row as JSON (without the generated geometry).
func (t *RestrictionTx) Snapshot(ctx context.Context, id string) ([]byte, error) {
	return t.q.RestrictionSnapshot(ctx, id)
}

// Revise appends a GeographyRevision (entityType RESTRICTION) and returns its id.
func (t *RestrictionTx) Revise(ctx context.Context, e RevisionEntry, at time.Time) (string, error) {
	return t.q.InsertRevision(ctx, sqlc.InsertRevisionParams{EntityType: e.EntityType, EntityID: e.EntityID, Action: e.Action,
		Snapshot: e.Snapshot, Reason: optText(e.Reason), ActorAdminID: e.ActorID, CreatedAt: ts(at)})
}

// Audit appends the AuditLog row (entityType GeographicRestriction).
func (t *RestrictionTx) Audit(ctx context.Context, actorID, action, id string, changes, metadata []byte, at time.Time) error {
	return t.q.InsertRestrictionAudit(ctx, sqlc.InsertRestrictionAuditParams{AdminUserID: optText(actorID),
		Action: action, EntityID: optText(id), Changes: changes, Metadata: metadata, CreatedAt: ts(at)})
}

// ---- what the area and zone deletes need to know about restrictions ---------

// RestrictionsOfZone counts the restrictions of any state that target a zone.
func (t *ZoneTx) RestrictionsOfZone(ctx context.Context, zoneID string) (int64, error) {
	return t.q.CountRestrictionsOfZone(ctx, optText(zoneID))
}

// RestrictionsOfArea counts the restrictions of any state that target an area.
func (t *AreaTx) RestrictionsOfArea(ctx context.Context, areaID string) (int64, error) {
	return t.q.CountRestrictionsOfArea(ctx, optText(areaID))
}
