-- City becomes a locality (Go ADR-0003 §2.3, §16; geography slice 11).
-- Go is the sole writer of "City" and no longer writes a slug or a timezone:
-- the market's slug and timezone are the MarketplaceArea's. Both columns stay
-- (slice 12 drops them) but become nullable so a Go-created City carries none.
-- Non-destructive: no row is rewritten, the unique index "City_slug_key" keeps
-- its rule for non-null values, and Express's legacy reads of a City that has
-- both are unchanged.
-- Modify "City" table
ALTER TABLE "City" ALTER COLUMN "timezone" DROP NOT NULL, ALTER COLUMN "slug" DROP NOT NULL;
