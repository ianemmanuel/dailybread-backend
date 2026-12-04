package domain

import (
	"context"
	"time"
)

// Directory is where IAM reads principals: one lookup per realm, by the Clerk
// user id. A missing principal is (nil, nil). New uses the Postgres directory;
// tests and the isolation matrix pass a fake.
type Directory interface {
	Admin(ctx context.Context, externalAuthID string) (*AdminRecord, error)
	MerchantUser(ctx context.Context, externalAuthID string) (*MerchantUserRecord, error)
	Customer(ctx context.Context, externalAuthID string) (*CustomerRecord, error)
}

// AdminRecord is an admin with everything its authority is computed from.
type AdminRecord struct {
	ID       string
	Email    string
	Status   string // AdminUserStatus: pending | invited | active | suspended | deactivated
	RoleName string
	HasRole  bool
	Profile  AdminProfile
	RolePool []PermissionRow // the role's pool, with each definition's isActive
	Grants   []PermissionRow // direct grants, in grant order
	Scopes   []ScopeRow      // every AdminUserScope row (the rule wants exactly one)
}

// AdminProfile is what the admin session shows besides authority.
type AdminProfile struct {
	FirstName       string
	MiddleName      *string
	LastName        string
	RoleDisplayName string // "" when the account has no role
}

// MerchantUserRecord is a merchant principal.
type MerchantUserRecord struct {
	ID        string
	Email     string
	IsActive  bool
	IsDeleted bool
	IsBanned  bool
	BanReason *string
	BannedAt  *time.Time
}

// CustomerRecord is a customer principal: only its identity and status.
type CustomerRecord struct {
	ID               string
	Email            string
	Status           string // ConsumerStatus: ACTIVE | SUSPENDED | DELETED
	Deleted          bool   // deletedAt is set
	SuspensionReason string
}
