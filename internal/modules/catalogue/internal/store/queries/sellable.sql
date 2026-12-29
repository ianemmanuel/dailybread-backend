-- name: ListableOfferings :many
-- What is listable (menu architecture §11.2): the offerings of each outlet a
-- customer could be shown. This is the one place that decides it; counts,
-- cuisines, feeds, an outlet's page and a quote all read it, and rules.Blockers
-- explains it (held equal by TestBlockersExplainListable). It never looks at a
-- clock: sold out for today, or outside the hours of its menus, is still sold here.
WITH "live" AS (
  -- Offered, and cleared by the platform with every group it needs. An add-on is
  -- not asked about: only that choice is withheld.
  SELECT l."id", l."outletId", l."menuItemId", d."isCombo", COALESCE(l."sectionId", d."sectionId") AS "section"
  FROM "Meal" l
  JOIN "MenuItem" d ON d."id" = l."menuItemId"
  WHERE l."outletId" = ANY(@outlet_ids::text[])
    AND l."deletedAt" IS NULL AND l."adminStatus" = 'ACTIVE' AND l."adminHiddenAt" IS NULL
    AND d."deletedAt" IS NULL AND d."status" = 'ACTIVE' AND d."adminStatus" = 'ACTIVE' AND d."reviewStatus" IN ('AUTO_APPROVED', 'MANUALLY_APPROVED')
    AND NOT EXISTS (
      SELECT 1 FROM "MenuItemModifierGroup" x JOIN "ModifierGroup" g ON g."id" = x."groupId"
      WHERE x."menuItemId" = d."id" AND g."deletedAt" IS NULL AND g."reviewStatus" NOT IN ('AUTO_APPROVED', 'MANUALLY_APPROVED')
    )
)
SELECT v."outletId", array_agg(v."id" ORDER BY v."id")::text[] AS "offerings"
FROM "live" v
WHERE NOT EXISTS (SELECT 1 FROM "OutletSection" x WHERE x."outletId" = v."outletId" AND x."sectionId" = v."section" AND x."isHidden")
  -- An outlet that never published a menu sells everything it offers.
  AND (NOT EXISTS (SELECT 1 FROM "OutletCatalogue" c WHERE c."outletId" = v."outletId")
    OR EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" o JOIN "CatalogueMenu" m ON m."id" = o."menuId" JOIN "CatalogueMenuItem" i ON i."menuId" = m."id"
      WHERE o."outletId" = v."outletId" AND m."status" = 'PUBLISHED' AND i."menuItemId" = v."menuItemId"))
  -- A combo: from every compulsory part, something this outlet sells. A component
  -- need not be on a menu by itself.
  AND (NOT v."isCombo" OR (EXISTS (SELECT 1 FROM "ComboSlot" s WHERE s."comboId" = v."menuItemId")
    AND NOT EXISTS (SELECT 1 FROM "ComboSlot" s WHERE s."comboId" = v."menuItemId" AND s."isRequired"
      AND NOT EXISTS (SELECT 1 FROM "ComboSlotItem" p JOIN "live" c ON c."menuItemId" = p."menuItemId" AND c."outletId" = v."outletId" WHERE p."slotId" = s."id"))))
GROUP BY v."outletId";

-- name: CuisinesOfOfferings :many
SELECT DISTINCT m."outletId", c."cuisineId"
FROM "Meal" m JOIN "MenuItemCuisine" c ON c."menuItemId" = m."menuItemId"
WHERE m."id" = ANY(@offering_ids::text[])
ORDER BY 1, 2;

-- name: OfferingPlacement :many
-- What the menus and the sections of its outlet say of an offering, for
-- rules.Blockers.
SELECT l."id",
  EXISTS (SELECT 1 FROM "OutletSection" x WHERE x."outletId" = l."outletId" AND x."sectionId" = COALESCE(l."sectionId", d."sectionId") AND x."isHidden") AS "sectionHidden",
  (EXISTS (SELECT 1 FROM "OutletCatalogue" c WHERE c."outletId" = l."outletId")
    AND NOT EXISTS (SELECT 1 FROM "CatalogueMenuOutlet" o JOIN "CatalogueMenu" m ON m."id" = o."menuId" JOIN "CatalogueMenuItem" i ON i."menuId" = m."id"
      WHERE o."outletId" = l."outletId" AND m."status" = 'PUBLISHED' AND i."menuItemId" = l."menuItemId"))::boolean AS "offMenu"
FROM "Meal" l JOIN "MenuItem" d ON d."id" = l."menuItemId" WHERE l."id" = ANY(@offering_ids::text[]);

-- name: GovernedOutlets :many
-- The outlets whose published menus say what they sell.
SELECT "outletId" FROM "OutletCatalogue" WHERE "outletId" = ANY(@outlet_ids::text[]) ORDER BY 1;

-- name: GovernOutlets :many
-- From the first menu an outlet publishes; the ones that are new to it.
INSERT INTO "OutletCatalogue" ("outletId", "merchantId", "menusSince", "createdAt", "updatedAt")
SELECT o."outletId", o."merchantId", @now, @now, @now FROM "CatalogueMenuOutlet" o WHERE o."menuId" = @menu_id
ON CONFLICT ("outletId") DO NOTHING RETURNING "outletId";

-- name: PublishedMenusAt :many
SELECT o."outletId", o."alwaysOn" AS "ownAlwaysOn", sqlc.embed(m)
FROM "CatalogueMenuOutlet" o JOIN "CatalogueMenu" m ON m."id" = o."menuId"
WHERE o."outletId" = ANY(@outlet_ids::text[]) AND m."status" = 'PUBLISHED' ORDER BY o."outletId", lower(m."name"), m."id";

-- name: ItemIDsOfMenus :many
SELECT "menuId", "menuItemId" FROM "CatalogueMenuItem" WHERE "menuId" = ANY(@menu_ids::text[]);

-- name: OfferingsByID :many
SELECT * FROM "Meal" WHERE "id" = ANY(@ids::text[]) AND "deletedAt" IS NULL;

-- name: NamesOfOfferings :many
SELECT l."id", l."menuItemId", d."name" FROM "Meal" l JOIN "MenuItem" d ON d."id" = l."menuItemId" WHERE l."id" = ANY(@offering_ids::text[]);
