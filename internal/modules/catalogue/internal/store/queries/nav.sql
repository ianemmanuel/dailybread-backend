-- name: HasFlagged :one
-- The review queues of items, groups, add-ons and labels, of live merchants in the
-- countries. A draft is in no queue: its words are screened, and an admin is
-- asked about them once it is put on the menu.
SELECT EXISTS (
  SELECT 1 FROM "MerchantAccount" m
  WHERE m."deletedAt" IS NULL AND m."countryId" = ANY(@country_ids::text[]) AND (
    EXISTS (SELECT 1 FROM "MenuItem" i WHERE i."merchantId" = m."id" AND i."deletedAt" IS NULL AND i."status" <> 'DRAFT' AND i."reviewStatus" = 'FLAGGED')
    OR EXISTS (SELECT 1 FROM "ModifierGroup" g WHERE g."merchantId" = m."id" AND g."deletedAt" IS NULL AND g."reviewStatus" = 'FLAGGED')
    OR EXISTS (SELECT 1 FROM "AddOn" a WHERE a."merchantId" = m."id" AND a."archivedAt" IS NULL AND a."reviewStatus" = 'FLAGGED')
    OR EXISTS (SELECT 1 FROM "CatalogueMenu" n WHERE n."merchantId" = m."id" AND n."status" = 'PUBLISHED' AND n."reviewStatus" = 'FLAGGED')
    OR EXISTS (SELECT 1 FROM "MenuSection" s WHERE s."merchantId" = m."id" AND s."deletedAt" IS NULL AND s."reviewStatus" = 'FLAGGED'))
);
