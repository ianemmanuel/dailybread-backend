-- name: OffersOfMerchants :many
-- Every offer a merchant has, whatever state it is in: package offers says
-- whether one applies. What it targets is read with it.
SELECT d."id", d."merchantId", d."name", d."type"::text AS "type", d."percentBps", d."amountMinor", d."minSubtotalMinor", d."appliesToAllOutlets", d."appliesToAllItems",
  d."startsAt", d."endsAt", COALESCE(d."daysOfWeek"::text[], '{}')::text[] AS "daysOfWeek", d."startTime", d."endTime", d."isPaused", d."suspendedAt",
  d."budgetMinor", d."spentMinor", d."maxRedemptions", d."redemptionCount",
  ARRAY(SELECT o."outletId" FROM "DiscountOutlet" o WHERE o."discountId" = d."id" ORDER BY 1)::text[] AS "outlets",
  ARRAY(SELECT i."menuItemId" FROM "DiscountMenuItem" i WHERE i."discountId" = d."id" ORDER BY 1)::text[] AS "items"
FROM "Discount" d WHERE d."merchantId" = ANY(@merchant_ids::text[]) AND d."deletedAt" IS NULL
ORDER BY d."merchantId", d."startsAt", d."id";
