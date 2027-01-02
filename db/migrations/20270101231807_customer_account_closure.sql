-- A closed customer account keeps no personal data (docs/customer/customer.md). The check
-- holds it: a live account has an email, a DELETED one has no email, name or phone.
-- It FAILS on a DELETED row that still has any, and erases nothing: what to do with such
-- a row is decided by a person, before this is applied (customer.md, Releasing Part 3).
-- Modify "ConsumerAccount" table
ALTER TABLE "ConsumerAccount" ADD CONSTRAINT "ConsumerAccount_erased_when_deleted_check" CHECK (
CASE
    WHEN (status = 'DELETED'::"ConsumerStatus") THEN ((email IS NULL) AND ("firstName" IS NULL) AND ("lastName" IS NULL) AND ("fullName" IS NULL) AND (phone IS NULL))
    ELSE (email IS NOT NULL)
END);
