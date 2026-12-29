-- Cuisines and dietary tags: two lists with one shape, except for a cuisine's
-- picture. "kind" is CUISINE or DIETARY_TAG.

-- name: Tags :many
-- country_id '' is no country in view: then enabled is false, and availability
-- says nothing.
WITH t AS (
  SELECT 'CUISINE'::text AS "kind", c."id", c."code", c."slug", c."name", c."description", c."status", c."updatedAt", c."createdAt",
         c."imageKey", c."imageWidth", c."imageHeight", c."imageBlurDataUrl", c."imageAlt"
  FROM "Cuisine" c WHERE c."deletedAt" IS NULL
  UNION ALL
  SELECT 'DIETARY_TAG', d."id", d."code", d."slug", d."name", d."description", d."status", d."updatedAt", d."createdAt", NULL, NULL, NULL, NULL, NULL
  FROM "DietaryTag" d WHERE d."deletedAt" IS NULL
), l AS (
  SELECT x."cuisineId" AS "tagId", x."countryId" FROM "CuisineCountry" x WHERE x."status" = 'ACTIVE'
  UNION ALL
  SELECT y."dietaryTagId", y."countryId" FROM "DietaryTagCountry" y WHERE y."status" = 'ACTIVE'
)
SELECT t.*, (SELECT count(*) FROM l WHERE l."tagId" = t."id")::int AS "countries",
       EXISTS (SELECT 1 FROM l WHERE l."tagId" = t."id" AND l."countryId" = @country_id::text) AS "enabled",
       count(*) OVER () AS "total"
FROM t
WHERE t."kind" = @kind::text
  AND (@id::text = '' OR t."id" = @id)
  AND (@status::text = '' OR t."status"::text = @status)
  AND (@availability::text = '' OR (@availability = 'ENABLED') = EXISTS (SELECT 1 FROM l WHERE l."tagId" = t."id" AND l."countryId" = @country_id::text))
  AND (@search::text = '' OR t."name" ILIKE '%' || @search || '%' OR t."code" ILIKE '%' || @search || '%')
ORDER BY t."name", t."id"
LIMIT @page_size OFFSET @page_offset;

-- name: TagTotals :one
-- Of the whole list, whatever is being searched: how many a country could offer,
-- and how many it does.
WITH t AS (
  SELECT 'CUISINE'::text AS "kind", c."id" FROM "Cuisine" c WHERE c."deletedAt" IS NULL AND c."status" = 'ACTIVE'
  UNION ALL SELECT 'DIETARY_TAG', d."id" FROM "DietaryTag" d WHERE d."deletedAt" IS NULL AND d."status" = 'ACTIVE'
), l AS (
  SELECT x."cuisineId" AS "tagId", x."countryId" FROM "CuisineCountry" x WHERE x."status" = 'ACTIVE'
  UNION ALL SELECT y."dietaryTagId", y."countryId" FROM "DietaryTagCountry" y WHERE y."status" = 'ACTIVE'
)
SELECT count(*)::int AS "active", (count(*) FILTER (WHERE EXISTS (SELECT 1 FROM l WHERE l."tagId" = t."id" AND l."countryId" = @country_id::text)))::int AS "enabled"
FROM t WHERE t."kind" = @kind::text;

-- name: TagCountries :many
SELECT x."countryId" FROM "CuisineCountry" x WHERE x."cuisineId" = @id::text AND x."status" = 'ACTIVE'
UNION ALL SELECT y."countryId" FROM "DietaryTagCountry" y WHERE y."dietaryTagId" = @id::text AND y."status" = 'ACTIVE';

-- name: TagCodes :many
-- What a new entry may not be called.
SELECT "code", "slug" FROM "Cuisine" WHERE @kind::text = 'CUISINE'
UNION ALL SELECT "code", "slug" FROM "DietaryTag" WHERE @kind::text = 'DIETARY_TAG';

-- name: LockTagCodes :exec
SELECT pg_advisory_xact_lock(hashtext('catalogue:food-tags'));

-- name: InsertCuisine :one
INSERT INTO "Cuisine" ("code", "slug", "name", "description", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@code, @slug, @name, sqlc.narg(description), @admin_id::text, @now, @now) RETURNING "id";

-- name: InsertDietaryTag :one
INSERT INTO "DietaryTag" ("code", "slug", "name", "description", "createdByAdminId", "createdAt", "updatedAt")
VALUES (@code, @slug, @name, sqlc.narg(description), @admin_id::text, @now, @now) RETURNING "id";

-- name: CuisineForUpdate :one
SELECT * FROM "Cuisine" WHERE "id" = @id AND "deletedAt" IS NULL FOR UPDATE;

-- name: DietaryTagForUpdate :one
SELECT * FROM "DietaryTag" WHERE "id" = @id AND "deletedAt" IS NULL FOR UPDATE;

-- name: UpdateCuisine :exec
-- Its code and its slug are for good: an address, once given out, keeps working.
UPDATE "Cuisine" SET "name" = @name, "description" = sqlc.narg(description), "status" = @status,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: UpdateDietaryTag :exec
UPDATE "DietaryTag" SET "name" = @name, "description" = sqlc.narg(description), "status" = @status,
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: SetCuisineImage :exec
UPDATE "Cuisine" SET "imageKey" = sqlc.narg(image_key), "originalImageKey" = sqlc.narg(original_image_key), "imageWidth" = sqlc.narg(width),
  "imageHeight" = sqlc.narg(height), "imageBlurDataUrl" = sqlc.narg(blur), "imageAlt" = sqlc.narg(alt),
  "updatedAt" = GREATEST(@now, "updatedAt" + interval '1 millisecond') WHERE "id" = @id;

-- name: OfferCuisines :many
-- A country's row is switched, never deleted: it says who first offered it.
INSERT INTO "CuisineCountry" ("countryId", "cuisineId", "createdByAdminId", "createdAt", "updatedAt")
SELECT @country_id, c."id", @admin_id::text, @now, @now FROM "Cuisine" c
WHERE c."status" = 'ACTIVE' AND c."deletedAt" IS NULL AND (@id::text = '' OR c."id" = @id)
ON CONFLICT ("countryId", "cuisineId") DO UPDATE SET "status" = 'ACTIVE', "updatedAt" = excluded."updatedAt" WHERE "CuisineCountry"."status" <> 'ACTIVE'
RETURNING "id";

-- name: OfferDietaryTags :many
INSERT INTO "DietaryTagCountry" ("countryId", "dietaryTagId", "createdByAdminId", "createdAt", "updatedAt")
SELECT @country_id, d."id", @admin_id::text, @now, @now FROM "DietaryTag" d
WHERE d."status" = 'ACTIVE' AND d."deletedAt" IS NULL AND (@id::text = '' OR d."id" = @id)
ON CONFLICT ("countryId", "dietaryTagId") DO UPDATE SET "status" = 'ACTIVE', "updatedAt" = excluded."updatedAt" WHERE "DietaryTagCountry"."status" <> 'ACTIVE'
RETURNING "id";

-- name: WithdrawCuisines :many
UPDATE "CuisineCountry" SET "status" = 'INACTIVE', "updatedAt" = @now
WHERE "countryId" = @country_id AND "status" = 'ACTIVE' AND (@id::text = '' OR "cuisineId" = @id) RETURNING "id";

-- name: WithdrawDietaryTags :many
UPDATE "DietaryTagCountry" SET "status" = 'INACTIVE', "updatedAt" = @now
WHERE "countryId" = @country_id AND "status" = 'ACTIVE' AND (@id::text = '' OR "dietaryTagId" = @id) RETURNING "id";

-- name: PublicCuisines :many
-- The cuisines a customer may browse: everywhere, or one country's. Those with a
-- picture come first.
SELECT c."id", c."slug", c."name", c."description", c."imageKey", c."imageWidth", c."imageHeight", c."imageBlurDataUrl", c."imageAlt"
FROM "Cuisine" c
WHERE c."status" = 'ACTIVE' AND c."deletedAt" IS NULL AND (@slug::text = '' OR c."slug" = @slug)
  AND (@country_id::text = '' OR EXISTS (SELECT 1 FROM "CuisineCountry" x WHERE x."cuisineId" = c."id" AND x."countryId" = @country_id AND x."status" = 'ACTIVE'))
ORDER BY (c."imageKey" IS NULL), c."name", c."id"
LIMIT @page_size OFFSET @page_offset;

-- name: PublicCuisineTotal :one
SELECT count(*) FROM "Cuisine" c
WHERE c."status" = 'ACTIVE' AND c."deletedAt" IS NULL
  AND (@country_id::text = '' OR EXISTS (SELECT 1 FROM "CuisineCountry" x WHERE x."cuisineId" = c."id" AND x."countryId" = @country_id AND x."status" = 'ACTIVE'));
