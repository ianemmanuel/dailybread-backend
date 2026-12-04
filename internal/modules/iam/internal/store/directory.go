// Package store is IAM's Postgres access (sqlc queries in store/queries).
package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/domain"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/store/sqlc"
)

// pgDirectory reads principals from Postgres. Every read is a fresh query:
// there is no cache, so a suspension or a revoked grant applies on the next
// request.
type pgDirectory struct{ q *sqlc.Queries }

// DB is what the store reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX

// NewDirectory is the Postgres Directory: the Express backend's Prisma
// statements, so rows come back in the order Express sees them.
func NewDirectory(db DB) domain.Directory { return pgDirectory{q: sqlc.New(db)} }

func (d pgDirectory) Admin(ctx context.Context, extID string) (*domain.AdminRecord, error) {
	u, err := d.q.AdminByExternalAuthID(ctx, pgtype.Text{String: extID, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := &domain.AdminRecord{
		ID: u.ID, Email: u.Email, Status: string(u.Status),
		Profile: domain.AdminProfile{FirstName: u.FirstName, LastName: u.LastName, MiddleName: textPtr(u.MiddleName)},
	}
	if u.RoleId.Valid {
		role, err := d.q.AdminRoleByID(ctx, u.RoleId.String)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			rec.RoleName, rec.HasRole, rec.Profile.RoleDisplayName = role.Name, true, role.DisplayName
			pool, err := d.q.AdminRolePool(ctx, role.ID)
			if err != nil {
				return nil, err
			}
			for _, p := range pool {
				rec.RolePool = append(rec.RolePool, domain.PermissionRow{Key: domain.PermissionKey(p.Key), IsActive: p.IsActive})
			}
		}
	}

	// Grants: the rows in the order Postgres yields them (see principals.sql),
	// then their definitions joined in memory, as Prisma does.
	grants, err := d.q.AdminGrantRows(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	if len(grants) > 0 {
		ids := make([]string, len(grants))
		for i, g := range grants {
			ids[i] = g.PermissionId
		}
		defs, err := d.q.AdminPermissionsByID(ctx, ids)
		if err != nil {
			return nil, err
		}
		byID := make(map[string]domain.PermissionRow, len(defs))
		for _, p := range defs {
			byID[p.ID] = domain.PermissionRow{Key: domain.PermissionKey(p.Key), IsActive: p.IsActive}
		}
		for _, g := range grants {
			if p, ok := byID[g.PermissionId]; ok {
				rec.Grants = append(rec.Grants, p)
			}
		}
	}

	scopes, err := d.q.AdminScopeRows(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	var cityIDs []string
	for _, s := range scopes {
		if s.CityId.Valid {
			cityIDs = append(cityIDs, s.CityId.String)
		}
	}
	cities := map[string]sqlc.CitiesByIDRow{}
	if len(cityIDs) > 0 {
		rows, err := d.q.CitiesByID(ctx, cityIDs)
		if err != nil {
			return nil, err
		}
		for _, c := range rows {
			cities[c.ID] = c
		}
	}
	for _, s := range scopes {
		row := domain.ScopeRow{ID: s.ID, ScopeType: string(s.ScopeType), CountryID: s.CountryId.String, CityID: s.CityId.String}
		if c, ok := cities[s.CityId.String]; ok && s.CityId.Valid {
			row.CityCountryID, row.CityStatus = c.CountryId, string(c.Status)
		}
		rec.Scopes = append(rec.Scopes, row)
	}
	return rec, nil
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func (d pgDirectory) MerchantUser(ctx context.Context, extID string) (*domain.MerchantUserRecord, error) {
	u, err := d.q.MerchantUserByExternalAuthID(ctx, extID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := &domain.MerchantUserRecord{
		ID: u.ID, Email: u.Email, IsActive: u.IsActive, IsDeleted: u.IsDeleted,
		IsBanned: u.IsBanned, BanReason: textPtr(u.BanReason),
	}
	if u.BannedAt.Valid {
		t := u.BannedAt.Time
		rec.BannedAt = &t
	}
	return rec, nil
}

func (d pgDirectory) Customer(ctx context.Context, extID string) (*domain.CustomerRecord, error) {
	c, err := d.q.CustomerByExternalAuthID(ctx, extID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &domain.CustomerRecord{
		ID: c.ID, Email: c.Email, Status: string(c.Status),
		Deleted: c.DeletedAt.Valid, SuspensionReason: c.SuspensionReason.String,
	}, nil
}

// ActivePermissionKeys lists the database's active permission keys, for the
// test that pins GoPermissionKeys to the seed.
func ActivePermissionKeys(ctx context.Context, db sqlc.DBTX) ([]string, error) {
	return sqlc.New(db).ActivePermissionKeys(ctx)
}
