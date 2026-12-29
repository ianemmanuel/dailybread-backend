-- name: TaxConfig :one
SELECT "pricesIncludeTax", COALESCE("taxName", '')::text AS "taxName", "taxRemittedBy"::text AS "taxRemittedBy" FROM "CountryTaxConfig" WHERE "countryId" = @country_id;

-- name: TaxRates :many
-- Every active rate. A deleted category keeps rating the items that still name it.
SELECT r."taxCategoryId", r."rateBps", r."isStandard", c."name", COALESCE(c."description", '')::text AS "description", (c."deletedAt" IS NULL)::boolean AS "offered"
FROM "CountryTaxRate" r JOIN "TaxCategory" c ON c."id" = r."taxCategoryId"
WHERE r."countryId" = @country_id AND r."status" = 'ACTIVE'
ORDER BY r."isStandard" DESC, c."name", c."id";
