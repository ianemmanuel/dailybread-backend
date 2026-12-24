-- name: SellableListings :many
-- The Express backend's SELLABLE_MEAL_WHERE (modules/meals/lib/visibility.ts),
-- counted per outlet: a listing and its dish that a customer could be shown.
-- "isAvailable" is not in it: a dish sold out for today is still sold here.
-- TEMPORARY: Express owns the rule until Meals moves to Go.
SELECT l."outletId", count(*)::int AS "listings"
FROM "Meal" l
JOIN "MenuItem" d ON d."id" = l."menuItemId"
WHERE l."outletId" = ANY(@outlet_ids::text[])
  AND l."deletedAt" IS NULL AND l."adminStatus" = 'ACTIVE' AND l."adminHiddenAt" IS NULL
  AND d."deletedAt" IS NULL AND NOT d."isArchived" AND d."adminStatus" = 'ACTIVE' AND d."reviewStatus" IN ('AUTO_APPROVED', 'MANUALLY_APPROVED')
  AND NOT EXISTS (
    SELECT 1 FROM "MenuItemModifierGroup" x JOIN "ModifierGroup" g ON g."id" = x."groupId"
    WHERE x."menuItemId" = d."id" AND g."deletedAt" IS NULL AND g."reviewStatus" NOT IN ('AUTO_APPROVED', 'MANUALLY_APPROVED')
  )
GROUP BY l."outletId";

-- name: OutletCuisines :many
-- The cuisines of the dishes listed at each outlet.
SELECT DISTINCT m."outletId", c."cuisineId"
FROM "Meal" m JOIN "MenuItemCuisine" c ON c."menuItemId" = m."menuItemId"
WHERE m."outletId" = ANY(@outlet_ids::text[]) AND m."deletedAt" IS NULL
ORDER BY 1, 2;
