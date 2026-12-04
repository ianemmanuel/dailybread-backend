package admin

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store"
	"github.com/ianemmanuel/dailybread-backend/internal/modules/iam/internal/core/store/sqlc"
)

// pgDirectory reads admins from Postgres (queries/admin.sql). Every read is a
// fresh query: there is no cache, so a suspension or a revoked grant applies
// on the next request.
type pgDirectory struct{ q *sqlc.Queries }

// NewDirectory is the Postgres Directory: the Express backend's Prisma
// statements, so rows come back in the order Express sees them.
func NewDirectory(db store.DB) Directory { return pgDirectory{q: sqlc.New(db)} }

func (d pgDirectory) Admin(ctx context.Context, extID string) (*Record, error) {
	u, err := d.q.AdminByExternalAuthID(ctx, pgtype.Text{String: extID, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := &Record{
		ID: u.ID, Email: u.Email, Status: string(u.Status),
		Profile: Profile{FirstName: u.FirstName, LastName: u.LastName, MiddleName: store.TextPtr(u.MiddleName)},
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
				rec.RolePool = append(rec.RolePool, PermissionRow{Key: PermissionKey(p.Key), IsActive: p.IsActive})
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
		byID := make(map[string]PermissionRow, len(defs))
		for _, p := range defs {
			byID[p.ID] = PermissionRow{Key: PermissionKey(p.Key), IsActive: p.IsActive}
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
		row := ScopeRow{ID: s.ID, ScopeType: string(s.ScopeType), CountryID: s.CountryId.String, CityID: s.CityId.String}
		if c, ok := cities[s.CityId.String]; ok && s.CityId.Valid {
			row.CityCountryID, row.CityStatus = c.CountryId, string(c.Status)
		}
		rec.Scopes = append(rec.Scopes, row)
	}
	return rec, nil
}

// ActivePermissionKeys lists the database's active permission keys, for the
// test that pins GoPermissionKeys to the seed.
func ActivePermissionKeys(ctx context.Context, db store.DB) ([]string, error) {
	return sqlc.New(db).ActivePermissionKeys(ctx)
}
