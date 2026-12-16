// Package store is Geography's reads and writes over its own tables (sqlc
// queries in store/queries): countries, marketplace areas, operational zones,
// restrictions, the policy facts and the customer market list.
package store

import "github.com/ianemmanuel/dailybread-backend/internal/modules/geography/internal/store/sqlc"

// DB is what the module reads through: a pool, a connection or a transaction.
type DB = sqlc.DBTX
