-- name: HasFlaggedDish :one
-- hasFlaggedMealsForCountries (meals/services/moderation.service.ts): a live
-- dish awaiting a verdict, of a live merchant in one of the countries.
SELECT EXISTS (
  SELECT 1 FROM "MenuItem" d
  JOIN "MerchantAccount" m ON m."id" = d."merchantId"
  WHERE d."deletedAt" IS NULL AND d."reviewStatus" = 'FLAGGED'
    AND m."deletedAt" IS NULL AND m."countryId" = ANY(@country_ids::text[])
);
