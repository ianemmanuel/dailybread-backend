-- name: SellableListings :many
-- What is listable (architecture §11.2), counted per outlet: an offering and its
-- item that a customer could be shown. The Express backend holds the same rule
-- for the storefront (modules/meals/lib/visibility.ts); rules.Blockers explains
-- it. "isAvailable" is not in it: sold out for today is still sold here. An
-- add-on never is: only that choice is withheld. Combos are left out until
-- customers can order one (menu PLAN, Part 3).
SELECT l."outletId", count(*)::int AS "listings"
FROM "Meal" l
JOIN "MenuItem" d ON d."id" = l."menuItemId"
WHERE l."outletId" = ANY(@outlet_ids::text[])
  AND l."deletedAt" IS NULL AND l."adminStatus" = 'ACTIVE' AND l."adminHiddenAt" IS NULL
  AND d."deletedAt" IS NULL AND d."status" = 'ACTIVE' AND d."adminStatus" = 'ACTIVE' AND d."reviewStatus" IN ('AUTO_APPROVED', 'MANUALLY_APPROVED')
  AND NOT d."isCombo"
  AND NOT EXISTS (
    SELECT 1 FROM "MenuItemModifierGroup" x JOIN "ModifierGroup" g ON g."id" = x."groupId"
    WHERE x."menuItemId" = d."id" AND g."deletedAt" IS NULL AND g."reviewStatus" NOT IN ('AUTO_APPROVED', 'MANUALLY_APPROVED')
  )
GROUP BY l."outletId";

-- name: OutletCuisines :many
-- The cuisines of the dishes listed at each outlet; combos are not listed yet.
SELECT DISTINCT m."outletId", c."cuisineId"
FROM "Meal" m JOIN "MenuItemCuisine" c ON c."menuItemId" = m."menuItemId"
WHERE m."outletId" = ANY(@outlet_ids::text[]) AND m."deletedAt" IS NULL AND NOT EXISTS (SELECT 1 FROM "MenuItem" i WHERE i."id" = m."menuItemId" AND i."isCombo")
ORDER BY 1, 2;
