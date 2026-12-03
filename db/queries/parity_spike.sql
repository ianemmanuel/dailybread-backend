-- Parity spike (stage 6, step 3): proves sqlc + pgx handle the risky shapes of the
-- baseline. NOT product code. Delete when the first Go module adds real queries.

-- 1. Enum arrays + text[] (PaymentProvider).
-- name: SpikeInsertPaymentProvider :one
INSERT INTO "PaymentProvider" ("id", "code", "name", "capabilities", "methodTypes", "supportedCurrencies", "updatedAt")
VALUES ($1, $2, $3, $4, $5, $6, now())
RETURNING *;

-- name: SpikeGetPaymentProvider :one
SELECT * FROM "PaymentProvider" WHERE "id" = $1;

-- 2. Partial unique index as an ON CONFLICT arbiter (MenuItem_merchantId_name_live_key).
-- name: SpikeInsertMenuItemIfNameFree :execrows
INSERT INTO "MenuItem" ("id", "merchantId", "name", "basePriceMinor", "updatedAt")
VALUES ($1, $2, $3, $4, now())
ON CONFLICT ("merchantId", "name") WHERE "deletedAt" IS NULL DO NOTHING;

-- name: SpikeListLiveMenuItems :many
SELECT "id", "name", "reviewStatus" FROM "MenuItem"
WHERE "merchantId" = $1 AND "deletedAt" IS NULL
ORDER BY "position", "name";

-- 3. jsonb (ProviderWebhookEvent.payload).
-- name: SpikeInsertWebhookEvent :one
INSERT INTO "ProviderWebhookEvent" ("id", "provider", "providerEventId", "eventType", "payload")
VALUES ($1, $2, $3, $4, $5)
RETURNING "id", "status", "payload", "receivedAt";
