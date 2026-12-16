-- Geography slice 9 (Go ADR-0003 §6, G-15): Outlet.cityId gets its real foreign
-- key. RESTRICT: a city with outlets cannot be deleted. The outlet's city must
-- also be in its merchant's country; that is checked by the Express outlet
-- service (no trigger: free Atlas). Before applying to a database with data,
-- check for orphans: SELECT count(*) FROM "Outlet" o LEFT JOIN "City" c ON
-- c."id" = o."cityId" WHERE c."id" IS NULL; must be 0.
-- Modify "Outlet" table
ALTER TABLE "Outlet" ADD CONSTRAINT "Outlet_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
