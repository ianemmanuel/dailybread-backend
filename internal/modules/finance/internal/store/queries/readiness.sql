-- TEMPORARY (Go ADR-0003 decision 10): the reads behind the read-only finance
-- readiness copy, the statements loadReadinessInputs
-- (finance.readiness.service.ts) sends. Removed with that copy.

-- name: CountryCurrencyCode :one
SELECT "currencyCode" FROM "Country" WHERE "id" = @country_id;

-- name: FinancialConfig :one
SELECT "status"::text AS "status", "currencyCode", "collectionsEnabled", "payoutsEnabled",
       "bankVerificationMode"::text AS "bankVerificationMode", "bankVerificationProviderAccountId"
FROM "CountryFinancialConfig"
WHERE "countryId" = @country_id;

-- name: CurrencyStatus :one
SELECT "status"::text FROM "Currency" WHERE "code" = @code;

-- name: ActiveCountryPaymentMethods :many
-- The base table alone, without ORDER BY, as Prisma reads it: the first
-- capability-matched method decides which unhealthy account is reported, so
-- the order must be the one Express sees.
SELECT "direction"::text AS "direction", "paymentMethodId", "countryProviderAccountId"
FROM "CountryPaymentMethod"
WHERE "countryId" = @country_id AND "status" = 'ACTIVE';

-- name: PaymentMethodTypes :many
SELECT "id", "type"::text AS "type" FROM "PaymentMethod" WHERE "id" = ANY(@ids::text[]);

-- name: ProviderAccounts :many
SELECT a."id", a."status"::text AS "status", a."environment"::text AS "environment", a."secretAlias",
       COALESCE(a."enabledCapabilities"::text[], '{}')::text[] AS "enabledCapabilities",
       p."code" AS "providerCode", p."status"::text AS "providerStatus"
FROM "CountryProviderAccount" a
JOIN "PaymentProvider" p ON p."id" = a."paymentProviderId"
WHERE a."id" = ANY(@ids::text[]);

-- name: ActivePaymentMethodCounts :many
-- getCountryChecklistCounts' two CountryPaymentMethod counts.
SELECT "direction"::text AS "direction", count(*)::int AS "count"
FROM "CountryPaymentMethod"
WHERE "countryId" = @country_id AND "status" = 'ACTIVE'
GROUP BY "direction";
