# Table ownership

Go ADR-0001 rule 5: every table has exactly one owning module. Other modules
read or change it only through the owner's root package (`internal/modules/<owner>`).
ADR-0004 adds the shared-database rule: one writer per table, so Go writes a
table only after its capability is cut over from the Express backend.

Today the Express backend writes all 79 tables and no Go module owns any. Add a
row when a module claims a table; change "Writer today" at its cutover.

| Table | Owning Go module | Writer today | Since |
|---|---|---|---|
