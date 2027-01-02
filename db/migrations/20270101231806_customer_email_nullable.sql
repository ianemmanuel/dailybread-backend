-- A closed customer account keeps no email (docs/customer/customer.md). First of two: after
-- it, accounts that were deleted before this can be erased, and only then does the next
-- migration hold every deleted account to it.
-- Modify "ConsumerAccount" table
ALTER TABLE "ConsumerAccount" ALTER COLUMN "email" DROP NOT NULL;
