-- Create enum type "ClerkWebhookStatus"
CREATE TYPE "ClerkWebhookStatus" AS ENUM ('received', 'processed', 'failed');
-- Drop index "ConsumerAccount_email_key" from table: "ConsumerAccount"
DROP INDEX "ConsumerAccount_email_key";
-- Modify "ConsumerAccount" table
ALTER TABLE "ConsumerAccount" ADD COLUMN "clerkUpdatedAt" timestamp(3) NULL;
-- Create index "ConsumerAccount_email_active_key" to table: "ConsumerAccount"
CREATE UNIQUE INDEX "ConsumerAccount_email_active_key" ON "ConsumerAccount" ("email") WHERE (status <> 'DELETED'::"ConsumerStatus");
-- Drop index "MerchantUser_email_key" from table: "MerchantUser"
DROP INDEX "MerchantUser_email_key";
-- Modify "MerchantUser" table
ALTER TABLE "MerchantUser" ADD COLUMN "clerkUpdatedAt" timestamp(3) NULL;
-- Create index "MerchantUser_email_active_key" to table: "MerchantUser"
CREATE UNIQUE INDEX "MerchantUser_email_active_key" ON "MerchantUser" ("email") WHERE (NOT "isDeleted");
-- Create "ClerkWebhookEvent" table
CREATE TABLE "ClerkWebhookEvent" (
  "svixId" text NOT NULL,
  "realm" text NOT NULL,
  "type" text NOT NULL,
  "clerkUserId" text NULL,
  "eventAt" timestamp(3) NULL,
  "payload" jsonb NOT NULL,
  "status" "ClerkWebhookStatus" NOT NULL DEFAULT 'received',
  "attempts" integer NOT NULL DEFAULT 0,
  "lastError" text NULL,
  "receivedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "processedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("svixId")
);
-- Create index "ClerkWebhookEvent_clerkUserId_type_idx" to table: "ClerkWebhookEvent"
CREATE INDEX "ClerkWebhookEvent_clerkUserId_type_idx" ON "ClerkWebhookEvent" ("clerkUserId", "type");
-- Create index "ClerkWebhookEvent_realm_receivedAt_idx" to table: "ClerkWebhookEvent"
CREATE INDEX "ClerkWebhookEvent_realm_receivedAt_idx" ON "ClerkWebhookEvent" ("realm", "receivedAt");
