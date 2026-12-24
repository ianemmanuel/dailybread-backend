-- name: MerchantPayoutAccounts :many
-- Each merchant's usable payout accounts, the current one first (the default,
-- else the latest). TEMPORARY with the readiness copy: Express writes them.
SELECT "merchantId", "verificationStatus"::text AS "state"
FROM "MerchantPayoutAccount"
WHERE "merchantId" = ANY(@merchant_ids::text[]) AND "isActive" AND "deletedAt" IS NULL
ORDER BY "merchantId", "isDefault" DESC, "createdAt" DESC, "id";
