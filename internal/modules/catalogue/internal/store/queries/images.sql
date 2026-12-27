-- name: ImagesOfItems :many
SELECT * FROM "MenuItemImage" WHERE "menuItemId" = ANY(@ids::text[]) ORDER BY "menuItemId", "position";

-- name: ParkImages :exec
-- Out of the way of the new order: a place is unique, and checked row by row.
UPDATE "MenuItemImage" SET "position" = -1 - "position" WHERE "menuItemId" = @id AND "position" >= 0;

-- name: PlaceImage :exec
UPDATE "MenuItemImage" SET "position" = @position WHERE "id" = @id AND "menuItemId" = @menu_item_id;

-- name: InsertImage :exec
INSERT INTO "MenuItemImage" ("menuItemId", "position", "originalKey", "imageKey", "width", "height", "blurDataUrl", "createdAt")
VALUES (@menu_item_id, @position, @original_key, @image_key, @width, @height, @blur_data_url, @now);

-- name: DropParkedImages :many
-- What the new order does not hold; the caller deletes the files after the commit.
DELETE FROM "MenuItemImage" WHERE "menuItemId" = @id AND "position" < 0 RETURNING "originalKey", "imageKey";
