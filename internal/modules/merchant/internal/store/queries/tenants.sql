-- name: MerchantAccountsOwnedBy :many
-- Which merchants a merchant principal may act for (Go ADR-0002 §2.6).
-- Today: the account it owns, through MerchantAccount.userId. Read-only.
SELECT "id"
FROM "MerchantAccount"
WHERE "userId" = $1 AND "deletedAt" IS NULL
ORDER BY "createdAt", "id";
