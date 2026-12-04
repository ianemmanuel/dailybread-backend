package iam

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/store/sqlc"
)

// pgDirectory reads principals from Postgres. Every read is a fresh query:
// there is no cache, so a suspension or a revoked grant applies on the next
// request.
type pgDirectory struct{ q *sqlc.Queries }

// NewPostgresDirectory returns the Directory over db (a pool, or a transaction
// in tests).
func NewPostgresDirectory(db sqlc.DBTX) Directory { return pgDirectory{q: sqlc.New(db)} }

func (d pgDirectory) Admin(ctx context.Context, extID string) (*AdminRecord, error) {
	u, err := d.q.AdminByExternalAuthID(ctx, pgtype.Text{String: extID, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := &AdminRecord{
		ID: u.ID, Email: u.Email, Status: string(u.Status),
		RoleName: u.RoleName.String, HasRole: u.RoleName.Valid,
	}
	if u.RoleId.Valid {
		pool, err := d.q.AdminRolePool(ctx, u.RoleId.String)
		if err != nil {
			return nil, err
		}
		for _, p := range pool {
			rec.RolePool = append(rec.RolePool, PermissionRow{Key: PermissionKey(p.Key), IsActive: p.IsActive})
		}
	}
	grants, err := d.q.AdminGrants(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		rec.Grants = append(rec.Grants, PermissionRow{Key: PermissionKey(g.Key), IsActive: g.IsActive})
	}
	scopes, err := d.q.AdminScopes(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, s := range scopes {
		rec.Scopes = append(rec.Scopes, ScopeRow{
			ScopeType:     string(s.ScopeType),
			CountryID:     s.CountryId.String,
			CityID:        s.CityId.String,
			CityCountryID: s.CityCountryId.String,
			CityStatus:    string(s.CityStatus.GeoStatus),
		})
	}
	return rec, nil
}

func (d pgDirectory) MerchantUser(ctx context.Context, extID string) (*MerchantUserRecord, error) {
	u, err := d.q.MerchantUserByExternalAuthID(ctx, extID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := &MerchantUserRecord{
		ID: u.ID, Email: u.Email, IsActive: u.IsActive, IsDeleted: u.IsDeleted,
		IsBanned: u.IsBanned, BanReason: u.BanReason.String,
	}
	if u.BannedAt.Valid {
		t := u.BannedAt.Time
		rec.BannedAt = &t
	}
	return rec, nil
}

func (d pgDirectory) Customer(ctx context.Context, extID string) (*CustomerRecord, error) {
	c, err := d.q.CustomerByExternalAuthID(ctx, extID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &CustomerRecord{
		ID: c.ID, Email: c.Email, Status: string(c.Status),
		Deleted: c.DeletedAt.Valid, SuspensionReason: c.SuspensionReason.String,
	}, nil
}

// ActivePermissionKeys lists the database's active permission keys, for the
// test that pins GoPermissionKeys to the seed.
func ActivePermissionKeys(ctx context.Context, db sqlc.DBTX) ([]string, error) {
	return sqlc.New(db).ActivePermissionKeys(ctx)
}
