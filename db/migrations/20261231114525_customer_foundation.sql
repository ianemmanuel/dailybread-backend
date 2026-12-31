-- Modify "AuditLogArchive" table
ALTER TABLE "AuditLogArchive" DROP CONSTRAINT "AuditLogArchive_one_actor_check", ADD CONSTRAINT "AuditLogArchive_one_actor_check" CHECK (num_nonnulls("adminUserId", "merchantUserId", "consumerAccountId") <= 1), ADD COLUMN "consumerAccountId" text NULL;
-- Modify "ConsumerAccount" table
ALTER TABLE "ConsumerAccount" ADD CONSTRAINT "ConsumerAccount_recreatedFrom_other_check" CHECK ("recreatedFromId" <> id), ADD CONSTRAINT "ConsumerAccount_suspendedEmail_check" CHECK (("suspendedEmail" IS NOT NULL) OR (NOT "suspendedEmailVerified")), ADD COLUMN "firstName" text NULL, ADD COLUMN "lastName" text NULL, ADD COLUMN "emailVerified" boolean NOT NULL DEFAULT false, ADD COLUMN "suspendedEmail" text NULL, ADD COLUMN "suspendedEmailVerified" boolean NOT NULL DEFAULT false, ADD COLUMN "recreatedFromId" text NULL, ADD CONSTRAINT "ConsumerAccount_recreatedFromId_fkey" FOREIGN KEY ("recreatedFromId") REFERENCES "ConsumerAccount" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- Create index "ConsumerAccount_createdAt_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_createdAt_idx" ON "ConsumerAccount" ("createdAt");
-- Create index "ConsumerAccount_phone_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_phone_idx" ON "ConsumerAccount" ("phone");
-- Create index "ConsumerAccount_recreatedFromId_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_recreatedFromId_idx" ON "ConsumerAccount" ("recreatedFromId");
-- Create index "ConsumerAccount_suspendedEmail_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_suspendedEmail_idx" ON "ConsumerAccount" ("suspendedEmail") WHERE "suspendedEmailVerified";
-- Modify "AuditLog" table
ALTER TABLE "AuditLog" DROP CONSTRAINT "AuditLog_one_actor_check", ADD CONSTRAINT "AuditLog_one_actor_check" CHECK (num_nonnulls("adminUserId", "merchantUserId", "consumerAccountId") <= 1), ADD COLUMN "consumerAccountId" text NULL, ADD CONSTRAINT "AuditLog_consumerAccountId_fkey" FOREIGN KEY ("consumerAccountId") REFERENCES "ConsumerAccount" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- Create index "AuditLog_consumerAccountId_createdAt_idx" to table: "AuditLog"
CREATE INDEX "AuditLog_consumerAccountId_createdAt_idx" ON "AuditLog" ("consumerAccountId", "createdAt");
-- Accounts already suspended keep the email they have now. Whether it was verified is
-- not known, so it holds no new account back until Clerk says that it is.
UPDATE "ConsumerAccount" SET "suspendedEmail" = "email", "updatedAt" = CURRENT_TIMESTAMP WHERE "status" = 'SUSPENDED';
