-- Create enum type "MerchantTypeStatus"
CREATE TYPE "MerchantTypeStatus" AS ENUM ('ACTIVE', 'SUSPENDED');
-- Create enum type "MerchantApplicationStatus"
CREATE TYPE "MerchantApplicationStatus" AS ENUM ('DRAFT', 'SUBMITTED', 'UNDER_REVIEW', 'APPROVED', 'REJECTED', 'NEEDS_REVISION', 'WITHDRAWN');
-- Create enum type "OutletAdminStatus"
CREATE TYPE "OutletAdminStatus" AS ENUM ('ACTIVE', 'SUSPENDED', 'BANNED', 'SUSPENDED_COMPLIANCE');
-- Create enum type "StaffRole"
CREATE TYPE "StaffRole" AS ENUM ('OWNER', 'ADMIN', 'MANAGER', 'CHEF', 'STAFF');
-- Create enum type "DocumentScope"
CREATE TYPE "DocumentScope" AS ENUM ('MERCHANT', 'OUTLET', 'CITY', 'PAYOUT_ACCOUNT');
-- Create enum type "DocumentStatus"
CREATE TYPE "DocumentStatus" AS ENUM ('PENDING', 'APPROVED', 'REJECTED', 'EXPIRED', 'SUPERSEDED', 'WITHDRAWN', 'INVALIDATED');
-- Create enum type "DayOfWeek"
CREATE TYPE "DayOfWeek" AS ENUM ('MONDAY', 'TUESDAY', 'WEDNESDAY', 'THURSDAY', 'FRIDAY', 'SATURDAY', 'SUNDAY');
-- Create enum type "GeoStatus"
CREATE TYPE "GeoStatus" AS ENUM ('ACTIVE', 'INACTIVE');
-- Create enum type "PayoutTypeStatus"
CREATE TYPE "PayoutTypeStatus" AS ENUM ('ACTIVE', 'SUSPENDED');
-- Create enum type "MealStatus"
CREATE TYPE "MealStatus" AS ENUM ('ACTIVE', 'SUSPENDED', 'BANNED');
-- Create enum type "DocumentTypeStatus"
CREATE TYPE "DocumentTypeStatus" AS ENUM ('ACTIVE', 'INACTIVE', 'DEPRECATED', 'ARCHIVED');
-- Create enum type "AdminScopeType"
CREATE TYPE "AdminScopeType" AS ENUM ('GLOBAL', 'COUNTRY', 'MARKET');
-- Create enum type "ConsumerStatus"
CREATE TYPE "ConsumerStatus" AS ENUM ('ACTIVE', 'SUSPENDED', 'DELETED');
-- Create enum type "AdminUserStatus"
CREATE TYPE "AdminUserStatus" AS ENUM ('pending', 'invited', 'active', 'suspended', 'deactivated');
-- Create enum type "PaymentMethodType"
CREATE TYPE "PaymentMethodType" AS ENUM ('MOBILE_MONEY', 'BANK', 'DIGITAL_WALLET', 'CARD');
-- Create enum type "PaymentDirection"
CREATE TYPE "PaymentDirection" AS ENUM ('INBOUND', 'OUTBOUND');
-- Create enum type "CountryPaymentMethodStatus"
CREATE TYPE "CountryPaymentMethodStatus" AS ENUM ('ACTIVE', 'INACTIVE', 'DEPRECATED');
-- Create enum type "PayoutVerificationStatus"
CREATE TYPE "PayoutVerificationStatus" AS ENUM ('PENDING', 'VERIFIED', 'FAILED', 'REQUIRES_REVIEW');
-- Create enum type "PayoutSchedule"
CREATE TYPE "PayoutSchedule" AS ENUM ('WEEKLY', 'BIWEEKLY', 'MONTHLY');
-- Create enum type "OutletReviewStatus"
CREATE TYPE "OutletReviewStatus" AS ENUM ('AUTO_APPROVED', 'FLAGGED', 'MANUALLY_APPROVED', 'MANUALLY_REJECTED');
-- Create enum type "BatchZoneStatus"
CREATE TYPE "BatchZoneStatus" AS ENUM ('PENDING', 'ACTIVE', 'COMPLETED', 'CANCELLED');
-- Create enum type "MealPlanSubscriptionStatus"
CREATE TYPE "MealPlanSubscriptionStatus" AS ENUM ('ACTIVE', 'CANCELLED', 'PAUSED');
-- Create enum type "OutletStatus"
-- The outlet lifecycle (architecture §2.3).
CREATE TYPE "OutletStatus" AS ENUM ('PENDING_ACTIVATION', 'ACTIVE', 'SUSPENDED', 'DECOMMISSIONED');
-- Create enum type "MerchantRole"
-- The three fixed merchant roles (merchant PLAN G.0). No custom roles.
CREATE TYPE "MerchantRole" AS ENUM ('MERCHANT_ADMIN', 'OUTLET_MANAGER', 'STAFF');
-- Create enum type "MerchantMemberStatus"
CREATE TYPE "MerchantMemberStatus" AS ENUM ('INVITED', 'ACTIVE', 'REMOVED');
-- Create enum type "OutletScopeType"
CREATE TYPE "OutletScopeType" AS ENUM ('ALL', 'RESTRICTED');
-- Create enum type "MerchantInvitationStatus"
-- Expiry is derived from "expiresAt", never stored.
CREATE TYPE "MerchantInvitationStatus" AS ENUM ('PENDING', 'ACCEPTED', 'REVOKED');
-- Create enum type "SuspensionSource"
CREATE TYPE "SuspensionSource" AS ENUM ('PLATFORM', 'COMPLIANCE');
-- Create enum type "ProfileOverrideMode"
-- An outlet's override of an inherited merchant value; no row = INHERIT.
CREATE TYPE "ProfileOverrideMode" AS ENUM ('ADD', 'EXCLUDE');
-- Create enum type "MerchantStatus"
CREATE TYPE "MerchantStatus" AS ENUM ('ACTIVE', 'SUSPENDED', 'BANNED');
-- Create enum type "AdminReviewAvailability"
CREATE TYPE "AdminReviewAvailability" AS ENUM ('AVAILABLE', 'UNAVAILABLE');
-- Create enum type "DocumentComplianceSeverity"
CREATE TYPE "DocumentComplianceSeverity" AS ENUM ('LOW', 'MEDIUM', 'CRITICAL');
-- Create enum type "ComplianceIssueKind"
CREATE TYPE "ComplianceIssueKind" AS ENUM ('MISSING', 'EXPIRED', 'EXPIRING_SOON', 'INVALIDATED');
-- Create enum type "ComplianceCaseStatus"
CREATE TYPE "ComplianceCaseStatus" AS ENUM ('OPEN', 'CLAIMED', 'ESCALATED', 'RESOLVED', 'WAIVED');
-- Create enum type "MerchantNotificationType"
CREATE TYPE "MerchantNotificationType" AS ENUM ('COMPLIANCE_MISSING_DOCUMENT', 'COMPLIANCE_EXPIRING_DOCUMENT', 'COMPLIANCE_EXPIRED_DOCUMENT', 'COMPLIANCE_CASE_RESOLVED', 'PROFILE_REJECTED', 'PAYOUT_ACCOUNT_MISSING', 'ZONE_STATUS_CHANGED', 'ZONE_CAPABILITY_CHANGED', 'OUTLET_DOCUMENT_REJECTED', 'OUTLET_DOCUMENT_APPROVED', 'OUTLET_DOCUMENT_EXPIRING', 'OUTLET_SUSPENDED_COMPLIANCE', 'OUTLET_COMPLIANCE_RESOLVED', 'OUTLET_INSPECTION_SCHEDULED', 'OUTLET_INSPECTION_PASSED', 'OUTLET_INSPECTION_FAILED', 'OUTLET_INSPECTION_CANCELLED', 'PAYOUT_VERIFICATION_FAILED', 'PAYOUT_REVIEW_REQUIRED', 'MEAL_REJECTED', 'MEAL_APPROVED', 'MEAL_SUSPENDED', 'MEAL_BANNED', 'MEAL_REINSTATED', 'MEAL_OPTIONS_APPROVED', 'MEAL_OPTIONS_REJECTED', 'DOCUMENT_APPROVED', 'DOCUMENT_SENT_BACK', 'DOCUMENT_INVALIDATED', 'MERCHANT_SUSPENDED_COMPLIANCE', 'COMPLIANCE_REQUIREMENT_CHANGED', 'CATALOGUE_CHANGE_FAILED');
-- Create enum type "AppealSubjectType"
CREATE TYPE "AppealSubjectType" AS ENUM ('APPLICATION_REJECTION', 'ACCOUNT_SUSPENSION', 'ACCOUNT_BAN');
-- Create enum type "AppealStatus"
CREATE TYPE "AppealStatus" AS ENUM ('OPEN', 'UNDER_REVIEW', 'UPHELD', 'OVERTURNED', 'ESCALATED');
-- Create enum type "AdminNotificationType"
CREATE TYPE "AdminNotificationType" AS ENUM ('COMPLIANCE_CASE_STALE', 'APPEAL_STALE_UNCLAIMED', 'APPEAL_ESCALATED', 'APPEAL_RESOLVED', 'PROFILE_STALE_FLAGGED', 'ZONE_STATUS_CHANGED', 'ZONE_CAPABILITY_CHANGED', 'OUTLET_AUTO_SUSPENDED', 'PROFILE_FLAGGED', 'PAYOUT_ACCOUNT_NEEDS_REVIEW', 'PAYOUT_ACCOUNT_ESCALATED', 'PAYOUT_ACCOUNT_ASSIGNED');
-- Create enum type "MenuItemStatus"
CREATE TYPE "MenuItemStatus" AS ENUM ('DRAFT', 'ACTIVE', 'ARCHIVED');
-- Create enum type "ModifierGroupKind"
CREATE TYPE "ModifierGroupKind" AS ENUM ('VARIANT', 'MODIFIER', 'ADD_ON');
-- Create enum type "AllergenPresence"
CREATE TYPE "AllergenPresence" AS ENUM ('CONTAINS', 'MAY_CONTAIN');
-- Create enum type "ProfileReviewStatus"
CREATE TYPE "ProfileReviewStatus" AS ENUM ('AUTO_APPROVED', 'FLAGGED', 'MANUALLY_APPROVED', 'MANUALLY_REJECTED');
-- Create enum type "OutletClearanceStatus"
CREATE TYPE "OutletClearanceStatus" AS ENUM ('PENDING_DOCUMENTS', 'CLEARED');
-- Create enum type "OutletInspectionPolicy"
CREATE TYPE "OutletInspectionPolicy" AS ENUM ('NONE', 'MEAL_PLAN_ONLY', 'ALL');
-- Create enum type "OutletInspectionStatus"
CREATE TYPE "OutletInspectionStatus" AS ENUM ('SCHEDULED', 'IN_PROGRESS', 'PASSED', 'FAILED', 'WAIVED', 'CANCELLED');
-- Create enum type "PayoutHoldStatus"
CREATE TYPE "PayoutHoldStatus" AS ENUM ('NONE', 'HELD');
-- Create enum type "FinanceReferenceStatus"
CREATE TYPE "FinanceReferenceStatus" AS ENUM ('ACTIVE', 'INACTIVE');
-- Create enum type "PaymentProviderCapability"
CREATE TYPE "PaymentProviderCapability" AS ENUM ('COLLECTION_CARD', 'COLLECTION_MOBILE_MONEY', 'COLLECTION_BANK_TRANSFER', 'REFUND', 'BANK_ACCOUNT_RESOLUTION', 'PAYOUT_BANK', 'PAYOUT_MOBILE_MONEY', 'WEBHOOKS', 'BANK_LIST');
-- Create enum type "PaymentEnvironment"
CREATE TYPE "PaymentEnvironment" AS ENUM ('TEST', 'LIVE');
-- Create enum type "CountryFinancialConfigStatus"
CREATE TYPE "CountryFinancialConfigStatus" AS ENUM ('DRAFT', 'ACTIVE', 'SUSPENDED', 'DISABLED');
-- Create enum type "CountryProviderAccountStatus"
CREATE TYPE "CountryProviderAccountStatus" AS ENUM ('DRAFT', 'ACTIVE', 'SUSPENDED', 'DISABLED');
-- Create enum type "ProviderWebhookEventStatus"
CREATE TYPE "ProviderWebhookEventStatus" AS ENUM ('RECEIVED', 'PROCESSED', 'SKIPPED');
-- Create enum type "BankVerificationMode"
CREATE TYPE "BankVerificationMode" AS ENUM ('PROVIDER', 'MANUAL');
-- Create enum type "TaxonomyStatus"
CREATE TYPE "TaxonomyStatus" AS ENUM ('ACTIVE', 'SUSPENDED', 'DEPRECATED');
-- Create enum type "TaxRemitter"
CREATE TYPE "TaxRemitter" AS ENUM ('MERCHANT', 'PLATFORM');
-- Create enum type "DiscountType"
CREATE TYPE "DiscountType" AS ENUM ('PERCENTAGE_OFF_ITEMS', 'AMOUNT_OFF_ORDER');
-- Create enum type "DiscountFunding"
CREATE TYPE "DiscountFunding" AS ENUM ('MERCHANT', 'PLATFORM', 'SPLIT');
-- Create enum type "HeroPromotionScope"
CREATE TYPE "HeroPromotionScope" AS ENUM ('MARKET', 'COUNTRY', 'GLOBAL');
-- Create enum type "HeroPromotionStatus"
CREATE TYPE "HeroPromotionStatus" AS ENUM ('DRAFT', 'PUBLISHED', 'ARCHIVED');
-- Create enum type "MealEscalationStatus"
CREATE TYPE "MealEscalationStatus" AS ENUM ('PENDING', 'RESOLVED');
-- Create enum type "AdminPermissionSetupStatus"
CREATE TYPE "AdminPermissionSetupStatus" AS ENUM ('PENDING', 'COMPLETED', 'CANCELLED');
-- Create "AdminRole" table
CREATE TABLE "AdminRole" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "name" text NOT NULL,
  "displayName" text NOT NULL,
  "description" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "AdminRole_name_key" to table: "AdminRole"
CREATE UNIQUE INDEX "AdminRole_name_key" ON "AdminRole" ("name");
-- Create "AuditLogArchive" table
CREATE TABLE "AuditLogArchive" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "adminUserId" text NULL,
  "action" text NOT NULL,
  "entityType" text NOT NULL,
  "entityId" text NULL,
  "changes" jsonb NULL,
  "metadata" jsonb NULL,
  "createdAt" timestamp(3) NOT NULL,
  "archivedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "merchantUserId" text NULL,
  "consumerAccountId" text NULL,
  PRIMARY KEY ("id"),
  -- Hand-written (ADR-0006 §6): at most one actor; none is a system action.
  CONSTRAINT "AuditLogArchive_one_actor_check" CHECK (num_nonnulls("adminUserId", "merchantUserId", "consumerAccountId") <= 1)
);
-- Create index "AuditLogArchive_action_createdAt_idx" to table: "AuditLogArchive"
CREATE INDEX "AuditLogArchive_action_createdAt_idx" ON "AuditLogArchive" ("action", "createdAt");
-- Create index "AuditLogArchive_adminUserId_createdAt_idx" to table: "AuditLogArchive"
CREATE INDEX "AuditLogArchive_adminUserId_createdAt_idx" ON "AuditLogArchive" ("adminUserId", "createdAt");
-- Create index "AuditLogArchive_archivedAt_idx" to table: "AuditLogArchive"
CREATE INDEX "AuditLogArchive_archivedAt_idx" ON "AuditLogArchive" ("archivedAt");
-- Create index "AuditLogArchive_createdAt_idx" to table: "AuditLogArchive"
CREATE INDEX "AuditLogArchive_createdAt_idx" ON "AuditLogArchive" ("createdAt");
-- Create index "AuditLogArchive_entityType_entityId_idx" to table: "AuditLogArchive"
CREATE INDEX "AuditLogArchive_entityType_entityId_idx" ON "AuditLogArchive" ("entityType", "entityId");
-- Create "DashboardStat" table
CREATE TABLE "DashboardStat" (
  "key" text NOT NULL,
  "value" numeric(20,4) NOT NULL,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "metadata" jsonb NULL,
  PRIMARY KEY ("key")
);
-- Create "MerchantCommissionConfig" table
CREATE TABLE "MerchantCommissionConfig" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "effectiveFrom" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "rateBps" integer NOT NULL,
  PRIMARY KEY ("id")
);
-- Create index "MerchantCommissionConfig_countryId_idx" to table: "MerchantCommissionConfig"
CREATE INDEX "MerchantCommissionConfig_countryId_idx" ON "MerchantCommissionConfig" ("countryId");
-- Create index "MerchantCommissionConfig_countryId_key" to table: "MerchantCommissionConfig"
CREATE UNIQUE INDEX "MerchantCommissionConfig_countryId_key" ON "MerchantCommissionConfig" ("countryId");
-- Create "ProviderWebhookEvent" table
CREATE TABLE "ProviderWebhookEvent" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "provider" text NOT NULL,
  "providerEventId" text NOT NULL,
  "eventType" text NOT NULL,
  "providerRef" text NULL,
  "countryProviderAccountId" text NULL,
  "status" "ProviderWebhookEventStatus" NOT NULL DEFAULT 'RECEIVED',
  "payload" jsonb NOT NULL,
  "receivedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "processedAt" timestamp(3) NULL,
  PRIMARY KEY ("id")
);
-- Create index "ProviderWebhookEvent_providerRef_idx" to table: "ProviderWebhookEvent"
CREATE INDEX "ProviderWebhookEvent_providerRef_idx" ON "ProviderWebhookEvent" ("providerRef");
-- Create index "ProviderWebhookEvent_provider_eventType_idx" to table: "ProviderWebhookEvent"
CREATE INDEX "ProviderWebhookEvent_provider_eventType_idx" ON "ProviderWebhookEvent" ("provider", "eventType");
-- Create index "ProviderWebhookEvent_provider_providerEventId_key" to table: "ProviderWebhookEvent"
CREATE UNIQUE INDEX "ProviderWebhookEvent_provider_providerEventId_key" ON "ProviderWebhookEvent" ("provider", "providerEventId");
-- Create index "ProviderWebhookEvent_status_idx" to table: "ProviderWebhookEvent"
CREATE INDEX "ProviderWebhookEvent_status_idx" ON "ProviderWebhookEvent" ("status");
-- Create "AdminUser" table
CREATE TABLE "AdminUser" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "email" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "externalAuthId" text NULL,
  "deactivatedAt" timestamp(3) NULL,
  "deactivationReason" text NULL,
  "createdById" text NULL,
  "isActive" boolean NOT NULL DEFAULT false,
  "lastSeenAt" timestamp(3) NULL,
  "roleId" text NULL,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "invitationSentAt" timestamp(3) NULL,
  "invitationSentCount" integer NOT NULL DEFAULT 0,
  "status" "AdminUserStatus" NOT NULL DEFAULT 'pending',
  "employeeId" text NULL,
  "firstName" text NOT NULL,
  "lastName" text NOT NULL,
  "middleName" text NULL,
  "invitationExpiresAt" timestamp(3) NULL,
  "reviewAvailability" "AdminReviewAvailability" NOT NULL DEFAULT 'AVAILABLE',
  "unavailableFrom" timestamp(3) NULL,
  "unavailableUntil" timestamp(3) NULL,
  "unavailableReason" text NULL,
  "invitationSentById" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "AdminUser_createdById_fkey" FOREIGN KEY ("createdById") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "AdminUser_invitationSentById_fkey" FOREIGN KEY ("invitationSentById") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "AdminUser_roleId_fkey" FOREIGN KEY ("roleId") REFERENCES "AdminRole" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "AdminUser_email_idx" to table: "AdminUser"
CREATE INDEX "AdminUser_email_idx" ON "AdminUser" ("email");
-- Create index "AdminUser_email_key" to table: "AdminUser"
CREATE UNIQUE INDEX "AdminUser_email_key" ON "AdminUser" ("email");
-- Create index "AdminUser_employeeId_key" to table: "AdminUser"
CREATE UNIQUE INDEX "AdminUser_employeeId_key" ON "AdminUser" ("employeeId");
-- Create index "AdminUser_externalAuthId_idx" to table: "AdminUser"
CREATE INDEX "AdminUser_externalAuthId_idx" ON "AdminUser" ("externalAuthId");
-- Create index "AdminUser_externalAuthId_key" to table: "AdminUser"
CREATE UNIQUE INDEX "AdminUser_externalAuthId_key" ON "AdminUser" ("externalAuthId");
-- Create index "AdminUser_reviewAvailability_idx" to table: "AdminUser"
CREATE INDEX "AdminUser_reviewAvailability_idx" ON "AdminUser" ("reviewAvailability");
-- Create index "AdminUser_roleId_idx" to table: "AdminUser"
CREATE INDEX "AdminUser_roleId_idx" ON "AdminUser" ("roleId");
-- Create index "AdminUser_status_idx" to table: "AdminUser"
CREATE INDEX "AdminUser_status_idx" ON "AdminUser" ("status");
-- Create "AdminNotification" table
CREATE TABLE "AdminNotification" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "adminUserId" text NOT NULL,
  "type" "AdminNotificationType" NOT NULL,
  "title" text NOT NULL,
  "message" text NOT NULL,
  "metadata" jsonb NULL,
  "isRead" boolean NOT NULL DEFAULT false,
  "readAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "AdminNotification_adminUserId_fkey" FOREIGN KEY ("adminUserId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Create index "AdminNotification_adminUserId_idx" to table: "AdminNotification"
CREATE INDEX "AdminNotification_adminUserId_idx" ON "AdminNotification" ("adminUserId");
-- Create index "AdminNotification_adminUserId_isRead_idx" to table: "AdminNotification"
CREATE INDEX "AdminNotification_adminUserId_isRead_idx" ON "AdminNotification" ("adminUserId", "isRead");
-- Create index "AdminNotification_createdAt_idx" to table: "AdminNotification"
CREATE INDEX "AdminNotification_createdAt_idx" ON "AdminNotification" ("createdAt");
-- Create "AdminPermissionSetup" table
CREATE TABLE "AdminPermissionSetup" (
  "adminUserId" text NOT NULL,
  "status" "AdminPermissionSetupStatus" NOT NULL DEFAULT 'PENDING',
  "openedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "resolvedAt" timestamp(3) NULL,
  "resolvedById" text NULL,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("adminUserId"),
  CONSTRAINT "AdminPermissionSetup_adminUserId_fkey" FOREIGN KEY ("adminUserId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "AdminPermissionSetup_resolvedById_fkey" FOREIGN KEY ("resolvedById") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "AdminPermissionSetup_status_openedAt_idx" to table: "AdminPermissionSetup"
CREATE INDEX "AdminPermissionSetup_status_openedAt_idx" ON "AdminPermissionSetup" ("status", "openedAt");
-- Create "AdminPermission" table
CREATE TABLE "AdminPermission" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "key" text NOT NULL,
  "module" text NOT NULL,
  "description" text NULL,
  "isActive" boolean NOT NULL DEFAULT true,
  PRIMARY KEY ("id")
);
-- Create index "AdminPermission_key_key" to table: "AdminPermission"
CREATE UNIQUE INDEX "AdminPermission_key_key" ON "AdminPermission" ("key");
-- Create "AdminRolePermission" table
CREATE TABLE "AdminRolePermission" (
  "roleId" text NOT NULL,
  "permissionId" text NOT NULL,
  PRIMARY KEY ("roleId", "permissionId"),
  CONSTRAINT "AdminRolePermission_permissionId_fkey" FOREIGN KEY ("permissionId") REFERENCES "AdminPermission" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "AdminRolePermission_roleId_fkey" FOREIGN KEY ("roleId") REFERENCES "AdminRole" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Create index "AdminRolePermission_permissionId_idx" to table: "AdminRolePermission"
CREATE INDEX "AdminRolePermission_permissionId_idx" ON "AdminRolePermission" ("permissionId");
-- Create "AdminUserPermission" table
CREATE TABLE "AdminUserPermission" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "adminUserId" text NOT NULL,
  "permissionId" text NOT NULL,
  "grantedById" text NOT NULL,
  "grantedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "AdminUserPermission_adminUserId_fkey" FOREIGN KEY ("adminUserId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "AdminUserPermission_grantedById_fkey" FOREIGN KEY ("grantedById") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "AdminUserPermission_permissionId_fkey" FOREIGN KEY ("permissionId") REFERENCES "AdminPermission" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Create index "AdminUserPermission_adminUserId_idx" to table: "AdminUserPermission"
CREATE INDEX "AdminUserPermission_adminUserId_idx" ON "AdminUserPermission" ("adminUserId");
-- Create index "AdminUserPermission_adminUserId_permissionId_key" to table: "AdminUserPermission"
CREATE UNIQUE INDEX "AdminUserPermission_adminUserId_permissionId_key" ON "AdminUserPermission" ("adminUserId", "permissionId");
-- Create index "AdminUserPermission_permissionId_idx" to table: "AdminUserPermission"
CREATE INDEX "AdminUserPermission_permissionId_idx" ON "AdminUserPermission" ("permissionId");
-- Create "Currency" table
CREATE TABLE "Currency" (
  "code" text NOT NULL,
  "name" text NOT NULL,
  "symbol" text NULL,
  "minorUnitDigits" integer NOT NULL DEFAULT 2,
  "status" "FinanceReferenceStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("code")
);
-- Create index "Currency_status_idx" to table: "Currency"
CREATE INDEX "Currency_status_idx" ON "Currency" ("status");
-- Create "Country" table
CREATE TABLE "Country" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "name" text NOT NULL,
  "code" text NOT NULL,
  "currency" text NOT NULL,
  "phoneCode" text NOT NULL,
  "status" "GeoStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "currencySymbol" text NULL,
  "timezones" text[] NULL,
  "slug" text NOT NULL,
  "customerOperationsReadyAt" timestamp(3) NULL,
  "customerOperationsReadyById" text NULL,
  "readyForCustomerOperations" boolean NOT NULL DEFAULT false,
  "readyForMerchantOnboarding" boolean NOT NULL DEFAULT false,
  "merchantOnboardingReadyAt" timestamp(3) NULL,
  "merchantOnboardingReadyById" text NULL,
  "outletInspectionPolicy" "OutletInspectionPolicy" NOT NULL DEFAULT 'MEAL_PLAN_ONLY',
  "currencyCode" text NULL,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "Country_currencyCode_fkey" FOREIGN KEY ("currencyCode") REFERENCES "Currency" ("code") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "Country_code_key" to table: "Country"
CREATE UNIQUE INDEX "Country_code_key" ON "Country" ("code");
-- Create index "Country_currencyCode_idx" to table: "Country"
CREATE INDEX "Country_currencyCode_idx" ON "Country" ("currencyCode");
-- Create index "Country_name_key" to table: "Country"
CREATE UNIQUE INDEX "Country_name_key" ON "Country" ("name");
-- Create index "Country_slug_idx" to table: "Country"
CREATE INDEX "Country_slug_idx" ON "Country" ("slug");
-- Create index "Country_slug_key" to table: "Country"
CREATE UNIQUE INDEX "Country_slug_key" ON "Country" ("slug");
-- Create index "Country_status_idx" to table: "Country"
CREATE INDEX "Country_status_idx" ON "Country" ("status");
-- Create "AdminActionReason" table
CREATE TABLE "AdminActionReason" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "label" text NOT NULL,
  "description" text NULL,
  "appliesTo" text[] NULL,
  "isActive" boolean NOT NULL DEFAULT true,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "countryId" text NULL,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "AdminActionReason_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "AdminActionReason_code_countryId_key" to table: "AdminActionReason"
CREATE UNIQUE INDEX "AdminActionReason_code_countryId_key" ON "AdminActionReason" ("code", "countryId");
-- Create index "AdminActionReason_countryId_idx" to table: "AdminActionReason"
CREATE INDEX "AdminActionReason_countryId_idx" ON "AdminActionReason" ("countryId");
-- Hand-written (ADR-0006 §6): one platform reason per code (NULLs are distinct in the key above).
CREATE UNIQUE INDEX "AdminActionReason_code_platform_key" ON "AdminActionReason" ("code") WHERE ("countryId" IS NULL);
-- Create index "AdminActionReason_isActive_idx" to table: "AdminActionReason"
CREATE INDEX "AdminActionReason_isActive_idx" ON "AdminActionReason" ("isActive");
-- Create "City" table
CREATE TABLE "City" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "name" text NOT NULL,
  "latitude" double precision NULL,
  "longitude" double precision NULL,
  "status" "GeoStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "City_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "City_countryId_idx" to table: "City"
CREATE INDEX "City_countryId_idx" ON "City" ("countryId");
-- Create index "City_countryId_name_key" to table: "City"
CREATE UNIQUE INDEX "City_countryId_name_key" ON "City" ("countryId", "name");
-- Create index "City_status_idx" to table: "City"
CREATE INDEX "City_status_idx" ON "City" ("status");
-- Create "AdminUserScope" table
CREATE TABLE "AdminUserScope" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "adminUserId" text NOT NULL,
  "scopeType" "AdminScopeType" NOT NULL,
  "countryId" text NULL,
  "marketplaceAreaId" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "AdminUserScope_adminUserId_fkey" FOREIGN KEY ("adminUserId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "AdminUserScope_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "AdminUserScope_shape_check" CHECK ((("scopeType" = 'GLOBAL'::"AdminScopeType") AND ("countryId" IS NULL) AND ("marketplaceAreaId" IS NULL)) OR (("scopeType" = 'COUNTRY'::"AdminScopeType") AND ("countryId" IS NOT NULL) AND ("marketplaceAreaId" IS NULL)) OR (("scopeType" = 'MARKET'::"AdminScopeType") AND ("countryId" IS NOT NULL) AND ("marketplaceAreaId" IS NOT NULL)))
);
-- Create index "AdminUserScope_adminUserId_idx" to table: "AdminUserScope"
CREATE INDEX "AdminUserScope_adminUserId_idx" ON "AdminUserScope" ("adminUserId");
-- Create index "AdminUserScope_adminUserId_scopeType_countryId_areaId_key" to table: "AdminUserScope"
CREATE UNIQUE INDEX "AdminUserScope_adminUserId_scopeType_countryId_areaId_key" ON "AdminUserScope" ("adminUserId", "scopeType", "countryId", "marketplaceAreaId");
-- Create index "AdminUserScope_marketplaceAreaId_idx" to table: "AdminUserScope"
CREATE INDEX "AdminUserScope_marketplaceAreaId_idx" ON "AdminUserScope" ("marketplaceAreaId");
-- Create index "AdminUserScope_countryId_idx" to table: "AdminUserScope"
CREATE INDEX "AdminUserScope_countryId_idx" ON "AdminUserScope" ("countryId");
-- Create index "AdminUserScope_one_scope_per_admin" to table: "AdminUserScope"
CREATE UNIQUE INDEX "AdminUserScope_one_scope_per_admin" ON "AdminUserScope" ("adminUserId") WHERE ("adminUserId" IS NOT NULL);
-- Create "AuditLog" table
CREATE TABLE "AuditLog" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "adminUserId" text NULL,
  "action" text NOT NULL,
  "entityType" text NOT NULL,
  "entityId" text NULL,
  "changes" jsonb NULL,
  "metadata" jsonb NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  -- The acting merchant user, for writes a merchant makes (merchant PLAN I-1).
  "merchantUserId" text NULL,
  -- The acting customer, for changes customers make to their own account.
  "consumerAccountId" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "AuditLog_adminUserId_fkey" FOREIGN KEY ("adminUserId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6): at most one actor; none is a system action.
  CONSTRAINT "AuditLog_one_actor_check" CHECK (num_nonnulls("adminUserId", "merchantUserId", "consumerAccountId") <= 1)
);
-- Create index "AuditLog_action_createdAt_idx" to table: "AuditLog"
CREATE INDEX "AuditLog_action_createdAt_idx" ON "AuditLog" ("action", "createdAt");
-- Create index "AuditLog_adminUserId_createdAt_idx" to table: "AuditLog"
CREATE INDEX "AuditLog_adminUserId_createdAt_idx" ON "AuditLog" ("adminUserId", "createdAt");
-- Create index "AuditLog_createdAt_idx" to table: "AuditLog"
CREATE INDEX "AuditLog_createdAt_idx" ON "AuditLog" ("createdAt");
-- Create index "AuditLog_entityType_entityId_idx" to table: "AuditLog"
CREATE INDEX "AuditLog_entityType_entityId_idx" ON "AuditLog" ("entityType", "entityId");
-- Create index "AuditLog_merchantUserId_createdAt_idx" to table: "AuditLog"
CREATE INDEX "AuditLog_merchantUserId_createdAt_idx" ON "AuditLog" ("merchantUserId", "createdAt");
-- Create index "AuditLog_consumerAccountId_createdAt_idx" to table: "AuditLog"
CREATE INDEX "AuditLog_consumerAccountId_createdAt_idx" ON "AuditLog" ("consumerAccountId", "createdAt");
-- Create "ConsumerAccount" table
CREATE TABLE "ConsumerAccount" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  -- Kept when the account is closed: it is what stops a late Clerk event, or a request
  -- already on its way, from making the account again.
  "externalAuthId" text NOT NULL,
  -- NULL on a closed (DELETED) account, whose personal data is erased.
  "email" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "deletedAt" timestamp(3) NULL,
  -- The name as it was kept before firstName and lastName. Never written any more, but
  -- to erase it: it is the original of a name that could not be told apart safely.
  "fullName" text NULL,
  -- Contact information, as the customer gave it. Nobody has verified it.
  "phone" text NULL,
  "status" "ConsumerStatus" NOT NULL DEFAULT 'ACTIVE',
  "suspendedAt" timestamp(3) NULL,
  "suspensionReason" text NULL,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "clerkUpdatedAt" timestamp(3) NULL,
  "firstName" text NULL,
  "lastName" text NULL,
  -- Whether Clerk had verified "email" when it last told us of it.
  "emailVerified" boolean NOT NULL DEFAULT false,
  -- The email an account had when it was suspended. While it is here and was
  -- verified, a later account with the same verified email starts suspended.
  -- Cleared when either is reinstated.
  "suspendedEmail" text NULL,
  "suspendedEmailVerified" boolean NOT NULL DEFAULT false,
  -- The suspended account whose verified email this one came back with.
  "recreatedFromId" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "ConsumerAccount_recreatedFromId_fkey" FOREIGN KEY ("recreatedFromId") REFERENCES "ConsumerAccount" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "ConsumerAccount_recreatedFrom_other_check" CHECK ("recreatedFromId" <> "id"),
  CONSTRAINT "ConsumerAccount_suspendedEmail_check" CHECK ("suspendedEmail" IS NOT NULL OR NOT "suspendedEmailVerified"),
  -- A live account has an email. A closed one has none of what said who it was.
  CONSTRAINT "ConsumerAccount_erased_when_deleted_check" CHECK (CASE WHEN "status" = 'DELETED'::"ConsumerStatus"
    THEN "email" IS NULL AND "firstName" IS NULL AND "lastName" IS NULL AND "fullName" IS NULL AND "phone" IS NULL
    ELSE "email" IS NOT NULL END)
);
-- Create index "ConsumerAccount_createdAt_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_createdAt_idx" ON "ConsumerAccount" ("createdAt");
-- Create index "ConsumerAccount_phone_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_phone_idx" ON "ConsumerAccount" ("phone");
-- Create index "ConsumerAccount_recreatedFromId_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_recreatedFromId_idx" ON "ConsumerAccount" ("recreatedFromId");
-- Create index "ConsumerAccount_suspendedEmail_idx" to table: "ConsumerAccount"
-- Hand-written (ADR-0006 §6): the emails that hold a new account back.
CREATE INDEX "ConsumerAccount_suspendedEmail_idx" ON "ConsumerAccount" ("suspendedEmail") WHERE "suspendedEmailVerified";
-- Create index "ConsumerAccount_email_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_email_idx" ON "ConsumerAccount" ("email");
-- Create index "ConsumerAccount_email_active_key" to table: "ConsumerAccount"
-- Hand-written (ADR-0006 §6): email is unique among live accounts only, so a
-- new Clerk identity with a deleted account's email gets a new account (Go
-- ADR-0002 §2.9). Named <Table>_<column>_… for Express's prismaUnique.ts.
CREATE UNIQUE INDEX "ConsumerAccount_email_active_key" ON "ConsumerAccount" ("email") WHERE ("status" <> 'DELETED'::"ConsumerStatus");
-- Create index "ConsumerAccount_externalAuthId_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_externalAuthId_idx" ON "ConsumerAccount" ("externalAuthId");
-- Create index "ConsumerAccount_externalAuthId_key" to table: "ConsumerAccount"
CREATE UNIQUE INDEX "ConsumerAccount_externalAuthId_key" ON "ConsumerAccount" ("externalAuthId");
-- Create index "ConsumerAccount_status_idx" to table: "ConsumerAccount"
CREATE INDEX "ConsumerAccount_status_idx" ON "ConsumerAccount" ("status");
-- Create "ConsumerAddress" table
CREATE TABLE "ConsumerAddress" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "consumerAccountId" text NOT NULL,
  "label" text NULL,
  "addressLine1" text NOT NULL,
  "addressLine2" text NULL,
  "city" text NOT NULL,
  "postalCode" text NULL,
  -- Where the pin is, as Geography placed it when it was last set.
  "countryId" text NOT NULL,
  "latitude" double precision NOT NULL,
  "longitude" double precision NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  -- The version an edit says it was made from.
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  -- What the courier should know, as the customer wrote it.
  "deliveryInstructions" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "ConsumerAddress_consumerAccountId_fkey" FOREIGN KEY ("consumerAccountId") REFERENCES "ConsumerAccount" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "ConsumerAddress_latitude_check" CHECK ("latitude" BETWEEN -90 AND 90),
  CONSTRAINT "ConsumerAddress_longitude_check" CHECK ("longitude" BETWEEN -180 AND 180)
);
-- Create index "ConsumerAddress_consumerAccountId_idx" to table: "ConsumerAddress"
CREATE INDEX "ConsumerAddress_consumerAccountId_idx" ON "ConsumerAddress" ("consumerAccountId");
-- Create index "ConsumerAddress_countryId_idx" to table: "ConsumerAddress"
CREATE INDEX "ConsumerAddress_countryId_idx" ON "ConsumerAddress" ("countryId");
-- Create index "ConsumerAddress_id_consumerAccountId_key" to table: "ConsumerAddress"
-- What a market's default address points at, so that it is the same customer's.
CREATE UNIQUE INDEX "ConsumerAddress_id_consumerAccountId_key" ON "ConsumerAddress" ("id", "consumerAccountId");
-- Create "ConsumerMarket" table
CREATE TABLE "ConsumerMarket" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "consumerAccountId" text NOT NULL,
  "marketplaceAreaId" text NOT NULL,
  "isDefault" boolean NOT NULL DEFAULT false,
  "defaultAddressId" text NULL,
  "lastSelectedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  -- When the customer chose the market themselves. Null: the row is only here for
  -- the default address of a market they have an address in, and goes with the last.
  "chosenAt" timestamp(3) NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "ConsumerMarket_consumerAccountId_fkey" FOREIGN KEY ("consumerAccountId") REFERENCES "ConsumerAccount" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  -- The same customer's. Whoever deletes an address clears it here first.
  CONSTRAINT "ConsumerMarket_defaultAddressId_consumerAccountId_fkey" FOREIGN KEY ("defaultAddressId", "consumerAccountId") REFERENCES "ConsumerAddress" ("id", "consumerAccountId") ON UPDATE CASCADE ON DELETE NO ACTION
);
-- Create index "ConsumerMarket_marketplaceAreaId_idx" to table: "ConsumerMarket"
CREATE INDEX "ConsumerMarket_marketplaceAreaId_idx" ON "ConsumerMarket" ("marketplaceAreaId");
-- Create index "ConsumerMarket_consumerAccountId_marketplaceAreaId_key" to table: "ConsumerMarket"
CREATE UNIQUE INDEX "ConsumerMarket_consumerAccountId_marketplaceAreaId_key" ON "ConsumerMarket" ("consumerAccountId", "marketplaceAreaId");
-- Create index "ConsumerMarket_defaultAddressId_idx" to table: "ConsumerMarket"
CREATE INDEX "ConsumerMarket_defaultAddressId_idx" ON "ConsumerMarket" ("defaultAddressId");
-- Create index "ConsumerMarket_one_default_per_customer" to table: "ConsumerMarket"
CREATE UNIQUE INDEX "ConsumerMarket_one_default_per_customer" ON "ConsumerMarket" ("consumerAccountId") WHERE "isDefault";
-- Create "PaymentProvider" table
CREATE TABLE "PaymentProvider" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "status" "FinanceReferenceStatus" NOT NULL DEFAULT 'ACTIVE',
  "capabilities" "PaymentProviderCapability"[] NULL,
  "methodTypes" "PaymentMethodType"[] NULL,
  "supportedCurrencies" text[] NULL,
  "description" text NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "PaymentProvider_code_key" to table: "PaymentProvider"
CREATE UNIQUE INDEX "PaymentProvider_code_key" ON "PaymentProvider" ("code");
-- Create index "PaymentProvider_status_idx" to table: "PaymentProvider"
CREATE INDEX "PaymentProvider_status_idx" ON "PaymentProvider" ("status");
-- Create "CountryProviderAccount" table
CREATE TABLE "CountryProviderAccount" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "paymentProviderId" text NOT NULL,
  "environment" "PaymentEnvironment" NOT NULL,
  "secretAlias" text NOT NULL,
  "enabledCapabilities" "PaymentProviderCapability"[] NULL,
  "accountLabel" text NULL,
  "externalAccountId" text NULL,
  "status" "CountryProviderAccountStatus" NOT NULL DEFAULT 'DRAFT',
  "activatedAt" timestamp(3) NULL,
  "activatedByAdminId" text NULL,
  "suspendedAt" timestamp(3) NULL,
  "suspendedByAdminId" text NULL,
  "suspensionReason" text NULL,
  "disabledAt" timestamp(3) NULL,
  "disabledByAdminId" text NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "CountryProviderAccount_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "CountryProviderAccount_paymentProviderId_fkey" FOREIGN KEY ("paymentProviderId") REFERENCES "PaymentProvider" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "CountryProviderAccount_countryId_status_idx" to table: "CountryProviderAccount"
CREATE INDEX "CountryProviderAccount_countryId_status_idx" ON "CountryProviderAccount" ("countryId", "status");
-- Create index "CountryProviderAccount_id_countryId_key" to table: "CountryProviderAccount"
CREATE UNIQUE INDEX "CountryProviderAccount_id_countryId_key" ON "CountryProviderAccount" ("id", "countryId");
-- Create index "CountryProviderAccount_paymentProviderId_idx" to table: "CountryProviderAccount"
CREATE INDEX "CountryProviderAccount_paymentProviderId_idx" ON "CountryProviderAccount" ("paymentProviderId");
-- Create index "CountryProviderAccount_status_idx" to table: "CountryProviderAccount"
CREATE INDEX "CountryProviderAccount_status_idx" ON "CountryProviderAccount" ("status");
-- Create "CountryFinancialConfig" table
CREATE TABLE "CountryFinancialConfig" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "currencyCode" text NULL,
  "collectionsEnabled" boolean NOT NULL DEFAULT false,
  "payoutsEnabled" boolean NOT NULL DEFAULT false,
  "status" "CountryFinancialConfigStatus" NOT NULL DEFAULT 'DRAFT',
  "activatedAt" timestamp(3) NULL,
  "activatedByAdminId" text NULL,
  "suspendedAt" timestamp(3) NULL,
  "suspendedByAdminId" text NULL,
  "suspensionReason" text NULL,
  "disabledAt" timestamp(3) NULL,
  "disabledByAdminId" text NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "bankVerificationProviderAccountId" text NULL,
  "bankVerificationMode" "BankVerificationMode" NOT NULL DEFAULT 'PROVIDER',
  PRIMARY KEY ("id"),
  CONSTRAINT "CountryFinancialConfig_bankVerification_fkey" FOREIGN KEY ("bankVerificationProviderAccountId", "countryId") REFERENCES "CountryProviderAccount" ("id", "countryId") ON UPDATE NO ACTION ON DELETE NO ACTION,
  CONSTRAINT "CountryFinancialConfig_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "CountryFinancialConfig_currencyCode_fkey" FOREIGN KEY ("currencyCode") REFERENCES "Currency" ("code") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "CountryFinancialConfig_bankVerificationProviderAccountId_idx" to table: "CountryFinancialConfig"
CREATE INDEX "CountryFinancialConfig_bankVerificationProviderAccountId_idx" ON "CountryFinancialConfig" ("bankVerificationProviderAccountId");
-- Create index "CountryFinancialConfig_countryId_key" to table: "CountryFinancialConfig"
CREATE UNIQUE INDEX "CountryFinancialConfig_countryId_key" ON "CountryFinancialConfig" ("countryId");
-- Create index "CountryFinancialConfig_currencyCode_idx" to table: "CountryFinancialConfig"
CREATE INDEX "CountryFinancialConfig_currencyCode_idx" ON "CountryFinancialConfig" ("currencyCode");
-- Create index "CountryFinancialConfig_status_idx" to table: "CountryFinancialConfig"
CREATE INDEX "CountryFinancialConfig_status_idx" ON "CountryFinancialConfig" ("status");
-- Create "PaymentMethod" table
CREATE TABLE "PaymentMethod" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "type" "PaymentMethodType" NOT NULL,
  "direction" "PaymentDirection"[] NULL,
  "logoUrl" text NULL,
  "description" text NULL,
  "createdByAdminId" text NULL,
  "isActive" boolean NOT NULL DEFAULT true,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "PaymentMethod_code_key" to table: "PaymentMethod"
CREATE UNIQUE INDEX "PaymentMethod_code_key" ON "PaymentMethod" ("code");
-- Create "CountryPaymentMethod" table
CREATE TABLE "CountryPaymentMethod" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "paymentMethodId" text NOT NULL,
  "direction" "PaymentDirection" NOT NULL,
  "status" "CountryPaymentMethodStatus" NOT NULL DEFAULT 'ACTIVE',
  "ourAccountDetails" jsonb NULL,
  "verificationProvider" text NULL,
  "verificationConfig" jsonb NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "displayOrder" integer NOT NULL DEFAULT 0,
  "countryProviderAccountId" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "CountryPaymentMethod_countryProviderAccountId_countryId_fkey" FOREIGN KEY ("countryProviderAccountId", "countryId") REFERENCES "CountryProviderAccount" ("id", "countryId") ON UPDATE NO ACTION ON DELETE NO ACTION,
  CONSTRAINT "CountryPaymentMethod_paymentMethodId_fkey" FOREIGN KEY ("paymentMethodId") REFERENCES "PaymentMethod" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "CountryPaymentMethod_countryId_idx" to table: "CountryPaymentMethod"
CREATE INDEX "CountryPaymentMethod_countryId_idx" ON "CountryPaymentMethod" ("countryId");
-- Create index "CountryPaymentMethod_countryId_paymentMethodId_direction_key" to table: "CountryPaymentMethod"
CREATE UNIQUE INDEX "CountryPaymentMethod_countryId_paymentMethodId_direction_key" ON "CountryPaymentMethod" ("countryId", "paymentMethodId", "direction");
-- Create index "CountryPaymentMethod_countryProviderAccountId_idx" to table: "CountryPaymentMethod"
CREATE INDEX "CountryPaymentMethod_countryProviderAccountId_idx" ON "CountryPaymentMethod" ("countryProviderAccountId");
-- Create index "CountryPaymentMethod_paymentMethodId_idx" to table: "CountryPaymentMethod"
CREATE INDEX "CountryPaymentMethod_paymentMethodId_idx" ON "CountryPaymentMethod" ("paymentMethodId");
-- Create index "CountryPaymentMethod_status_idx" to table: "CountryPaymentMethod"
CREATE INDEX "CountryPaymentMethod_status_idx" ON "CountryPaymentMethod" ("status");
-- Create "CountryTaxConfig" table
CREATE TABLE "CountryTaxConfig" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "pricesIncludeTax" boolean NOT NULL DEFAULT true,
  "taxRemittedBy" "TaxRemitter" NOT NULL DEFAULT 'MERCHANT',
  "taxName" text NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "CountryTaxConfig_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Create index "CountryTaxConfig_countryId_key" to table: "CountryTaxConfig"
CREATE UNIQUE INDEX "CountryTaxConfig_countryId_key" ON "CountryTaxConfig" ("countryId");
-- Create "TaxCategory" table
CREATE TABLE "TaxCategory" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "slug" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "deletedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "TaxCategory_code_key" to table: "TaxCategory"
CREATE UNIQUE INDEX "TaxCategory_code_key" ON "TaxCategory" ("code");
-- Create index "TaxCategory_deletedAt_idx" to table: "TaxCategory"
CREATE INDEX "TaxCategory_deletedAt_idx" ON "TaxCategory" ("deletedAt");
-- Create index "TaxCategory_slug_key" to table: "TaxCategory"
CREATE UNIQUE INDEX "TaxCategory_slug_key" ON "TaxCategory" ("slug");
-- Create index "TaxCategory_status_idx" to table: "TaxCategory"
CREATE INDEX "TaxCategory_status_idx" ON "TaxCategory" ("status");
-- Create "CountryTaxRate" table
CREATE TABLE "CountryTaxRate" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "taxCategoryId" text NOT NULL,
  "rateBps" integer NOT NULL,
  "isStandard" boolean NOT NULL DEFAULT false,
  "status" "GeoStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "CountryTaxRate_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "CountryTaxRate_taxCategoryId_fkey" FOREIGN KEY ("taxCategoryId") REFERENCES "TaxCategory" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "CountryTaxRate_countryId_idx" to table: "CountryTaxRate"
CREATE INDEX "CountryTaxRate_countryId_idx" ON "CountryTaxRate" ("countryId");
-- Create index "CountryTaxRate_countryId_taxCategoryId_key" to table: "CountryTaxRate"
CREATE UNIQUE INDEX "CountryTaxRate_countryId_taxCategoryId_key" ON "CountryTaxRate" ("countryId", "taxCategoryId");
-- Create index "CountryTaxRate_one_standard_per_country" to table: "CountryTaxRate"
CREATE UNIQUE INDEX "CountryTaxRate_one_standard_per_country" ON "CountryTaxRate" ("countryId") WHERE (("isStandard" = true) AND (status = 'ACTIVE'::"GeoStatus"));
-- Create index "CountryTaxRate_status_idx" to table: "CountryTaxRate"
CREATE INDEX "CountryTaxRate_status_idx" ON "CountryTaxRate" ("status");
-- Create index "CountryTaxRate_taxCategoryId_idx" to table: "CountryTaxRate"
CREATE INDEX "CountryTaxRate_taxCategoryId_idx" ON "CountryTaxRate" ("taxCategoryId");
-- Create "Cuisine" table
CREATE TABLE "Cuisine" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "deletedAt" timestamp(3) NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "slug" text NOT NULL,
  "imageKey" text NULL,
  "originalImageKey" text NULL,
  "imageWidth" integer NULL,
  "imageHeight" integer NULL,
  "imageBlurDataUrl" text NULL,
  "imageAlt" text NULL,
  PRIMARY KEY ("id")
);
-- Create index "Cuisine_code_key" to table: "Cuisine"
CREATE UNIQUE INDEX "Cuisine_code_key" ON "Cuisine" ("code");
-- Create index "Cuisine_deletedAt_idx" to table: "Cuisine"
CREATE INDEX "Cuisine_deletedAt_idx" ON "Cuisine" ("deletedAt");
-- Create index "Cuisine_slug_key" to table: "Cuisine"
CREATE UNIQUE INDEX "Cuisine_slug_key" ON "Cuisine" ("slug");
-- Create index "Cuisine_status_idx" to table: "Cuisine"
CREATE INDEX "Cuisine_status_idx" ON "Cuisine" ("status");
-- Create "CuisineCountry" table
CREATE TABLE "CuisineCountry" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "cuisineId" text NOT NULL,
  "status" "GeoStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "CuisineCountry_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CuisineCountry_cuisineId_fkey" FOREIGN KEY ("cuisineId") REFERENCES "Cuisine" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "CuisineCountry_countryId_cuisineId_key" to table: "CuisineCountry"
CREATE UNIQUE INDEX "CuisineCountry_countryId_cuisineId_key" ON "CuisineCountry" ("countryId", "cuisineId");
-- Create index "CuisineCountry_countryId_idx" to table: "CuisineCountry"
CREATE INDEX "CuisineCountry_countryId_idx" ON "CuisineCountry" ("countryId");
-- Create index "CuisineCountry_cuisineId_idx" to table: "CuisineCountry"
CREATE INDEX "CuisineCountry_cuisineId_idx" ON "CuisineCountry" ("cuisineId");
-- Create index "CuisineCountry_status_idx" to table: "CuisineCountry"
CREATE INDEX "CuisineCountry_status_idx" ON "CuisineCountry" ("status");
-- Create "DietaryTag" table
CREATE TABLE "DietaryTag" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "slug" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "deletedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "DietaryTag_code_key" to table: "DietaryTag"
CREATE UNIQUE INDEX "DietaryTag_code_key" ON "DietaryTag" ("code");
-- Create index "DietaryTag_deletedAt_idx" to table: "DietaryTag"
CREATE INDEX "DietaryTag_deletedAt_idx" ON "DietaryTag" ("deletedAt");
-- Create index "DietaryTag_slug_key" to table: "DietaryTag"
CREATE UNIQUE INDEX "DietaryTag_slug_key" ON "DietaryTag" ("slug");
-- Create index "DietaryTag_status_idx" to table: "DietaryTag"
CREATE INDEX "DietaryTag_status_idx" ON "DietaryTag" ("status");
-- Create "DietaryTagCountry" table
CREATE TABLE "DietaryTagCountry" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "dietaryTagId" text NOT NULL,
  "status" "GeoStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "DietaryTagCountry_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DietaryTagCountry_dietaryTagId_fkey" FOREIGN KEY ("dietaryTagId") REFERENCES "DietaryTag" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "DietaryTagCountry_countryId_dietaryTagId_key" to table: "DietaryTagCountry"
CREATE UNIQUE INDEX "DietaryTagCountry_countryId_dietaryTagId_key" ON "DietaryTagCountry" ("countryId", "dietaryTagId");
-- Create index "DietaryTagCountry_countryId_idx" to table: "DietaryTagCountry"
CREATE INDEX "DietaryTagCountry_countryId_idx" ON "DietaryTagCountry" ("countryId");
-- Create index "DietaryTagCountry_dietaryTagId_idx" to table: "DietaryTagCountry"
CREATE INDEX "DietaryTagCountry_dietaryTagId_idx" ON "DietaryTagCountry" ("dietaryTagId");
-- Create index "DietaryTagCountry_status_idx" to table: "DietaryTagCountry"
CREATE INDEX "DietaryTagCountry_status_idx" ON "DietaryTagCountry" ("status");
-- Create "MerchantType" table
CREATE TABLE "MerchantType" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "name" text NOT NULL,
  "description" text NULL,
  "status" "MerchantTypeStatus" NOT NULL DEFAULT 'ACTIVE',
  "deletedAt" timestamp(3) NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "slug" text NOT NULL,
  PRIMARY KEY ("id")
);
-- Create index "MerchantType_name_key" to table: "MerchantType"
CREATE UNIQUE INDEX "MerchantType_name_key" ON "MerchantType" ("name");
-- Create index "MerchantType_slug_key" to table: "MerchantType"
CREATE UNIQUE INDEX "MerchantType_slug_key" ON "MerchantType" ("slug");
-- Create index "MerchantType_status_idx" to table: "MerchantType"
CREATE INDEX "MerchantType_status_idx" ON "MerchantType" ("status");
-- Create "MerchantUser" table
CREATE TABLE "MerchantUser" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "externalAuthId" text NOT NULL,
  "email" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "isActive" boolean NOT NULL DEFAULT true,
  "isDeleted" boolean NOT NULL DEFAULT false,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "banReason" text NULL,
  "bannedAt" timestamp(3) NULL,
  "isBanned" boolean NOT NULL DEFAULT false,
  "clerkUpdatedAt" timestamp(3) NULL,
  PRIMARY KEY ("id")
);
-- Create index "MerchantUser_email_idx" to table: "MerchantUser"
CREATE INDEX "MerchantUser_email_idx" ON "MerchantUser" ("email");
-- Create index "MerchantUser_email_active_key" to table: "MerchantUser"
-- Hand-written (ADR-0006 §6): email is unique among non-deleted merchant
-- users only (Go ADR-0002 §2.9; fixes the re-sign-up lockout, S-5).
CREATE UNIQUE INDEX "MerchantUser_email_active_key" ON "MerchantUser" ("email") WHERE (NOT "isDeleted");
-- Create index "MerchantUser_externalAuthId_idx" to table: "MerchantUser"
CREATE INDEX "MerchantUser_externalAuthId_idx" ON "MerchantUser" ("externalAuthId");
-- Create index "MerchantUser_externalAuthId_key" to table: "MerchantUser"
CREATE UNIQUE INDEX "MerchantUser_externalAuthId_key" ON "MerchantUser" ("externalAuthId");
-- Create "MerchantApplication" table
CREATE TABLE "MerchantApplication" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "userId" text NULL,
  "countryId" text NOT NULL,
  "merchantTypeId" text NOT NULL,
  "otherMerchantType" text NULL,
  "legalBusinessName" text NULL,
  "registrationNumber" text NULL,
  "taxId" text NULL,
  "businessEmail" text NULL,
  "businessPhone" text NULL,
  "ownerFirstName" text NULL,
  "ownerLastName" text NULL,
  "ownerPhone" text NULL,
  "ownerEmail" text NULL,
  "businessAddress" text NULL,
  "addressLine2" text NULL,
  "postalCode" text NULL,
  "status" "MerchantApplicationStatus" NOT NULL DEFAULT 'DRAFT',
  "submittedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "approvedAt" timestamp(3) NULL,
  "revisionCount" integer NOT NULL DEFAULT 0,
  "rejectionReason" text NULL,
  "revisionNotes" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "reasonCode" text NULL,
  "assignedReviewerId" text NULL,
  "assignedAt" timestamp(3) NULL,
  "reviewedById" text NULL,
  "escalatedAt" timestamp(3) NULL,
  "escalatedByAdminId" text NULL,
  "escalationReason" text NULL,
  "termsVersion" text NULL,
  "termsAcceptedAt" timestamp(3) NULL,
  -- Part 2. The reviewer and escalation columns above are LEGACY: the current
  -- assignment is "ReviewCase"'s. Nothing writes them; a later migration drops them.
  "withdrawnAt" timestamp(3) NULL,
  -- The terminal application this one follows, and the overturned appeal that
  -- allowed it (its FK is added below, after "MerchantAppeal").
  "previousApplicationId" text NULL,
  "appealId" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantApplication_previousApplicationId_fkey" FOREIGN KEY ("previousApplicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6). As text: the migration that adds the enum value cannot use it as a value.
  CONSTRAINT "MerchantApplication_withdrawn_check" CHECK ((("status")::text = 'WITHDRAWN') = ("withdrawnAt" IS NOT NULL)),
  CONSTRAINT "MerchantApplication_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantApplication_merchantTypeId_fkey" FOREIGN KEY ("merchantTypeId") REFERENCES "MerchantType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantApplication_userId_fkey" FOREIGN KEY ("userId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "MerchantApplication_assignedReviewerId_status_idx" to table: "MerchantApplication"
CREATE INDEX "MerchantApplication_assignedReviewerId_status_idx" ON "MerchantApplication" ("assignedReviewerId", "status");
-- Create index "MerchantApplication_countryId_idx" to table: "MerchantApplication"
CREATE INDEX "MerchantApplication_countryId_idx" ON "MerchantApplication" ("countryId");
-- Create index "MerchantApplication_status_idx" to table: "MerchantApplication"
CREATE INDEX "MerchantApplication_status_idx" ON "MerchantApplication" ("status");
-- Create index "MerchantApplication_userId_idx" to table: "MerchantApplication"
CREATE INDEX "MerchantApplication_userId_idx" ON "MerchantApplication" ("userId");
-- Create index "MerchantApplication_userId_open_key" to table: "MerchantApplication"
-- Hand-written (ADR-0006 §6): one open application per login; terminal ones are kept.
CREATE UNIQUE INDEX "MerchantApplication_userId_open_key" ON "MerchantApplication" ("userId") WHERE ("status" IN ('DRAFT'::"MerchantApplicationStatus", 'SUBMITTED'::"MerchantApplicationStatus", 'UNDER_REVIEW'::"MerchantApplicationStatus", 'NEEDS_REVISION'::"MerchantApplicationStatus"));
-- Create index "MerchantApplication_id_countryId_key" to table: "MerchantApplication"
-- The target of the composite FK that keeps a review case in its application's country.
CREATE UNIQUE INDEX "MerchantApplication_id_countryId_key" ON "MerchantApplication" ("id", "countryId");
-- Create index "MerchantApplication_previousApplicationId_idx" to table: "MerchantApplication"
CREATE INDEX "MerchantApplication_previousApplicationId_idx" ON "MerchantApplication" ("previousApplicationId");
-- Create "LegalEntity" table
-- The legal person behind one or more merchants (architecture §2.2). The
-- per-jurisdiction registration and tax numbers are unique here, not per
-- merchant: two brands of one company are separate merchants of one entity.
CREATE TABLE "LegalEntity" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "legalName" text NOT NULL,
  "jurisdictionCountryId" text NOT NULL,
  "registrationNumber" text NULL,
  "taxRegistrationNumber" text NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "LegalEntity_jurisdictionCountryId_fkey" FOREIGN KEY ("jurisdictionCountryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "LegalEntity_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "LegalEntity_jurisdictionCountryId_registrationNumber_key" to table: "LegalEntity"
CREATE UNIQUE INDEX "LegalEntity_jurisdictionCountryId_registrationNumber_key" ON "LegalEntity" ("jurisdictionCountryId", "registrationNumber");
-- Create index "LegalEntity_jurisdictionCountryId_taxRegistrationNumber_key" to table: "LegalEntity"
CREATE UNIQUE INDEX "LegalEntity_jurisdictionCountryId_taxRegistrationNumber_key" ON "LegalEntity" ("jurisdictionCountryId", "taxRegistrationNumber");
-- Create "OperatingFormat" table
-- How an outlet trades (architecture §3, §5.2, §6), e.g. restaurant, cloud
-- kitchen, home kitchen. ERP-managed reference data, enabled per country.
CREATE TABLE "OperatingFormat" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OperatingFormat_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "OperatingFormat_code_key" to table: "OperatingFormat"
CREATE UNIQUE INDEX "OperatingFormat_code_key" ON "OperatingFormat" ("code");
-- Create "OperatingFormatCountry" table
CREATE TABLE "OperatingFormatCountry" (
  "operatingFormatId" text NOT NULL,
  "countryId" text NOT NULL,
  "status" "GeoStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("operatingFormatId", "countryId"),
  CONSTRAINT "OperatingFormatCountry_operatingFormatId_fkey" FOREIGN KEY ("operatingFormatId") REFERENCES "OperatingFormat" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OperatingFormatCountry_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "OperatingFormatCountry_countryId_idx" to table: "OperatingFormatCountry"
CREATE INDEX "OperatingFormatCountry_countryId_idx" ON "OperatingFormatCountry" ("countryId");
-- Create "BusinessCategory" table
-- A customer-facing discovery category (architecture §3), separate from the
-- business type (MerchantType) and dietary tags. ERP-managed, enabled per
-- country; merchants choose them, outlets may override (PLAN G-6).
CREATE TABLE "BusinessCategory" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "slug" text NOT NULL,
  "description" text NULL,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "BusinessCategory_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "BusinessCategory_code_key" to table: "BusinessCategory"
CREATE UNIQUE INDEX "BusinessCategory_code_key" ON "BusinessCategory" ("code");
-- Create index "BusinessCategory_slug_key" to table: "BusinessCategory"
CREATE UNIQUE INDEX "BusinessCategory_slug_key" ON "BusinessCategory" ("slug");
-- Create "BusinessCategoryCountry" table
CREATE TABLE "BusinessCategoryCountry" (
  "businessCategoryId" text NOT NULL,
  "countryId" text NOT NULL,
  "status" "GeoStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("businessCategoryId", "countryId"),
  CONSTRAINT "BusinessCategoryCountry_businessCategoryId_fkey" FOREIGN KEY ("businessCategoryId") REFERENCES "BusinessCategory" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "BusinessCategoryCountry_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "BusinessCategoryCountry_countryId_idx" to table: "BusinessCategoryCountry"
CREATE INDEX "BusinessCategoryCountry_countryId_idx" ON "BusinessCategoryCountry" ("countryId");
-- Create "MerchantAccount" table
CREATE TABLE "MerchantAccount" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "userId" text NULL,
  "merchantTypeId" text NOT NULL,
  "otherMerchantType" text NULL,
  "status" "MerchantStatus" NOT NULL DEFAULT 'ACTIVE',
  "applicationId" text NOT NULL,
  "countryId" text NOT NULL,
  "legalBusinessName" text NOT NULL,
  "businessEmail" text NOT NULL,
  "businessPhone" text NOT NULL,
  "companyRegNumber" text NULL,
  "taxRegistrationNumber" text NULL,
  "taxIdType" text NULL,
  "ownerFirstName" text NOT NULL,
  "ownerLastName" text NOT NULL,
  "ownerPhone" text NULL,
  "ownerEmail" text NULL,
  "businessAddress" text NOT NULL,
  "addressLine2" text NULL,
  "postalCode" text NULL,
  "addressVerified" boolean NOT NULL DEFAULT false,
  "suspensionReason" text NULL,
  "deactivatedAt" timestamp(3) NULL,
  "deletedAt" timestamp(3) NULL,
  "suspendedAt" timestamp(3) NULL,
  "suspensionUntil" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "nextPayoutDate" timestamp(3) NULL,
  "payoutSchedule" "PayoutSchedule" NOT NULL DEFAULT 'BIWEEKLY',
  "payoutHoldPlacedAt" timestamp(3) NULL,
  "payoutHoldPlacedBy" text NULL,
  "payoutHoldReason" text NULL,
  "payoutHoldStatus" "PayoutHoldStatus" NOT NULL DEFAULT 'NONE',
  "commissionRateBps" integer NULL,
  -- The legal entity behind the merchant (architecture §2.2); NULL until the
  -- ERP links one. Several merchants (one per country or brand) may share it.
  "legalEntityId" text NULL,
  -- Set when the merchant is banned (terminal, architecture §2.1).
  "bannedAt" timestamp(3) NULL,
  "banReason" text NULL,
  -- Set only when an appeal overturns the ban: the business may apply again
  -- with this login, email and phone. The account itself stays BANNED.
  "identityReleasedAt" timestamp(3) NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantAccount_applicationId_fkey" FOREIGN KEY ("applicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantAccount_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantAccount_merchantTypeId_fkey" FOREIGN KEY ("merchantTypeId") REFERENCES "MerchantType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantAccount_userId_fkey" FOREIGN KEY ("userId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "MerchantAccount_legalEntityId_fkey" FOREIGN KEY ("legalEntityId") REFERENCES "LegalEntity" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6): BANNED carries its time. Compared as text:
  -- the migration that adds the enum value cannot use it as a value.
  CONSTRAINT "MerchantAccount_banned_check" CHECK ((("status")::text = 'BANNED') = ("bannedAt" IS NOT NULL)),
  -- Hand-written (ADR-0006 §6): only a banned account ever gives up its identity.
  CONSTRAINT "MerchantAccount_identity_released_check" CHECK ("identityReleasedAt" IS NULL OR ("status")::text = 'BANNED')
);
-- Create index "MerchantAccount_applicationId_key" to table: "MerchantAccount"
CREATE UNIQUE INDEX "MerchantAccount_applicationId_key" ON "MerchantAccount" ("applicationId");
-- Create index "MerchantAccount_businessEmail_idx" to table: "MerchantAccount"
CREATE INDEX "MerchantAccount_businessEmail_idx" ON "MerchantAccount" ("businessEmail");
-- Create index "MerchantAccount_businessEmail_key" to table: "MerchantAccount"
-- Hand-written (ADR-0006 §6), as are the phone and login keys below: unique
-- among all accounts, an upheld ban included, except one whose ban was overturned.
CREATE UNIQUE INDEX "MerchantAccount_businessEmail_key" ON "MerchantAccount" ("businessEmail") WHERE ("identityReleasedAt" IS NULL);
-- Create index "MerchantAccount_businessPhone_countryId_key" to table: "MerchantAccount"
CREATE UNIQUE INDEX "MerchantAccount_businessPhone_countryId_key" ON "MerchantAccount" ("businessPhone", "countryId") WHERE ("identityReleasedAt" IS NULL);
-- Create index "MerchantAccount_countryId_idx" to table: "MerchantAccount"
CREATE INDEX "MerchantAccount_countryId_idx" ON "MerchantAccount" ("countryId");
-- Create index "MerchantAccount_countryId_status_idx" to table: "MerchantAccount"
CREATE INDEX "MerchantAccount_countryId_status_idx" ON "MerchantAccount" ("countryId", "status");
-- Create index "MerchantAccount_createdAt_idx" to table: "MerchantAccount"
CREATE INDEX "MerchantAccount_createdAt_idx" ON "MerchantAccount" ("createdAt");
-- Create index "MerchantAccount_deletedAt_idx" to table: "MerchantAccount"
CREATE INDEX "MerchantAccount_deletedAt_idx" ON "MerchantAccount" ("deletedAt");
-- Create index "MerchantAccount_status_idx" to table: "MerchantAccount"
CREATE INDEX "MerchantAccount_status_idx" ON "MerchantAccount" ("status");
-- Create index "MerchantAccount_legalEntityId_idx" to table: "MerchantAccount"
CREATE INDEX "MerchantAccount_legalEntityId_idx" ON "MerchantAccount" ("legalEntityId");
-- Create index "MerchantAccount_userId_idx" to table: "MerchantAccount"
CREATE INDEX "MerchantAccount_userId_idx" ON "MerchantAccount" ("userId");
-- Create index "MerchantAccount_userId_key" to table: "MerchantAccount"
CREATE UNIQUE INDEX "MerchantAccount_userId_key" ON "MerchantAccount" ("userId") WHERE ("identityReleasedAt" IS NULL);
-- Create "Discount" table
CREATE TABLE "Discount" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "type" "DiscountType" NOT NULL,
  "fundingSource" "DiscountFunding" NOT NULL DEFAULT 'MERCHANT',
  "percentBps" integer NULL,
  "amountMinor" integer NULL,
  "minSubtotalMinor" integer NULL,
  "appliesToAllOutlets" boolean NOT NULL DEFAULT true,
  "appliesToAllItems" boolean NOT NULL DEFAULT true,
  "startsAt" timestamp(3) NOT NULL,
  "endsAt" timestamp(3) NULL,
  "daysOfWeek" "DayOfWeek"[] NULL,
  "startTime" text NULL,
  "endTime" text NULL,
  "budgetMinor" integer NULL,
  "spentMinor" integer NOT NULL DEFAULT 0,
  "maxRedemptions" integer NULL,
  "redemptionCount" integer NOT NULL DEFAULT 0,
  "maxPerCustomer" integer NULL,
  "isPaused" boolean NOT NULL DEFAULT false,
  "suspendedAt" timestamp(3) NULL,
  "suspendedByAdminId" text NULL,
  "suspensionReason" text NULL,
  "deletedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "Discount_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "Discount_deletedAt_idx" to table: "Discount"
CREATE INDEX "Discount_deletedAt_idx" ON "Discount" ("deletedAt");
-- Create index "Discount_endsAt_idx" to table: "Discount"
CREATE INDEX "Discount_endsAt_idx" ON "Discount" ("endsAt");
-- Create index "Discount_merchantId_idx" to table: "Discount"
CREATE INDEX "Discount_merchantId_idx" ON "Discount" ("merchantId");
-- Create index "Discount_merchantId_name_key" to table: "Discount"
CREATE UNIQUE INDEX "Discount_merchantId_name_key" ON "Discount" ("merchantId", "name");
-- Create index "Discount_startsAt_idx" to table: "Discount"
CREATE INDEX "Discount_startsAt_idx" ON "Discount" ("startsAt");
-- Create "MenuSection" table
CREATE TABLE "MenuSection" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "name" text NOT NULL,
  "position" integer NOT NULL DEFAULT 0,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "deletedAt" timestamp(3) NULL,
  -- The words of the label, as "AddOn" has them. One that is not cleared is shown
  -- to customers under a neutral heading; what is under it stays on sale.
  "reviewStatus" "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED',
  "flagReasons" text[] NULL,
  "flaggedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "reviewedByAdminId" text NULL,
  "rejectionReason" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MenuSection_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MenuSection_deletedAt_idx" to table: "MenuSection"
CREATE INDEX "MenuSection_deletedAt_idx" ON "MenuSection" ("deletedAt");
-- The target of the composite foreign keys that hold a section to its merchant.
CREATE UNIQUE INDEX "MenuSection_id_merchantId_key" ON "MenuSection" ("id", "merchantId");
-- Create index "MenuSection_merchantId_idx" to table: "MenuSection"
CREATE INDEX "MenuSection_merchantId_idx" ON "MenuSection" ("merchantId");
-- Create index "MenuSection_reviewStatus_idx" to table: "MenuSection"
CREATE INDEX "MenuSection_reviewStatus_idx" ON "MenuSection" ("reviewStatus");
-- Create index "MenuSection_merchantId_name_live_key" to table: "MenuSection"
CREATE UNIQUE INDEX "MenuSection_merchantId_name_live_key" ON "MenuSection" ("merchantId", "name") WHERE ("deletedAt" IS NULL);
-- Create "DishType" table
CREATE TABLE "DishType" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "position" integer NOT NULL DEFAULT 0,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "DishType_code_key" to table: "DishType"
CREATE UNIQUE INDEX "DishType_code_key" ON "DishType" ("code");
-- Create "MenuItemType" table
CREATE TABLE "MenuItemType" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "position" integer NOT NULL DEFAULT 0,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "MenuItemType_code_key" to table: "MenuItemType"
CREATE UNIQUE INDEX "MenuItemType_code_key" ON "MenuItemType" ("code");
-- Create "MenuItem" table
CREATE TABLE "MenuItem" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "sectionId" text NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "basePriceMinor" integer NOT NULL,
  "portionSize" text NULL,
  "reviewStatus" "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED',
  "flagReasons" text[] NULL,
  "flaggedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "reviewedByAdminId" text NULL,
  "rejectionReason" text NULL,
  "adminStatus" "MealStatus" NOT NULL DEFAULT 'ACTIVE',
  "adminSuspendedAt" timestamp(3) NULL,
  "adminBannedAt" timestamp(3) NULL,
  "deletedAt" timestamp(3) NULL,
  "merchantUpdatedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "taxCategoryId" text NULL,
  "position" integer NOT NULL DEFAULT 0,
  "prepTimeMinutes" integer NULL,
  "status" "MenuItemStatus" NOT NULL DEFAULT 'DRAFT',
  -- NULL on items older than item types; needed to activate, restore or save one.
  "typeId" text NULL,
  "ingredients" text NULL,
  -- NULL is "not declared"; set with no "MenuItemAllergen" row is "declared: none".
  "allergensDeclaredAt" timestamp(3) NULL,
  -- A combo is made of "ComboSlot"s. Set when the item is made, never changed.
  "isCombo" boolean NOT NULL DEFAULT false,
  PRIMARY KEY ("id"),
  CONSTRAINT "MenuItem_typeId_fkey" FOREIGN KEY ("typeId") REFERENCES "MenuItemType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItem_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItem_sectionId_merchantId_fkey" FOREIGN KEY ("sectionId", "merchantId") REFERENCES "MenuSection" ("id", "merchantId") ON UPDATE CASCADE ON DELETE NO ACTION,
  CONSTRAINT "MenuItem_taxCategoryId_fkey" FOREIGN KEY ("taxCategoryId") REFERENCES "TaxCategory" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MenuItem_adminStatus_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_adminStatus_idx" ON "MenuItem" ("adminStatus");
-- Create index "MenuItem_createdAt_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_createdAt_idx" ON "MenuItem" ("createdAt");
-- Create index "MenuItem_deletedAt_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_deletedAt_idx" ON "MenuItem" ("deletedAt");
-- Create index "MenuItem_id_merchantId_key" to table: "MenuItem"
CREATE UNIQUE INDEX "MenuItem_id_merchantId_key" ON "MenuItem" ("id", "merchantId");
-- Create index "MenuItem_typeId_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_typeId_idx" ON "MenuItem" ("typeId");
-- Create index "MenuItem_merchantId_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_merchantId_idx" ON "MenuItem" ("merchantId");
-- Create index "MenuItem_merchantId_name_live_key" to table: "MenuItem"
CREATE UNIQUE INDEX "MenuItem_merchantId_name_live_key" ON "MenuItem" ("merchantId", "name") WHERE ("deletedAt" IS NULL);
-- Create index "MenuItem_reviewStatus_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_reviewStatus_idx" ON "MenuItem" ("reviewStatus");
-- Create index "MenuItem_sectionId_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_sectionId_idx" ON "MenuItem" ("sectionId");
-- Create index "MenuItem_sectionId_position_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_sectionId_position_idx" ON "MenuItem" ("sectionId", "position");
-- Create index "MenuItem_taxCategoryId_idx" to table: "MenuItem"
CREATE INDEX "MenuItem_taxCategoryId_idx" ON "MenuItem" ("taxCategoryId");
-- Create "DiscountMenuItem" table
CREATE TABLE "DiscountMenuItem" (
  "discountId" text NOT NULL,
  "menuItemId" text NOT NULL,
  PRIMARY KEY ("discountId", "menuItemId"),
  CONSTRAINT "DiscountMenuItem_discountId_fkey" FOREIGN KEY ("discountId") REFERENCES "Discount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DiscountMenuItem_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "DiscountMenuItem_menuItemId_idx" to table: "DiscountMenuItem"
CREATE INDEX "DiscountMenuItem_menuItemId_idx" ON "DiscountMenuItem" ("menuItemId");
-- Create "Outlet" table
CREATE TABLE "Outlet" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "name" text NOT NULL,
  "slug" text NULL,
  "avatar" text NULL,
  "bio" text NULL,
  "coverBanner" text NULL,
  "images" text[] NULL,
  "cityId" text NOT NULL,
  "addressLine1" text NOT NULL,
  "addressLine2" text NULL,
  "postalCode" text NULL,
  "neighborhood" text NULL,
  "latitude" double precision NOT NULL,
  "longitude" double precision NOT NULL,
  "deliveryRadius" double precision NULL,
  "deliveryZones" jsonb NULL,
  "phone" text NULL,
  "email" text NULL,
  "ratings" double precision NOT NULL DEFAULT 0,
  "totalReviews" integer NOT NULL DEFAULT 0,
  "isFeatured" boolean NOT NULL DEFAULT false,
  "adminStatus" "OutletAdminStatus" NOT NULL DEFAULT 'ACTIVE',
  "adminSuspendedAt" timestamp(3) NULL,
  "adminSuspendUntil" timestamp(3) NULL,
  "adminBannedAt" timestamp(3) NULL,
  "merchantDisabledAt" timestamp(3) NULL,
  "deletedAt" timestamp(3) NULL,
  "merchantUpdatedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "reviewStatus" "OutletReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED',
  "adminReviewedBy" text NULL,
  "flagReasons" text[] NULL,
  "flaggedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "isMainOutlet" boolean NOT NULL DEFAULT false,
  "temporarilyClosedUntil" timestamp(3) NULL,
  "rejectionReason" text NULL,
  "adminSuspensionReason" text NULL,
  "adminBanReason" text NULL,
  "clearanceStatus" "OutletClearanceStatus" NOT NULL DEFAULT 'PENDING_DOCUMENTS',
  "clearanceUpdatedAt" timestamp(3) NULL,
  "deliveryFeeMinor" integer NULL,
  "minimumOrderMinor" integer NULL,
  -- The outlet lifecycle (architecture §2.3), written by the Go merchant
  -- module only. SUSPENDED while any OutletSuspension is active (PLAN I-4).
  -- "adminStatus" is legacy: ACTIVE on every row and written by nobody since
  -- Part 3. It goes with the contract migration, after its Express readers.
  "status" "OutletStatus" NOT NULL DEFAULT 'PENDING_ACTIVATION',
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "activatedAt" timestamp(3) NULL,
  "activatedByAdminId" text NULL,
  "decommissionedAt" timestamp(3) NULL,
  "decommissionReason" text NULL,
  "decommissionedByAdminId" text NULL,
  -- The outlet's operating format (architecture §3, §6); NULL until the
  -- outlet application asks for it (Part 2).
  "operatingFormatId" text NULL,
  -- true: the outlet trades its merchant's default week
  -- ("MerchantOperatingHours") and not its own, which is kept (Part 4).
  "inheritsOperatingHours" boolean NOT NULL DEFAULT false,
  PRIMARY KEY ("id"),
  CONSTRAINT "Outlet_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- An outlet is never deleted with its merchant: lifecycle ends it.
  CONSTRAINT "Outlet_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "Outlet_operatingFormatId_fkey" FOREIGN KEY ("operatingFormatId") REFERENCES "OperatingFormat" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "Outlet_activatedByAdminId_fkey" FOREIGN KEY ("activatedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "Outlet_decommissionedByAdminId_fkey" FOREIGN KEY ("decommissionedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6): DECOMMISSIONED carries its time and reason.
  CONSTRAINT "Outlet_decommissioned_check" CHECK (("status" = 'DECOMMISSIONED'::"OutletStatus") = ("decommissionedAt" IS NOT NULL AND "decommissionReason" IS NOT NULL))
);
-- Create index "Outlet_adminStatus_idx" to table: "Outlet"
CREATE INDEX "Outlet_adminStatus_idx" ON "Outlet" ("adminStatus");
-- Create index "Outlet_cityId_idx" to table: "Outlet"
CREATE INDEX "Outlet_cityId_idx" ON "Outlet" ("cityId");
-- Create index "Outlet_clearanceStatus_idx" to table: "Outlet"
CREATE INDEX "Outlet_clearanceStatus_idx" ON "Outlet" ("clearanceStatus");
-- Create index "Outlet_latitude_longitude_idx" to table: "Outlet"
CREATE INDEX "Outlet_latitude_longitude_idx" ON "Outlet" ("latitude", "longitude");
-- Create index "Outlet_merchantId_idx" to table: "Outlet"
CREATE INDEX "Outlet_merchantId_idx" ON "Outlet" ("merchantId");
-- Create index "Outlet_id_merchantId_key" to table: "Outlet"
-- The target of composite FKs that keep an outlet reference inside its merchant.
CREATE UNIQUE INDEX "Outlet_id_merchantId_key" ON "Outlet" ("id", "merchantId");
-- Create index "Outlet_status_idx" to table: "Outlet"
CREATE INDEX "Outlet_status_idx" ON "Outlet" ("status");
-- Create index "Outlet_merchantId_name_key" to table: "Outlet"
CREATE UNIQUE INDEX "Outlet_merchantId_name_key" ON "Outlet" ("merchantId", "name");
-- Create index "Outlet_slug_idx" to table: "Outlet"
CREATE INDEX "Outlet_slug_idx" ON "Outlet" ("slug");
-- Create index "Outlet_slug_key" to table: "Outlet"
CREATE UNIQUE INDEX "Outlet_slug_key" ON "Outlet" ("slug");
-- Create "DiscountOutlet" table
CREATE TABLE "DiscountOutlet" (
  "discountId" text NOT NULL,
  "outletId" text NOT NULL,
  PRIMARY KEY ("discountId", "outletId"),
  CONSTRAINT "DiscountOutlet_discountId_fkey" FOREIGN KEY ("discountId") REFERENCES "Discount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DiscountOutlet_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "DiscountOutlet_outletId_idx" to table: "DiscountOutlet"
CREATE INDEX "DiscountOutlet_outletId_idx" ON "DiscountOutlet" ("outletId");
-- Create "DocumentTypeConfig" table
CREATE TABLE "DocumentTypeConfig" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "name" text NOT NULL,
  "code" text NOT NULL,
  "description" text NULL,
  "scope" "DocumentScope" NOT NULL,
  "isInheritable" boolean NOT NULL DEFAULT false,
  "countryId" text NOT NULL,
  "cityId" text NULL,
  "isRequired" boolean NOT NULL DEFAULT true,
  "requiresExpiry" boolean NOT NULL DEFAULT true,
  "expiryWarningDays" integer NOT NULL DEFAULT 30,
  "instructions" text NULL,
  "sampleUrl" text NULL,
  "status" "DocumentTypeStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "deactivatedAt" timestamp(3) NULL,
  "deactivatedByAdminId" text NULL,
  "deactivationReason" text NULL,
  "complianceSeverity" "DocumentComplianceSeverity" NOT NULL DEFAULT 'MEDIUM',
  "gracePeriodDays" integer NOT NULL DEFAULT 0,
  "enforcedFrom" timestamp(3) NULL,
  "activatedAt" timestamp(3) NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "DocumentTypeConfig_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "DocumentTypeConfig_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Create index "DocumentTypeConfig_cityId_idx" to table: "DocumentTypeConfig"
CREATE INDEX "DocumentTypeConfig_cityId_idx" ON "DocumentTypeConfig" ("cityId");
-- Create index "DocumentTypeConfig_code_countryId_cityId_key" to table: "DocumentTypeConfig"
CREATE UNIQUE INDEX "DocumentTypeConfig_code_countryId_cityId_key" ON "DocumentTypeConfig" ("code", "countryId", "cityId");
-- Create index "DocumentTypeConfig_countryId_idx" to table: "DocumentTypeConfig"
CREATE INDEX "DocumentTypeConfig_countryId_idx" ON "DocumentTypeConfig" ("countryId");
-- Create index "DocumentTypeConfig_scope_countryId_cityId_idx" to table: "DocumentTypeConfig"
CREATE INDEX "DocumentTypeConfig_scope_countryId_cityId_idx" ON "DocumentTypeConfig" ("scope", "countryId", "cityId");
-- Create "DocumentTypeMerchantType" table
CREATE TABLE "DocumentTypeMerchantType" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "documentTypeId" text NOT NULL,
  "merchantTypeId" text NOT NULL,
  "isRequired" boolean NOT NULL DEFAULT true,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "DocumentTypeMerchantType_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "DocumentTypeMerchantType_merchantTypeId_fkey" FOREIGN KEY ("merchantTypeId") REFERENCES "MerchantType" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Create index "DocumentTypeMerchantType_documentTypeId_idx" to table: "DocumentTypeMerchantType"
CREATE INDEX "DocumentTypeMerchantType_documentTypeId_idx" ON "DocumentTypeMerchantType" ("documentTypeId");
-- Create index "DocumentTypeMerchantType_documentTypeId_merchantTypeId_key" to table: "DocumentTypeMerchantType"
CREATE UNIQUE INDEX "DocumentTypeMerchantType_documentTypeId_merchantTypeId_key" ON "DocumentTypeMerchantType" ("documentTypeId", "merchantTypeId");
-- Create index "DocumentTypeMerchantType_merchantTypeId_idx" to table: "DocumentTypeMerchantType"
CREATE INDEX "DocumentTypeMerchantType_merchantTypeId_idx" ON "DocumentTypeMerchantType" ("merchantTypeId");
-- Create "HeroPromotion" table
CREATE TABLE "HeroPromotion" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "scope" "HeroPromotionScope" NOT NULL,
  "marketplaceAreaId" text NULL,
  "countryId" text NULL,
  "eyebrow" text NULL,
  "headline" text NOT NULL,
  "subheadline" text NULL,
  "ctaLabel" text NULL,
  "ctaHref" text NULL,
  "imageKey" text NULL,
  "originalImageKey" text NULL,
  "imageWidth" integer NULL,
  "imageHeight" integer NULL,
  "imageBlurDataUrl" text NULL,
  "imageAlt" text NULL,
  "status" "HeroPromotionStatus" NOT NULL DEFAULT 'DRAFT',
  "priority" integer NOT NULL DEFAULT 0,
  "startsAt" timestamp(3) NULL,
  "endsAt" timestamp(3) NULL,
  "publishedAt" timestamp(3) NULL,
  "createdByAdminId" text NULL,
  "updatedByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "deletedAt" timestamp(3) NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "HeroPromotion_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "HeroPromotion_marketplaceAreaId_status_idx" to table: "HeroPromotion"
CREATE INDEX "HeroPromotion_marketplaceAreaId_status_idx" ON "HeroPromotion" ("marketplaceAreaId", "status");
-- Create index "HeroPromotion_countryId_status_idx" to table: "HeroPromotion"
CREATE INDEX "HeroPromotion_countryId_status_idx" ON "HeroPromotion" ("countryId", "status");
-- Create index "HeroPromotion_deletedAt_idx" to table: "HeroPromotion"
CREATE INDEX "HeroPromotion_deletedAt_idx" ON "HeroPromotion" ("deletedAt");
-- Create index "HeroPromotion_status_scope_startsAt_endsAt_idx" to table: "HeroPromotion"
CREATE INDEX "HeroPromotion_status_scope_startsAt_endsAt_idx" ON "HeroPromotion" ("status", "scope", "startsAt", "endsAt");
-- Create "Meal" table
CREATE TABLE "Meal" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "outletId" text NOT NULL,
  "adminStatus" "MealStatus" NOT NULL DEFAULT 'ACTIVE',
  "adminSuspendedAt" timestamp(3) NULL,
  "adminBannedAt" timestamp(3) NULL,
  "deletedAt" timestamp(3) NULL,
  "merchantUpdatedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "menuItemId" text NOT NULL,
  "priceMinorOverride" integer NULL,
  "isAvailable" boolean NOT NULL DEFAULT true,
  "adminHiddenAt" timestamp(3) NULL,
  "merchantId" text NOT NULL,
  -- The outlet's price rule: "priceMinorOverride" is its own price, these two
  -- change the item's by an amount or by basis points. All NULL: the item's price.
  "priceAdjustmentMinor" integer NULL,
  "priceAdjustmentBps" integer NULL,
  -- With "isAvailable" false: sold out until then. NULL: until somebody says so.
  "soldOutUntil" timestamp(3) NULL,
  -- The section it is shown in at this outlet. NULL: the item's.
  "sectionId" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "Meal_sectionId_merchantId_fkey" FOREIGN KEY ("sectionId", "merchantId") REFERENCES "MenuSection" ("id", "merchantId") ON UPDATE CASCADE ON DELETE NO ACTION,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "Meal_price_rule_check" CHECK (
    num_nonnulls("priceMinorOverride", "priceAdjustmentMinor", "priceAdjustmentBps") <= 1
    AND ("priceAdjustmentMinor" IS NULL OR "priceAdjustmentMinor" <> 0)
    AND ("priceAdjustmentBps" IS NULL OR ("priceAdjustmentBps" <> 0 AND "priceAdjustmentBps" > -10000))),
  CONSTRAINT "Meal_soldOutUntil_check" CHECK ("soldOutUntil" IS NULL OR NOT "isAvailable"),
  CONSTRAINT "Meal_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "Meal_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "Meal_adminStatus_idx" to table: "Meal"
CREATE INDEX "Meal_adminStatus_idx" ON "Meal" ("adminStatus");
-- Create index "Meal_createdAt_idx" to table: "Meal"
CREATE INDEX "Meal_createdAt_idx" ON "Meal" ("createdAt");
-- Create index "Meal_deletedAt_idx" to table: "Meal"
CREATE INDEX "Meal_deletedAt_idx" ON "Meal" ("deletedAt");
-- Create index "Meal_id_outletId_key" to table: "Meal"
CREATE UNIQUE INDEX "Meal_id_outletId_key" ON "Meal" ("id", "outletId");
-- Create index "Meal_menuItemId_idx" to table: "Meal"
CREATE INDEX "Meal_menuItemId_idx" ON "Meal" ("menuItemId");
-- Create index "Meal_outletId_idx" to table: "Meal"
CREATE INDEX "Meal_outletId_idx" ON "Meal" ("outletId");
-- Create index "Meal_sectionId_idx" to table: "Meal"
CREATE INDEX "Meal_sectionId_idx" ON "Meal" ("sectionId");
-- Create index "Meal_outletId_menuItemId_key" to table: "Meal"
CREATE UNIQUE INDEX "Meal_outletId_menuItemId_key" ON "Meal" ("outletId", "menuItemId");
-- Create "MealEscalation" table
CREATE TABLE "MealEscalation" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "mealId" text NOT NULL,
  "menuItemId" text NOT NULL,
  "outletId" text NOT NULL,
  "countryId" text NOT NULL,
  "requestedAction" text NULL,
  "note" text NOT NULL,
  "status" "MealEscalationStatus" NOT NULL DEFAULT 'PENDING',
  "createdById" text NOT NULL,
  "assignedToId" text NOT NULL,
  "resolvedById" text NULL,
  "resolvedAt" timestamp(3) NULL,
  "resolutionNote" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MealEscalation_assignedToId_fkey" FOREIGN KEY ("assignedToId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MealEscalation_createdById_fkey" FOREIGN KEY ("createdById") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MealEscalation_mealId_fkey" FOREIGN KEY ("mealId") REFERENCES "Meal" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MealEscalation_resolvedById_fkey" FOREIGN KEY ("resolvedById") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "MealEscalation_assignedToId_status_idx" to table: "MealEscalation"
CREATE INDEX "MealEscalation_assignedToId_status_idx" ON "MealEscalation" ("assignedToId", "status");
-- Create index "MealEscalation_countryId_status_idx" to table: "MealEscalation"
CREATE INDEX "MealEscalation_countryId_status_idx" ON "MealEscalation" ("countryId", "status");
-- Create index "MealEscalation_mealId_idx" to table: "MealEscalation"
CREATE INDEX "MealEscalation_mealId_idx" ON "MealEscalation" ("mealId");
-- Create "MealPlan" table
CREATE TABLE "MealPlan" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "outletId" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "images" text[] NULL,
  "isPublished" boolean NOT NULL DEFAULT false,
  "isFeatured" boolean NOT NULL DEFAULT false,
  "adminStatus" "MealStatus" NOT NULL DEFAULT 'ACTIVE',
  "adminSuspendedAt" timestamp(3) NULL,
  "adminBannedAt" timestamp(3) NULL,
  "deletedAt" timestamp(3) NULL,
  "merchantUpdatedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "endsAt" timestamp(3) NULL,
  "startsAt" timestamp(3) NULL,
  "subscriptionWindowEnd" timestamp(3) NULL,
  "priceMinor" integer NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "MealPlan_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MealPlan_adminStatus_idx" to table: "MealPlan"
CREATE INDEX "MealPlan_adminStatus_idx" ON "MealPlan" ("adminStatus");
-- Create index "MealPlan_createdAt_idx" to table: "MealPlan"
CREATE INDEX "MealPlan_createdAt_idx" ON "MealPlan" ("createdAt");
-- Create index "MealPlan_deletedAt_idx" to table: "MealPlan"
CREATE INDEX "MealPlan_deletedAt_idx" ON "MealPlan" ("deletedAt");
-- Create index "MealPlan_outletId_idx" to table: "MealPlan"
CREATE INDEX "MealPlan_outletId_idx" ON "MealPlan" ("outletId");
-- Create index "MealPlan_outletId_name_key" to table: "MealPlan"
CREATE UNIQUE INDEX "MealPlan_outletId_name_key" ON "MealPlan" ("outletId", "name");
-- Create "MealPlanBatchZone" table
CREATE TABLE "MealPlanBatchZone" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "mealPlanId" text NOT NULL,
  "cityId" text NOT NULL,
  "boundaries" jsonb NOT NULL,
  "windowStart" text NOT NULL,
  "windowEnd" text NOT NULL,
  "subscriberCount" integer NOT NULL DEFAULT 0,
  "status" "BatchZoneStatus" NOT NULL DEFAULT 'PENDING',
  "computedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "assignedAt" timestamp(3) NULL,
  "completedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MealPlanBatchZone_mealPlanId_fkey" FOREIGN KEY ("mealPlanId") REFERENCES "MealPlan" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MealPlanBatchZone_cityId_idx" to table: "MealPlanBatchZone"
CREATE INDEX "MealPlanBatchZone_cityId_idx" ON "MealPlanBatchZone" ("cityId");
-- Create index "MealPlanBatchZone_code_key" to table: "MealPlanBatchZone"
CREATE UNIQUE INDEX "MealPlanBatchZone_code_key" ON "MealPlanBatchZone" ("code");
-- Create index "MealPlanBatchZone_mealPlanId_idx" to table: "MealPlanBatchZone"
CREATE INDEX "MealPlanBatchZone_mealPlanId_idx" ON "MealPlanBatchZone" ("mealPlanId");
-- Create index "MealPlanBatchZone_status_idx" to table: "MealPlanBatchZone"
CREATE INDEX "MealPlanBatchZone_status_idx" ON "MealPlanBatchZone" ("status");
-- Create "MealPlanMeal" table
CREATE TABLE "MealPlanMeal" (
  "mealPlanId" text NOT NULL,
  "mealId" text NOT NULL,
  PRIMARY KEY ("mealPlanId", "mealId"),
  CONSTRAINT "MealPlanMeal_mealId_fkey" FOREIGN KEY ("mealId") REFERENCES "Meal" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MealPlanMeal_mealPlanId_fkey" FOREIGN KEY ("mealPlanId") REFERENCES "MealPlan" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MealPlanMeal_mealId_idx" to table: "MealPlanMeal"
CREATE INDEX "MealPlanMeal_mealId_idx" ON "MealPlanMeal" ("mealId");
-- Create "MealPlanSubscription" table
CREATE TABLE "MealPlanSubscription" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "mealPlanId" text NOT NULL,
  "consumerId" text NOT NULL,
  "batchZoneId" text NULL,
  "addressLine1" text NOT NULL,
  "addressLine2" text NULL,
  "latitude" double precision NOT NULL,
  "longitude" double precision NOT NULL,
  "status" "MealPlanSubscriptionStatus" NOT NULL DEFAULT 'ACTIVE',
  "subscribedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "cancelledAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MealPlanSubscription_mealPlanId_fkey" FOREIGN KEY ("mealPlanId") REFERENCES "MealPlan" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MealPlanSubscription_batchZoneId_idx" to table: "MealPlanSubscription"
CREATE INDEX "MealPlanSubscription_batchZoneId_idx" ON "MealPlanSubscription" ("batchZoneId");
-- Create index "MealPlanSubscription_consumerId_idx" to table: "MealPlanSubscription"
CREATE INDEX "MealPlanSubscription_consumerId_idx" ON "MealPlanSubscription" ("consumerId");
-- Create index "MealPlanSubscription_mealPlanId_consumerId_key" to table: "MealPlanSubscription"
CREATE UNIQUE INDEX "MealPlanSubscription_mealPlanId_consumerId_key" ON "MealPlanSubscription" ("mealPlanId", "consumerId");
-- Create index "MealPlanSubscription_mealPlanId_idx" to table: "MealPlanSubscription"
CREATE INDEX "MealPlanSubscription_mealPlanId_idx" ON "MealPlanSubscription" ("mealPlanId");
-- Create index "MealPlanSubscription_status_idx" to table: "MealPlanSubscription"
CREATE INDEX "MealPlanSubscription_status_idx" ON "MealPlanSubscription" ("status");
-- Create "MenuItemCuisine" table
CREATE TABLE "MenuItemCuisine" (
  "menuItemId" text NOT NULL,
  "cuisineId" text NOT NULL,
  PRIMARY KEY ("menuItemId", "cuisineId"),
  CONSTRAINT "MenuItemCuisine_cuisineId_fkey" FOREIGN KEY ("cuisineId") REFERENCES "Cuisine" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItemCuisine_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MenuItemCuisine_cuisineId_idx" to table: "MenuItemCuisine"
CREATE INDEX "MenuItemCuisine_cuisineId_idx" ON "MenuItemCuisine" ("cuisineId");
-- Create "MenuItemDietaryTag" table
CREATE TABLE "MenuItemDietaryTag" (
  "menuItemId" text NOT NULL,
  "dietaryTagId" text NOT NULL,
  PRIMARY KEY ("menuItemId", "dietaryTagId"),
  CONSTRAINT "MenuItemDietaryTag_dietaryTagId_fkey" FOREIGN KEY ("dietaryTagId") REFERENCES "DietaryTag" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItemDietaryTag_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MenuItemDietaryTag_dietaryTagId_idx" to table: "MenuItemDietaryTag"
CREATE INDEX "MenuItemDietaryTag_dietaryTagId_idx" ON "MenuItemDietaryTag" ("dietaryTagId");
-- Create "MenuItemDishType" table: what form an item takes. "position" is its place among the item's
-- own, which the key and the CHECK hold to three.
CREATE TABLE "MenuItemDishType" (
  "menuItemId" text NOT NULL,
  "dishTypeId" text NOT NULL,
  "position" integer NOT NULL,
  PRIMARY KEY ("menuItemId", "dishTypeId"),
  CONSTRAINT "MenuItemDishType_dishTypeId_fkey" FOREIGN KEY ("dishTypeId") REFERENCES "DishType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItemDishType_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "MenuItemDishType_position_check" CHECK ("position" BETWEEN 0 AND 2)
);
-- Create index "MenuItemDishType_dishTypeId_idx" to table: "MenuItemDishType"
CREATE INDEX "MenuItemDishType_dishTypeId_idx" ON "MenuItemDishType" ("dishTypeId");
-- Create index "MenuItemDishType_menuItemId_position_key" to table: "MenuItemDishType"
CREATE UNIQUE INDEX "MenuItemDishType_menuItemId_position_key" ON "MenuItemDishType" ("menuItemId", "position");
-- Create "MenuItemImage" table
CREATE TABLE "MenuItemImage" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "menuItemId" text NOT NULL,
  "position" integer NOT NULL,
  "originalKey" text NOT NULL,
  "imageKey" text NOT NULL,
  "width" integer NOT NULL,
  "height" integer NOT NULL,
  "blurDataUrl" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MenuItemImage_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MenuItemImage_imageKey_key" to table: "MenuItemImage"
CREATE UNIQUE INDEX "MenuItemImage_imageKey_key" ON "MenuItemImage" ("imageKey");
-- Create index "MenuItemImage_menuItemId_position_key" to table: "MenuItemImage"
CREATE UNIQUE INDEX "MenuItemImage_menuItemId_position_key" ON "MenuItemImage" ("menuItemId", "position");
-- Create index "MenuItemImage_originalKey_key" to table: "MenuItemImage"
CREATE UNIQUE INDEX "MenuItemImage_originalKey_key" ON "MenuItemImage" ("originalKey");
-- Create "ModifierGroup" table
CREATE TABLE "ModifierGroup" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "minSelect" integer NOT NULL DEFAULT 0,
  "maxSelect" integer NOT NULL DEFAULT 1,
  "reviewStatus" "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED',
  "flagReasons" text[] NULL,
  "flaggedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "reviewedByAdminId" text NULL,
  "rejectionReason" text NULL,
  "deletedAt" timestamp(3) NULL,
  "merchantUpdatedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "kind" "ModifierGroupKind" NOT NULL DEFAULT 'MODIFIER',
  PRIMARY KEY ("id"),
  CONSTRAINT "ModifierGroup_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6): a variant picks exactly one; an add-on is always optional.
  CONSTRAINT "ModifierGroup_selection_check" CHECK (
    "minSelect" >= 0 AND "maxSelect" >= 1 AND "minSelect" <= "maxSelect"
    AND ("kind" <> 'VARIANT' OR ("minSelect" = 1 AND "maxSelect" = 1))
    AND ("kind" <> 'ADD_ON' OR "minSelect" = 0))
);
-- Create index "ModifierGroup_id_merchantId_key" to table: "ModifierGroup"
CREATE UNIQUE INDEX "ModifierGroup_id_merchantId_key" ON "ModifierGroup" ("id", "merchantId");
-- Create index "ModifierGroup_deletedAt_idx" to table: "ModifierGroup"
CREATE INDEX "ModifierGroup_deletedAt_idx" ON "ModifierGroup" ("deletedAt");
-- Create index "ModifierGroup_merchantId_idx" to table: "ModifierGroup"
CREATE INDEX "ModifierGroup_merchantId_idx" ON "ModifierGroup" ("merchantId");
-- Create index "ModifierGroup_reviewStatus_idx" to table: "ModifierGroup"
CREATE INDEX "ModifierGroup_reviewStatus_idx" ON "ModifierGroup" ("reviewStatus");
-- Create "MenuItemModifierGroup" table
CREATE TABLE "MenuItemModifierGroup" (
  "menuItemId" text NOT NULL,
  "groupId" text NOT NULL,
  "position" integer NOT NULL DEFAULT 0,
  -- Of both sides: the composite foreign keys refuse a link across merchants.
  "merchantId" text NOT NULL,
  PRIMARY KEY ("menuItemId", "groupId"),
  CONSTRAINT "MenuItemModifierGroup_groupId_merchantId_fkey" FOREIGN KEY ("groupId", "merchantId") REFERENCES "ModifierGroup" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItemModifierGroup_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MenuItemModifierGroup_groupId_idx" to table: "MenuItemModifierGroup"
CREATE INDEX "MenuItemModifierGroup_groupId_idx" ON "MenuItemModifierGroup" ("groupId");
-- Create "MerchantAppeal" table
CREATE TABLE "MerchantAppeal" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "applicationId" text NULL,
  "merchantId" text NULL,
  "subjectType" "AppealSubjectType" NOT NULL,
  "reason" text NOT NULL,
  "status" "AppealStatus" NOT NULL DEFAULT 'OPEN',
  "assignedReviewerId" text NULL,
  "assignedAt" timestamp(3) NULL,
  "resolvedAt" timestamp(3) NULL,
  "resolvedByAdminId" text NULL,
  "resolutionNote" text NULL,
  "createdByAdminId" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "escalatedByAdminId" text NULL,
  "escalatedAt" timestamp(3) NULL,
  "escalationReason" text NULL,
  "claimedFromEscalation" boolean NOT NULL DEFAULT false,
  "staleNotifiedAt" timestamp(3) NULL,
  -- Who took the appealed decision, captured when the appeal is logged (NULL:
  -- not recorded), and why this person resolves it when they took that decision
  -- themselves or nobody knows who did (PLAN I-9).
  "originalDecisionByAdminId" text NULL,
  "sameReviewerJustification" text NULL,
  PRIMARY KEY ("id"),
  -- An appeal is history: it outlives nothing it refers to.
  CONSTRAINT "MerchantAppeal_applicationId_fkey" FOREIGN KEY ("applicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantAppeal_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6): a rejection appeal names an application; the others a merchant.
  CONSTRAINT "MerchantAppeal_subject_check" CHECK (
    (("subjectType" = 'APPLICATION_REJECTION'::"AppealSubjectType") = ("applicationId" IS NOT NULL))
    AND (("subjectType" = 'APPLICATION_REJECTION'::"AppealSubjectType") = ("merchantId" IS NULL)))
);
-- Create index "MerchantAppeal_applicationId_open_key" to table: "MerchantAppeal"
-- Hand-written (ADR-0006 §6): one open appeal per subject.
CREATE UNIQUE INDEX "MerchantAppeal_applicationId_open_key" ON "MerchantAppeal" ("applicationId") WHERE ("status" IN ('OPEN'::"AppealStatus", 'UNDER_REVIEW'::"AppealStatus", 'ESCALATED'::"AppealStatus"));
-- Create index "MerchantAppeal_merchantId_subjectType_open_key" to table: "MerchantAppeal"
CREATE UNIQUE INDEX "MerchantAppeal_merchantId_subjectType_open_key" ON "MerchantAppeal" ("merchantId", "subjectType") WHERE ("status" IN ('OPEN'::"AppealStatus", 'UNDER_REVIEW'::"AppealStatus", 'ESCALATED'::"AppealStatus"));
-- Create index "MerchantAppeal_applicationId_idx" to table: "MerchantAppeal"
CREATE INDEX "MerchantAppeal_applicationId_idx" ON "MerchantAppeal" ("applicationId");
-- Create index "MerchantAppeal_assignedReviewerId_status_idx" to table: "MerchantAppeal"
CREATE INDEX "MerchantAppeal_assignedReviewerId_status_idx" ON "MerchantAppeal" ("assignedReviewerId", "status");
-- Create index "MerchantAppeal_escalatedByAdminId_status_idx" to table: "MerchantAppeal"
CREATE INDEX "MerchantAppeal_escalatedByAdminId_status_idx" ON "MerchantAppeal" ("escalatedByAdminId", "status");
-- Create index "MerchantAppeal_merchantId_idx" to table: "MerchantAppeal"
CREATE INDEX "MerchantAppeal_merchantId_idx" ON "MerchantAppeal" ("merchantId");
-- Create index "MerchantAppeal_status_idx" to table: "MerchantAppeal"
CREATE INDEX "MerchantAppeal_status_idx" ON "MerchantAppeal" ("status");
-- Create "MerchantCommissionRateHistory" table
CREATE TABLE "MerchantCommissionRateHistory" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "reason" text NULL,
  "changedByAdminId" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "previousRateBps" integer NULL,
  "newRateBps" integer NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantCommissionRateHistory_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantCommissionRateHistory_createdAt_idx" to table: "MerchantCommissionRateHistory"
CREATE INDEX "MerchantCommissionRateHistory_createdAt_idx" ON "MerchantCommissionRateHistory" ("createdAt");
-- Create index "MerchantCommissionRateHistory_merchantId_idx" to table: "MerchantCommissionRateHistory"
CREATE INDEX "MerchantCommissionRateHistory_merchantId_idx" ON "MerchantCommissionRateHistory" ("merchantId");
-- Create "MerchantComplianceCase" table
CREATE TABLE "MerchantComplianceCase" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  -- The outlet, for an outlet-level requirement; NULL: the merchant's own.
  "outletId" text NULL,
  "documentTypeId" text NOT NULL,
  "issueType" "ComplianceIssueKind" NOT NULL,
  "severity" "DocumentComplianceSeverity" NOT NULL,
  "status" "ComplianceCaseStatus" NOT NULL DEFAULT 'OPEN',
  "assignedReviewerId" text NULL,
  "assignedAt" timestamp(3) NULL,
  "escalatedByAdminId" text NULL,
  "escalatedAt" timestamp(3) NULL,
  "escalationReason" text NULL,
  "resolvedAt" timestamp(3) NULL,
  "resolvedByAdminId" text NULL,
  "resolutionNote" text NULL,
  "notifiedCount" integer NOT NULL DEFAULT 0,
  "lastNotifiedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "claimedFromEscalation" boolean NOT NULL DEFAULT false,
  "staleNotifiedAt" timestamp(3) NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantComplianceCase_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantComplianceCase_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantComplianceCase_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantComplianceCase_assignedReviewerId_status_idx" to table: "MerchantComplianceCase"
CREATE INDEX "MerchantComplianceCase_assignedReviewerId_status_idx" ON "MerchantComplianceCase" ("assignedReviewerId", "status");
-- Create index "MerchantComplianceCase_documentTypeId_idx" to table: "MerchantComplianceCase"
CREATE INDEX "MerchantComplianceCase_documentTypeId_idx" ON "MerchantComplianceCase" ("documentTypeId");
-- Create index "MerchantComplianceCase_escalatedByAdminId_status_idx" to table: "MerchantComplianceCase"
CREATE INDEX "MerchantComplianceCase_escalatedByAdminId_status_idx" ON "MerchantComplianceCase" ("escalatedByAdminId", "status");
-- Create index "MerchantComplianceCase_merchantId_idx" to table: "MerchantComplianceCase"
CREATE INDEX "MerchantComplianceCase_merchantId_idx" ON "MerchantComplianceCase" ("merchantId");
-- Create index "MerchantComplianceCase_status_idx" to table: "MerchantComplianceCase"
CREATE INDEX "MerchantComplianceCase_status_idx" ON "MerchantComplianceCase" ("status");
-- Create index "MerchantComplianceCase_outletId_idx" to table: "MerchantComplianceCase"
CREATE INDEX "MerchantComplianceCase_outletId_idx" ON "MerchantComplianceCase" ("outletId");
-- Hand-written (ADR-0006 §6): one unresolved case per subject and document type.
-- Create index "MerchantComplianceCase_merchant_documentTypeId_open_key" to table: "MerchantComplianceCase"
CREATE UNIQUE INDEX "MerchantComplianceCase_merchant_documentTypeId_open_key" ON "MerchantComplianceCase" ("merchantId", "documentTypeId") WHERE ("outletId" IS NULL AND "status" <> 'RESOLVED');
-- Create index "MerchantComplianceCase_outlet_documentTypeId_open_key" to table: "MerchantComplianceCase"
CREATE UNIQUE INDEX "MerchantComplianceCase_outlet_documentTypeId_open_key" ON "MerchantComplianceCase" ("outletId", "documentTypeId") WHERE ("outletId" IS NOT NULL AND "status" <> 'RESOLVED');
-- Create "MerchantComplianceWaiver" table
CREATE TABLE "MerchantComplianceWaiver" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  -- The outlet, for an outlet-level requirement; NULL: the merchant's own.
  "outletId" text NULL,
  "documentTypeId" text NOT NULL,
  "reason" text NOT NULL,
  "expiresAt" timestamp(3) NOT NULL,
  "grantedByAdminId" text NOT NULL,
  "revokedAt" timestamp(3) NULL,
  "revokedByAdminId" text NULL,
  "revokedReason" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantComplianceWaiver_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantComplianceWaiver_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantComplianceWaiver_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantComplianceWaiver_documentTypeId_idx" to table: "MerchantComplianceWaiver"
CREATE INDEX "MerchantComplianceWaiver_documentTypeId_idx" ON "MerchantComplianceWaiver" ("documentTypeId");
-- Create index "MerchantComplianceWaiver_expiresAt_idx" to table: "MerchantComplianceWaiver"
CREATE INDEX "MerchantComplianceWaiver_expiresAt_idx" ON "MerchantComplianceWaiver" ("expiresAt");
-- Create index "MerchantComplianceWaiver_merchantId_idx" to table: "MerchantComplianceWaiver"
CREATE INDEX "MerchantComplianceWaiver_merchantId_idx" ON "MerchantComplianceWaiver" ("merchantId");
-- Create index "MerchantComplianceWaiver_outletId_idx" to table: "MerchantComplianceWaiver"
CREATE INDEX "MerchantComplianceWaiver_outletId_idx" ON "MerchantComplianceWaiver" ("outletId");
-- Create "MerchantPayoutAccount" table
CREATE TABLE "MerchantPayoutAccount" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "isDefault" boolean NOT NULL DEFAULT false,
  "bankName" text NULL,
  "branchName" text NULL,
  "bankCode" text NULL,
  "accountNumber" text NULL,
  "swiftCode" text NULL,
  "iban" text NULL,
  "routingNumber" text NULL,
  "mobileNetwork" text NULL,
  "mobileNumber" text NULL,
  "paypalEmail" text NULL,
  "stripeAccountId" text NULL,
  "verifiedAt" timestamp(3) NULL,
  "isActive" boolean NOT NULL DEFAULT true,
  "deletedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "accountHolderName" text NULL,
  "countryPaymentMethodId" text NOT NULL,
  "failureReason" text NULL,
  "verificationMeta" jsonb NULL,
  "verificationMethod" text NULL,
  "verificationRef" text NULL,
  "verificationStatus" "PayoutVerificationStatus" NOT NULL DEFAULT 'PENDING',
  "verifiedBy" text NULL,
  "accountNumberHash" text NULL,
  "maskedDetails" jsonb NULL,
  "mobileNumberHash" text NULL,
  "nameMatchScore" double precision NULL,
  "riskFlags" text[] NULL,
  "branchCode" text NULL,
  "verificationFailureCode" text NULL,
  "reviewedById" text NULL,
  "reviewedAt" timestamp(3) NULL,
  "assignedReviewerId" text NULL,
  "assignedAt" timestamp(3) NULL,
  "escalatedByAdminId" text NULL,
  "escalatedAt" timestamp(3) NULL,
  "escalationReason" text NULL,
  "claimedFromEscalation" boolean NOT NULL DEFAULT false,
  "deactivatedAt" timestamp(3) NULL,
  "deactivationReason" text NULL,
  "deactivatedById" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantPayoutAccount_countryPaymentMethodId_fkey" FOREIGN KEY ("countryPaymentMethodId") REFERENCES "CountryPaymentMethod" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantPayoutAccount_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantPayoutAccount_accountNumberHash_idx" to table: "MerchantPayoutAccount"
CREATE INDEX "MerchantPayoutAccount_accountNumberHash_idx" ON "MerchantPayoutAccount" ("accountNumberHash");
-- Create index "MerchantPayoutAccount_assignedReviewerId_idx" to table: "MerchantPayoutAccount"
CREATE INDEX "MerchantPayoutAccount_assignedReviewerId_idx" ON "MerchantPayoutAccount" ("assignedReviewerId");
-- Create index "MerchantPayoutAccount_countryPaymentMethodId_idx" to table: "MerchantPayoutAccount"
CREATE INDEX "MerchantPayoutAccount_countryPaymentMethodId_idx" ON "MerchantPayoutAccount" ("countryPaymentMethodId");
-- Create index "MerchantPayoutAccount_isActive_idx" to table: "MerchantPayoutAccount"
CREATE INDEX "MerchantPayoutAccount_isActive_idx" ON "MerchantPayoutAccount" ("isActive");
-- Create index "MerchantPayoutAccount_merchantId_idx" to table: "MerchantPayoutAccount"
CREATE INDEX "MerchantPayoutAccount_merchantId_idx" ON "MerchantPayoutAccount" ("merchantId");
-- Create index "MerchantPayoutAccount_mobileNumberHash_idx" to table: "MerchantPayoutAccount"
CREATE INDEX "MerchantPayoutAccount_mobileNumberHash_idx" ON "MerchantPayoutAccount" ("mobileNumberHash");
-- Create index "MerchantPayoutAccount_verificationStatus_idx" to table: "MerchantPayoutAccount"
CREATE INDEX "MerchantPayoutAccount_verificationStatus_idx" ON "MerchantPayoutAccount" ("verificationStatus");
-- Create "MerchantDocument" table
CREATE TABLE "MerchantDocument" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "applicationId" text NULL,
  "merchantId" text NULL,
  "documentTypeId" text NOT NULL,
  "documentNumber" text NULL,
  "storageKey" text NOT NULL,
  "documentName" text NULL,
  "fileSize" integer NULL,
  "mimeType" text NULL,
  "status" "DocumentStatus" NOT NULL DEFAULT 'PENDING',
  "issueDate" timestamp(3) NULL,
  "expiryDate" timestamp(3) NULL,
  "uploadedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "reviewedAt" timestamp(3) NULL,
  "approvedAt" timestamp(3) NULL,
  "rejectedAt" timestamp(3) NULL,
  "rejectionReason" text NULL,
  "revisionNotes" text NULL,
  "supersededBy" text NULL,
  "supersededAt" timestamp(3) NULL,
  "version" integer NOT NULL DEFAULT 1,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "payoutAccountId" text NULL,
  "lastExpiryReminderDaysOut" integer NULL,
  -- Who uploaded it (NULL: uploaded before Part 3).
  "submittedByMerchantUserId" text NULL,
  -- The upload it was registered from; one upload registers once.
  "uploadId" text NULL,
  -- What the server read from storage. "sealedAt": copied to its permanent
  -- key and hashed on submission. Hashed without "sealedAt": an older file,
  -- whose integrity is only known from "hashedAt" onward.
  "contentSha256" text NULL,
  "contentEtag" text NULL,
  "hashedAt" timestamp(3) NULL,
  "sealedAt" timestamp(3) NULL,
  -- No longer valid for a reason other than its expiry.
  "invalidatedAt" timestamp(3) NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantDocument_submittedByMerchantUserId_fkey" FOREIGN KEY ("submittedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "MerchantDocument_content_check" CHECK ((("contentSha256" IS NULL) = ("hashedAt" IS NULL)) AND ("sealedAt" IS NULL OR ("contentSha256" IS NOT NULL AND "contentEtag" IS NOT NULL))),
  CONSTRAINT "MerchantDocument_applicationId_fkey" FOREIGN KEY ("applicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantDocument_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantDocument_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantDocument_payoutAccountId_fkey" FOREIGN KEY ("payoutAccountId") REFERENCES "MerchantPayoutAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantDocument_applicationId_idx" to table: "MerchantDocument"
CREATE INDEX "MerchantDocument_applicationId_idx" ON "MerchantDocument" ("applicationId");
-- Create index "MerchantDocument_documentTypeId_idx" to table: "MerchantDocument"
CREATE INDEX "MerchantDocument_documentTypeId_idx" ON "MerchantDocument" ("documentTypeId");
-- Create index "MerchantDocument_expiryDate_idx" to table: "MerchantDocument"
CREATE INDEX "MerchantDocument_expiryDate_idx" ON "MerchantDocument" ("expiryDate");
-- Create index "MerchantDocument_merchantId_idx" to table: "MerchantDocument"
CREATE INDEX "MerchantDocument_merchantId_idx" ON "MerchantDocument" ("merchantId");
-- Create index "MerchantDocument_payoutAccountId_idx" to table: "MerchantDocument"
CREATE INDEX "MerchantDocument_payoutAccountId_idx" ON "MerchantDocument" ("payoutAccountId");
-- Create index "MerchantDocument_status_idx" to table: "MerchantDocument"
CREATE INDEX "MerchantDocument_status_idx" ON "MerchantDocument" ("status");
-- Hand-written partial indexes (ADR-0006 §6): one document in force and one
-- replacement waiting (or sent back) per merchant and type; one per type of an
-- application that has no merchant yet. Payout proofs are Finance's.
-- Create index "MerchantDocument_merchantId_documentTypeId_current_key" to table: "MerchantDocument"
CREATE UNIQUE INDEX "MerchantDocument_merchantId_documentTypeId_current_key" ON "MerchantDocument" ("merchantId", "documentTypeId") WHERE ("supersededAt" IS NULL AND "payoutAccountId" IS NULL AND "status" NOT IN ('PENDING', 'REJECTED', 'SUPERSEDED', 'WITHDRAWN'));
-- Create index "MerchantDocument_merchantId_documentTypeId_pending_key" to table: "MerchantDocument"
CREATE UNIQUE INDEX "MerchantDocument_merchantId_documentTypeId_pending_key" ON "MerchantDocument" ("merchantId", "documentTypeId") WHERE ("supersededAt" IS NULL AND "payoutAccountId" IS NULL AND "status" IN ('PENDING', 'REJECTED'));
-- Create index "MerchantDocument_applicationId_documentTypeId_current_key" to table: "MerchantDocument"
CREATE UNIQUE INDEX "MerchantDocument_applicationId_documentTypeId_current_key" ON "MerchantDocument" ("applicationId", "documentTypeId") WHERE ("supersededAt" IS NULL AND "merchantId" IS NULL AND "payoutAccountId" IS NULL);
-- Create index "MerchantDocument_uploadId_key" to table: "MerchantDocument"
CREATE UNIQUE INDEX "MerchantDocument_uploadId_key" ON "MerchantDocument" ("uploadId");
-- Create "MerchantNotification" table
CREATE TABLE "MerchantNotification" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "type" "MerchantNotificationType" NOT NULL,
  "title" text NOT NULL,
  "message" text NOT NULL,
  "metadata" jsonb NULL,
  "isRead" boolean NOT NULL DEFAULT false,
  "readAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantNotification_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantNotification_createdAt_idx" to table: "MerchantNotification"
CREATE INDEX "MerchantNotification_createdAt_idx" ON "MerchantNotification" ("createdAt");
-- Create index "MerchantNotification_merchantId_idx" to table: "MerchantNotification"
CREATE INDEX "MerchantNotification_merchantId_idx" ON "MerchantNotification" ("merchantId");
-- Create index "MerchantNotification_merchantId_isRead_idx" to table: "MerchantNotification"
CREATE INDEX "MerchantNotification_merchantId_isRead_idx" ON "MerchantNotification" ("merchantId", "isRead");
-- Create "MerchantProfile" table
CREATE TABLE "MerchantProfile" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantAccountId" text NOT NULL,
  "displayName" text NOT NULL,
  "tagline" text NULL,
  "description" text NULL,
  "story" text NULL,
  "logoStorageKey" text NULL,
  "coverStorageKey" text NULL,
  "publicEmail" text NULL,
  "publicPhone" text NULL,
  "website" text NULL,
  "socialLinks" jsonb NULL,
  "primaryCuisineId" text NULL,
  "foundedYear" integer NULL,
  "totalReviews" integer NOT NULL DEFAULT 0,
  "averageRating" double precision NOT NULL DEFAULT 0,
  "isVerifiedBadge" boolean NOT NULL DEFAULT false,
  "isTopRated" boolean NOT NULL DEFAULT false,
  "isCommunityFavorite" boolean NOT NULL DEFAULT false,
  "isPublished" boolean NOT NULL DEFAULT false,
  "isFeatured" boolean NOT NULL DEFAULT false,
  "videoUrls" text[] NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "publishedAt" timestamp(3) NULL,
  "reviewStatus" "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED',
  "flagReasons" text[] NULL,
  "flaggedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "reviewedByAdminId" text NULL,
  "rejectionReason" text NULL,
  "staleNotifiedAt" timestamp(3) NULL,
  "flagDetails" jsonb NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantProfile_merchantAccountId_fkey" FOREIGN KEY ("merchantAccountId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantProfile_primaryCuisineId_fkey" FOREIGN KEY ("primaryCuisineId") REFERENCES "Cuisine" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "MerchantProfile_averageRating_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_averageRating_idx" ON "MerchantProfile" ("averageRating");
-- Create index "MerchantProfile_createdAt_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_createdAt_idx" ON "MerchantProfile" ("createdAt");
-- Create index "MerchantProfile_displayName_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_displayName_idx" ON "MerchantProfile" ("displayName");
-- Create index "MerchantProfile_isFeatured_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_isFeatured_idx" ON "MerchantProfile" ("isFeatured");
-- Create index "MerchantProfile_isPublished_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_isPublished_idx" ON "MerchantProfile" ("isPublished");
-- Create index "MerchantProfile_merchantAccountId_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_merchantAccountId_idx" ON "MerchantProfile" ("merchantAccountId");
-- Create index "MerchantProfile_merchantAccountId_key" to table: "MerchantProfile"
CREATE UNIQUE INDEX "MerchantProfile_merchantAccountId_key" ON "MerchantProfile" ("merchantAccountId");
-- Create index "MerchantProfile_primaryCuisineId_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_primaryCuisineId_idx" ON "MerchantProfile" ("primaryCuisineId");
-- Create index "MerchantProfile_reviewStatus_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_reviewStatus_idx" ON "MerchantProfile" ("reviewStatus");
-- Create index "MerchantProfile_totalReviews_idx" to table: "MerchantProfile"
CREATE INDEX "MerchantProfile_totalReviews_idx" ON "MerchantProfile" ("totalReviews");
-- Create "MerchantProfileCuisine" table
CREATE TABLE "MerchantProfileCuisine" (
  "merchantProfileId" text NOT NULL,
  "cuisineId" text NOT NULL,
  PRIMARY KEY ("merchantProfileId", "cuisineId"),
  CONSTRAINT "MerchantProfileCuisine_cuisineId_fkey" FOREIGN KEY ("cuisineId") REFERENCES "Cuisine" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantProfileCuisine_merchantProfileId_fkey" FOREIGN KEY ("merchantProfileId") REFERENCES "MerchantProfile" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Create index "MerchantProfileCuisine_cuisineId_idx" to table: "MerchantProfileCuisine"
CREATE INDEX "MerchantProfileCuisine_cuisineId_idx" ON "MerchantProfileCuisine" ("cuisineId");
-- Create "MerchantProfileDietaryTag" table
CREATE TABLE "MerchantProfileDietaryTag" (
  "merchantProfileId" text NOT NULL,
  "dietaryTagId" text NOT NULL,
  PRIMARY KEY ("merchantProfileId", "dietaryTagId"),
  CONSTRAINT "MerchantProfileDietaryTag_dietaryTagId_fkey" FOREIGN KEY ("dietaryTagId") REFERENCES "DietaryTag" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantProfileDietaryTag_merchantProfileId_fkey" FOREIGN KEY ("merchantProfileId") REFERENCES "MerchantProfile" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- Create index "MerchantProfileDietaryTag_dietaryTagId_idx" to table: "MerchantProfileDietaryTag"
CREATE INDEX "MerchantProfileDietaryTag_dietaryTagId_idx" ON "MerchantProfileDietaryTag" ("dietaryTagId");
-- Create "MerchantTypeCountry" table
CREATE TABLE "MerchantTypeCountry" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "merchantTypeId" text NOT NULL,
  "status" "GeoStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantTypeCountry_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantTypeCountry_merchantTypeId_fkey" FOREIGN KEY ("merchantTypeId") REFERENCES "MerchantType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantTypeCountry_countryId_idx" to table: "MerchantTypeCountry"
CREATE INDEX "MerchantTypeCountry_countryId_idx" ON "MerchantTypeCountry" ("countryId");
-- Create index "MerchantTypeCountry_countryId_merchantTypeId_key" to table: "MerchantTypeCountry"
CREATE UNIQUE INDEX "MerchantTypeCountry_countryId_merchantTypeId_key" ON "MerchantTypeCountry" ("countryId", "merchantTypeId");
-- Create index "MerchantTypeCountry_merchantTypeId_idx" to table: "MerchantTypeCountry"
CREATE INDEX "MerchantTypeCountry_merchantTypeId_idx" ON "MerchantTypeCountry" ("merchantTypeId");
-- Create index "MerchantTypeCountry_status_idx" to table: "MerchantTypeCountry"
CREATE INDEX "MerchantTypeCountry_status_idx" ON "MerchantTypeCountry" ("status");
-- Create "AddOn" table
CREATE TABLE "AddOn" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "priceMinor" integer NOT NULL,
  "isAvailable" boolean NOT NULL DEFAULT true,
  -- NULL is "not declared"; set with no "AddOnAllergen" row is "declared: none".
  "allergensDeclaredAt" timestamp(3) NULL,
  "archivedAt" timestamp(3) NULL,
  "reviewStatus" "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED',
  "flagReasons" text[] NULL,
  "flaggedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "reviewedByAdminId" text NULL,
  "rejectionReason" text NULL,
  "merchantUpdatedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "AddOn_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "AddOn_priceMinor_check" CHECK ("priceMinor" >= 0 AND "priceMinor" <= 100000000)
);
-- Create index "AddOn_id_merchantId_key" to table: "AddOn"
CREATE UNIQUE INDEX "AddOn_id_merchantId_key" ON "AddOn" ("id", "merchantId");
-- Create index "AddOn_merchantId_idx" to table: "AddOn"
CREATE INDEX "AddOn_merchantId_idx" ON "AddOn" ("merchantId");
-- Create index "AddOn_reviewStatus_idx" to table: "AddOn"
CREATE INDEX "AddOn_reviewStatus_idx" ON "AddOn" ("reviewStatus");
-- Hand-written (ADR-0006 §6): an archived add-on gives up its name.
CREATE UNIQUE INDEX "AddOn_merchantId_name_active_key" ON "AddOn" ("merchantId", "name") WHERE ("archivedAt" IS NULL);
-- Create "ModifierOption" table
CREATE TABLE "ModifierOption" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "groupId" text NOT NULL,
  -- NULL on an add-on choice, which shows the add-on's own name.
  "name" text NULL,
  -- NULL on an add-on choice is "the add-on's own price". No default: 0 is said.
  "priceDeltaMinor" integer NULL,
  "isAvailable" boolean NOT NULL DEFAULT true,
  "position" integer NOT NULL DEFAULT 0,
  "deletedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "merchantId" text NOT NULL,
  "addOnId" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "ModifierOption_addOnId_merchantId_fkey" FOREIGN KEY ("addOnId", "merchantId") REFERENCES "AddOn" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ModifierOption_groupId_merchantId_fkey" FOREIGN KEY ("groupId", "merchantId") REFERENCES "ModifierGroup" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6): a choice of its own, or an add-on; never a mix.
  -- An add-on choice is never sold out by itself: the add-on is.
  CONSTRAINT "ModifierOption_choice_check" CHECK (
    ("addOnId" IS NULL AND "name" IS NOT NULL AND "priceDeltaMinor" IS NOT NULL)
    OR ("addOnId" IS NOT NULL AND "name" IS NULL AND "isAvailable"
        AND ("priceDeltaMinor" IS NULL OR "priceDeltaMinor" >= 0)))
);
-- Create index "ModifierOption_addOnId_idx" to table: "ModifierOption"
CREATE INDEX "ModifierOption_addOnId_idx" ON "ModifierOption" ("addOnId");
-- Create index "ModifierOption_deletedAt_idx" to table: "ModifierOption"
CREATE INDEX "ModifierOption_deletedAt_idx" ON "ModifierOption" ("deletedAt");
-- Create index "ModifierOption_groupId_idx" to table: "ModifierOption"
CREATE INDEX "ModifierOption_groupId_idx" ON "ModifierOption" ("groupId");
-- Create index "ModifierOption_id_merchantId_key" to table: "ModifierOption"
CREATE UNIQUE INDEX "ModifierOption_id_merchantId_key" ON "ModifierOption" ("id", "merchantId");
-- Hand-written (ADR-0006 §6): a deleted choice gives up its name, and its add-on.
CREATE UNIQUE INDEX "ModifierOption_groupId_name_live_key" ON "ModifierOption" ("groupId", "name") WHERE ("deletedAt" IS NULL);
CREATE UNIQUE INDEX "ModifierOption_groupId_addOnId_live_key" ON "ModifierOption" ("groupId", "addOnId") WHERE ("deletedAt" IS NULL);
-- Create "Allergen" table
CREATE TABLE "Allergen" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "position" integer NOT NULL DEFAULT 0,
  "status" "TaxonomyStatus" NOT NULL DEFAULT 'ACTIVE',
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "Allergen_code_key" to table: "Allergen"
CREATE UNIQUE INDEX "Allergen_code_key" ON "Allergen" ("code");
-- Create "AllergenCountry" table
CREATE TABLE "AllergenCountry" (
  "countryId" text NOT NULL,
  "allergenId" text NOT NULL,
  "createdByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("countryId", "allergenId"),
  CONSTRAINT "AllergenCountry_allergenId_fkey" FOREIGN KEY ("allergenId") REFERENCES "Allergen" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "AllergenCountry_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "AllergenCountry_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL
);
-- Create index "AllergenCountry_allergenId_idx" to table: "AllergenCountry"
CREATE INDEX "AllergenCountry_allergenId_idx" ON "AllergenCountry" ("allergenId");
-- Create "CountryAllergenReview" table
CREATE TABLE "CountryAllergenReview" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "source" text NOT NULL,
  "approvedByAdminId" text NOT NULL,
  "approvedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "endedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "CountryAllergenReview_approvedByAdminId_fkey" FOREIGN KEY ("approvedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CountryAllergenReview_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6): an approval names what it relied on.
  CONSTRAINT "CountryAllergenReview_source_check" CHECK (btrim("source") <> '')
);
-- Create index "CountryAllergenReview_countryId_idx" to table: "CountryAllergenReview"
CREATE INDEX "CountryAllergenReview_countryId_idx" ON "CountryAllergenReview" ("countryId");
-- Hand-written (ADR-0006 §6): one approval in force per country; an ended one is kept.
CREATE UNIQUE INDEX "CountryAllergenReview_countryId_open_key" ON "CountryAllergenReview" ("countryId") WHERE ("endedAt" IS NULL);
-- Create "MenuItemAllergen" table
CREATE TABLE "MenuItemAllergen" (
  "menuItemId" text NOT NULL,
  "allergenId" text NOT NULL,
  "presence" "AllergenPresence" NOT NULL,
  PRIMARY KEY ("menuItemId", "allergenId"),
  CONSTRAINT "MenuItemAllergen_allergenId_fkey" FOREIGN KEY ("allergenId") REFERENCES "Allergen" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItemAllergen_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MenuItemAllergen_allergenId_idx" to table: "MenuItemAllergen"
CREATE INDEX "MenuItemAllergen_allergenId_idx" ON "MenuItemAllergen" ("allergenId");
-- Create "AddOnAllergen" table
CREATE TABLE "AddOnAllergen" (
  "addOnId" text NOT NULL,
  "allergenId" text NOT NULL,
  "presence" "AllergenPresence" NOT NULL,
  PRIMARY KEY ("addOnId", "allergenId"),
  CONSTRAINT "AddOnAllergen_addOnId_fkey" FOREIGN KEY ("addOnId") REFERENCES "AddOn" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "AddOnAllergen_allergenId_fkey" FOREIGN KEY ("allergenId") REFERENCES "Allergen" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "AddOnAllergen_allergenId_idx" to table: "AddOnAllergen"
CREATE INDEX "AddOnAllergen_allergenId_idx" ON "AddOnAllergen" ("allergenId");
-- Create "OutletDocument" table
CREATE TABLE "OutletDocument" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  -- An outlet's document, or an outlet application's before the outlet exists
  -- (approval gives it the outlet; the application stays recorded).
  "outletId" text NULL,
  "outletApplicationId" text NULL,
  "documentTypeId" text NOT NULL,
  "documentNumber" text NULL,
  "storageKey" text NOT NULL,
  "documentName" text NULL,
  "fileSize" integer NULL,
  "mimeType" text NULL,
  "issueDate" timestamp(3) NULL,
  "expiryDate" timestamp(3) NULL,
  "status" "DocumentStatus" NOT NULL DEFAULT 'PENDING',
  "submittedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "reviewedAt" timestamp(3) NULL,
  "approvedAt" timestamp(3) NULL,
  "rejectedAt" timestamp(3) NULL,
  "rejectionReason" text NULL,
  "revisionNotes" text NULL,
  "supersededBy" text NULL,
  "supersededAt" timestamp(3) NULL,
  "version" integer NOT NULL DEFAULT 1,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "lastExpiryReminderDaysOut" integer NULL,
  -- Who uploaded it (NULL: uploaded before Part 3).
  "submittedByMerchantUserId" text NULL,
  -- The upload it was registered from; one upload registers once.
  "uploadId" text NULL,
  -- What the server read from storage. "sealedAt": copied to its permanent
  -- key and hashed on submission. Hashed without "sealedAt": an older file,
  -- whose integrity is only known from "hashedAt" onward.
  "contentSha256" text NULL,
  "contentEtag" text NULL,
  "hashedAt" timestamp(3) NULL,
  "sealedAt" timestamp(3) NULL,
  -- No longer valid for a reason other than its expiry.
  "invalidatedAt" timestamp(3) NULL,
  PRIMARY KEY ("id"),
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "OutletDocument_owner_check" CHECK ("outletId" IS NOT NULL OR "outletApplicationId" IS NOT NULL),
  CONSTRAINT "OutletDocument_submittedByMerchantUserId_fkey" FOREIGN KEY ("submittedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletDocument_content_check" CHECK ((("contentSha256" IS NULL) = ("hashedAt" IS NULL)) AND ("sealedAt" IS NULL OR ("contentSha256" IS NOT NULL AND "contentEtag" IS NOT NULL))),
  CONSTRAINT "OutletDocument_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletDocument_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "OutletDocument_documentTypeId_idx" to table: "OutletDocument"
CREATE INDEX "OutletDocument_documentTypeId_idx" ON "OutletDocument" ("documentTypeId");
-- Create index "OutletDocument_expiryDate_idx" to table: "OutletDocument"
CREATE INDEX "OutletDocument_expiryDate_idx" ON "OutletDocument" ("expiryDate");
-- Create index "OutletDocument_outletId_documentTypeId_idx" to table: "OutletDocument"
CREATE INDEX "OutletDocument_outletId_documentTypeId_idx" ON "OutletDocument" ("outletId", "documentTypeId");
-- Create index "OutletDocument_outletId_documentTypeId_current_key" to table: "OutletDocument"
CREATE UNIQUE INDEX "OutletDocument_outletId_documentTypeId_current_key" ON "OutletDocument" ("outletId", "documentTypeId") WHERE ("supersededAt" IS NULL AND "status" NOT IN ('PENDING', 'REJECTED', 'SUPERSEDED', 'WITHDRAWN'));
-- Create index "OutletDocument_outletId_documentTypeId_pending_key" to table: "OutletDocument"
CREATE UNIQUE INDEX "OutletDocument_outletId_documentTypeId_pending_key" ON "OutletDocument" ("outletId", "documentTypeId") WHERE ("supersededAt" IS NULL AND "status" IN ('PENDING', 'REJECTED'));
-- Create index "OutletDocument_uploadId_key" to table: "OutletDocument"
CREATE UNIQUE INDEX "OutletDocument_uploadId_key" ON "OutletDocument" ("uploadId");
-- Create index "OutletDocument_outletId_idx" to table: "OutletDocument"
CREATE INDEX "OutletDocument_outletId_idx" ON "OutletDocument" ("outletId");
-- Create index "OutletDocument_status_idx" to table: "OutletDocument"
CREATE INDEX "OutletDocument_status_idx" ON "OutletDocument" ("status");
-- Create index "OutletDocument_outletApplicationId_idx" to table: "OutletDocument"
CREATE INDEX "OutletDocument_outletApplicationId_idx" ON "OutletDocument" ("outletApplicationId");
-- Create index "OutletDocument_outletApplicationId_documentTypeId_current_key" to table: "OutletDocument"
-- Hand-written (ADR-0006 §6): one current document per type while the outlet does not exist.
CREATE UNIQUE INDEX "OutletDocument_outletApplicationId_documentTypeId_current_key" ON "OutletDocument" ("outletApplicationId", "documentTypeId") WHERE ("supersededAt" IS NULL AND "outletId" IS NULL);
-- Create "OutletDocumentInheritance" table
CREATE TABLE "OutletDocumentInheritance" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "outletId" text NOT NULL,
  "merchantDocumentId" text NOT NULL,
  "documentTypeId" text NOT NULL,
  "inheritedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "isActive" boolean NOT NULL DEFAULT true,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletDocumentInheritance_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletDocumentInheritance_merchantDocumentId_fkey" FOREIGN KEY ("merchantDocumentId") REFERENCES "MerchantDocument" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "OutletDocumentInheritance_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "OutletDocumentInheritance_documentTypeId_idx" to table: "OutletDocumentInheritance"
CREATE INDEX "OutletDocumentInheritance_documentTypeId_idx" ON "OutletDocumentInheritance" ("documentTypeId");
-- Create index "OutletDocumentInheritance_merchantDocumentId_idx" to table: "OutletDocumentInheritance"
CREATE INDEX "OutletDocumentInheritance_merchantDocumentId_idx" ON "OutletDocumentInheritance" ("merchantDocumentId");
-- Create index "OutletDocumentInheritance_outletId_documentTypeId_key" to table: "OutletDocumentInheritance"
CREATE UNIQUE INDEX "OutletDocumentInheritance_outletId_documentTypeId_key" ON "OutletDocumentInheritance" ("outletId", "documentTypeId");
-- Create index "OutletDocumentInheritance_outletId_idx" to table: "OutletDocumentInheritance"
CREATE INDEX "OutletDocumentInheritance_outletId_idx" ON "OutletDocumentInheritance" ("outletId");
-- Create "OutletInspection" table
CREATE TABLE "OutletInspection" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "outletId" text NOT NULL,
  "status" "OutletInspectionStatus" NOT NULL DEFAULT 'SCHEDULED',
  "scheduledFor" timestamp(3) NULL,
  "scheduledByAdminId" text NULL,
  "inspectorAdminId" text NULL,
  "startedAt" timestamp(3) NULL,
  "completedAt" timestamp(3) NULL,
  "validUntil" timestamp(3) NULL,
  "checklist" jsonb NULL,
  "findings" text NULL,
  "failureReasons" text[] NULL,
  "waiveReason" text NULL,
  "photos" text[] NULL,
  "notes" text NULL,
  -- Who recorded the outcome, the waiver or the cancellation.
  "decidedByAdminId" text NULL,
  -- After a failure: when the outlet must have fixed what was found, and the
  -- inspection this one re-checks.
  "remediationDueAt" timestamp(3) NULL,
  "previousInspectionId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletInspection_scheduledByAdminId_fkey" FOREIGN KEY ("scheduledByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletInspection_inspectorAdminId_fkey" FOREIGN KEY ("inspectorAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletInspection_decidedByAdminId_fkey" FOREIGN KEY ("decidedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletInspection_previousInspectionId_fkey" FOREIGN KEY ("previousInspectionId") REFERENCES "OutletInspection" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletInspection_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "OutletInspection_outletId_idx" to table: "OutletInspection"
CREATE INDEX "OutletInspection_outletId_idx" ON "OutletInspection" ("outletId");
-- Create index "OutletInspection_scheduledFor_idx" to table: "OutletInspection"
CREATE INDEX "OutletInspection_scheduledFor_idx" ON "OutletInspection" ("scheduledFor");
-- Create index "OutletInspection_status_idx" to table: "OutletInspection"
CREATE INDEX "OutletInspection_status_idx" ON "OutletInspection" ("status");
-- Hand-written (ADR-0006 §6): one inspection under way per outlet.
-- Create index "OutletInspection_outletId_active_key" to table: "OutletInspection"
CREATE UNIQUE INDEX "OutletInspection_outletId_active_key" ON "OutletInspection" ("outletId") WHERE ("status" IN ('SCHEDULED', 'IN_PROGRESS'));
-- Create "OutletOperatingHours" table
CREATE TABLE "OutletOperatingHours" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "outletId" text NOT NULL,
  "dayOfWeek" "DayOfWeek" NOT NULL,
  "openTime" text NOT NULL,
  "closeTime" text NOT NULL,
  "isClosed" boolean NOT NULL DEFAULT false,
  "isActive" boolean NOT NULL DEFAULT true,
  "validFrom" timestamp(3) NULL,
  "validUntil" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletOperatingHours_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "OutletOperatingHours_outletId_dayOfWeek_validFrom_key" to table: "OutletOperatingHours"
CREATE UNIQUE INDEX "OutletOperatingHours_outletId_dayOfWeek_validFrom_key" ON "OutletOperatingHours" ("outletId", "dayOfWeek", "validFrom");
-- Create index "OutletOperatingHours_outletId_idx" to table: "OutletOperatingHours"
CREATE INDEX "OutletOperatingHours_outletId_idx" ON "OutletOperatingHours" ("outletId");
-- Clerk webhook inbox (Go ADR-0002 §2.10). One row per verified delivery,
-- keyed by its svix-id: a redelivery is recognised and ignored. Written only
-- by the Go backend's IAM module.
-- Create enum type "ClerkWebhookStatus"
CREATE TYPE "ClerkWebhookStatus" AS ENUM ('received', 'processed', 'failed');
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
-- Create index "ClerkWebhookEvent_realm_receivedAt_idx" to table: "ClerkWebhookEvent"
CREATE INDEX "ClerkWebhookEvent_realm_receivedAt_idx" ON "ClerkWebhookEvent" ("realm", "receivedAt");
-- Create index "ClerkWebhookEvent_clerkUserId_type_idx" to table: "ClerkWebhookEvent"
CREATE INDEX "ClerkWebhookEvent_clerkUserId_type_idx" ON "ClerkWebhookEvent" ("clerkUserId", "type");

-- Transactional outbox (recon 05 PR B): a side effect on another system (a
-- Clerk ban, delete or invitation revoke) is recorded in the transaction of
-- the change that needs it, then delivered by platform/outbox: at once after
-- the commit, and retried with backoff until it succeeds or is dead-lettered.
-- Status is derived: pending = neither processedAt nor failedAt. Generic: a
-- module registers a handler per topic. Written only by the Go backend.
-- Create "OutboxMessage" table
CREATE TABLE "OutboxMessage" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "topic" text NOT NULL,
  "key" text NULL,
  "payload" jsonb NOT NULL,
  "attempts" integer NOT NULL DEFAULT 0,
  "lastError" text NULL,
  "nextAttemptAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "processedAt" timestamp(3) NULL,
  "failedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "OutboxMessage_nextAttemptAt_idx" to table: "OutboxMessage"
CREATE INDEX "OutboxMessage_nextAttemptAt_idx" ON "OutboxMessage" ("nextAttemptAt");
-- Create index "OutboxMessage_topic_key_idx" to table: "OutboxMessage"
CREATE INDEX "OutboxMessage_topic_key_idx" ON "OutboxMessage" ("topic", "key");
-- TEMPORARY migration bridge (merchant PLAN 1.7): which merchant.profile.flagged
-- outbox messages the Express backend has already turned into admin
-- notifications. Written ONLY by Express (its delivery job); Go never reads or
-- writes it. No foreign key on purpose: it must not constrain Go's outbox
-- housekeeping. Dropped when the notification fan-out moves to Go.
CREATE TABLE "ProfileFlagDelivery" (
  "outboxMessageId" text NOT NULL,
  "deliveredAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("outboxMessageId")
);

-- Geography slice 5 (Go ADR-0003 §2.4, ADR-0004 §6): where DailyBread
-- establishes a presence; the market a customer browses. Written only by the
-- Go backend (geography). Lifecycle is derived: DRAFT (authorizedAt and
-- retiredAt null), AUTHORIZED (authorizedAt set), RETIRED (retiredAt set).
-- "boundaries" (GeoJSON) is the one writable copy; "geom" is generated from
-- it. Non-overlap of non-retired areas (decision 2) is enforced by the
-- service under a global advisory lock: no constraint can compare interiors.
-- Name and slug are unique among non-retired areas only (partial indexes),
-- so a retired market's slug can be reused.
-- Create "MarketplaceArea" table
CREATE TABLE "MarketplaceArea" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "name" text NOT NULL,
  "publicName" text NOT NULL,
  "slug" text NOT NULL,
  "timezone" text NOT NULL,
  "boundaries" jsonb NULL,
  "geom" extensions.geometry(MultiPolygon,4326) NULL GENERATED ALWAYS AS (extensions.st_multi(extensions.st_setsrid(extensions.st_geomfromgeojson("boundaries"), 4326))) STORED,
  "outletRegistrationEnabled" boolean NOT NULL DEFAULT false,
  "externalPlatformDeliveryEnabled" boolean NOT NULL DEFAULT true,
  "externalMerchantDeliveryEnabled" boolean NOT NULL DEFAULT true,
  "authorizedAt" timestamp(3) NULL,
  "authorizedById" text NULL,
  "retiredAt" timestamp(3) NULL,
  "retiredById" text NULL,
  "createdById" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MarketplaceArea_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MarketplaceArea_boundaries_type_check" CHECK (("boundaries" ->> 'type') = ANY (ARRAY['Polygon'::text, 'MultiPolygon'::text])),
  CONSTRAINT "MarketplaceArea_geom_valid_check" CHECK (extensions.st_isvalid("geom")),
  CONSTRAINT "MarketplaceArea_authorized_boundary_check" CHECK (("authorizedAt" IS NULL) OR ("boundaries" IS NOT NULL)),
  CONSTRAINT "MarketplaceArea_retired_authorized_check" CHECK (("retiredAt" IS NULL) OR ("authorizedAt" IS NOT NULL))
);
-- Create index "MarketplaceArea_countryId_idx" to table: "MarketplaceArea"
CREATE INDEX "MarketplaceArea_countryId_idx" ON "MarketplaceArea" ("countryId");
-- Create index "MarketplaceArea_geom_idx" to table: "MarketplaceArea"
CREATE INDEX "MarketplaceArea_geom_idx" ON "MarketplaceArea" USING GIST ("geom");
-- Create index "MarketplaceArea_countryId_name_active_key" to table: "MarketplaceArea"
CREATE UNIQUE INDEX "MarketplaceArea_countryId_name_active_key" ON "MarketplaceArea" ("countryId", "name") WHERE ("retiredAt" IS NULL);
-- Create index "MarketplaceArea_slug_active_key" to table: "MarketplaceArea"
CREATE UNIQUE INDEX "MarketplaceArea_slug_active_key" ON "MarketplaceArea" ("slug") WHERE ("retiredAt" IS NULL);
-- Create index "MarketplaceArea_id_countryId_key" to table: "MarketplaceArea"
-- The target of AdminUserScope's composite foreign key (Go ADR-0002 §2.4,
-- slice 13): an area's country is set once, at creation.
CREATE UNIQUE INDEX "MarketplaceArea_id_countryId_key" ON "MarketplaceArea" ("id", "countryId");

-- A customer's chosen market is a MarketplaceArea (Go ADR-0003 decision 1;
-- Customer Management's migration, geography slice 10). RESTRICT: an area is
-- retired, never deleted, and a retired area simply stops being listed, so
-- the customer's row is dropped from "Your cities" on read, not by a cascade.
-- Declared here, after the table it references.
ALTER TABLE "ConsumerAddress" ADD CONSTRAINT "ConsumerAddress_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
ALTER TABLE "ConsumerMarket" ADD CONSTRAINT "ConsumerMarket_marketplaceAreaId_fkey" FOREIGN KEY ("marketplaceAreaId") REFERENCES "MarketplaceArea" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;

-- A MARKET-scoped hero promotion (Marketing) names its market, a
-- MarketplaceArea, by id (Go ADR-0003 §15). RESTRICT for the same reason as
-- ConsumerMarket: areas are retired, never deleted. Declared here, after the
-- table it references.
ALTER TABLE "HeroPromotion" ADD CONSTRAINT "HeroPromotion_marketplaceAreaId_fkey" FOREIGN KEY ("marketplaceAreaId") REFERENCES "MarketplaceArea" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;

-- An admin's MARKET scope names a MarketplaceArea AND that area's country
-- (Go ADR-0002 §2.4, amended in geography slice 13). The composite key makes
-- the stored "countryId" provably the area's own, so scope containment never
-- joins Geography's table. RESTRICT: only an authorized area may be assigned,
-- and an authorized area is retired, never deleted. MATCH SIMPLE: GLOBAL and
-- COUNTRY rows (no area) are not checked by it. Declared here, after the
-- table it references.
ALTER TABLE "AdminUserScope" ADD CONSTRAINT "AdminUserScope_marketplaceAreaId_countryId_fkey" FOREIGN KEY ("marketplaceAreaId", "countryId") REFERENCES "MarketplaceArea" ("id", "countryId") ON UPDATE CASCADE ON DELETE RESTRICT;

-- Geography history (Go ADR-0003 §2.7): append-only, one row per change to
-- a marketplace area, operational zone or restriction, written in the
-- change's transaction with its AuditLog row. The authoritative history
-- (AuditLog is archived by Express). No FK on entityId: one column serves
-- three tables, and a deleted draft keeps its history. No UPDATE or DELETE
-- of this table exists anywhere (TestGeographyRevisionIsAppendOnly).
-- Create "GeographyRevision" table
CREATE TABLE "GeographyRevision" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "entityType" text NOT NULL,
  "entityId" text NOT NULL,
  "action" text NOT NULL,
  "snapshot" jsonb NOT NULL,
  "reason" text NULL,
  "actorAdminId" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "GeographyRevision_entityType_check" CHECK ("entityType" = ANY (ARRAY['MARKETPLACE_AREA'::text, 'OPERATIONAL_ZONE'::text, 'RESTRICTION'::text]))
);
-- Create index "GeographyRevision_entityType_entityId_createdAt_idx" to table: "GeographyRevision"
CREATE INDEX "GeographyRevision_entityType_entityId_createdAt_idx" ON "GeographyRevision" ("entityType", "entityId", "createdAt");

-- Geography slice 6 (Go ADR-0003 §2.5, §3, §4.2): the smallest independently
-- launchable and controllable unit, inside one MarketplaceArea. Written only
-- by the Go backend (geography). Lifecycle is derived: DRAFT (activatedAt and
-- retiredAt null), ACTIVE (activatedAt set), RETIRED (retiredAt set). The five
-- operating capabilities live here (registration lives on the area); they
-- are configuration, and "effective" is derived at evaluation time.
-- "boundaries" (GeoJSON) is the one writable copy; "geom" is generated from
-- it. That a zone is covered by its area and does not overlap a sibling's
-- interior is enforced by the service under the global boundary lock: no
-- constraint can compare rows. Name is unique per area among non-retired
-- zones only, so a retired zone's name can be reused.
-- Create "OperationalZone" table
CREATE TABLE "OperationalZone" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "marketplaceAreaId" text NOT NULL,
  "name" text NOT NULL,
  "publicName" text NOT NULL,
  "boundaries" jsonb NULL,
  "geom" extensions.geometry(MultiPolygon,4326) NULL GENERATED ALWAYS AS (extensions.st_multi(extensions.st_setsrid(extensions.st_geomfromgeojson("boundaries"), 4326))) STORED,
  "orderingEnabled" boolean NOT NULL DEFAULT false,
  "platformDeliveryEnabled" boolean NOT NULL DEFAULT false,
  "merchantDeliveryEnabled" boolean NOT NULL DEFAULT false,
  "pickupEnabled" boolean NOT NULL DEFAULT false,
  "mealPlansEnabled" boolean NOT NULL DEFAULT false,
  "activatedAt" timestamp(3) NULL,
  "activatedById" text NULL,
  "retiredAt" timestamp(3) NULL,
  "retiredById" text NULL,
  "createdById" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OperationalZone_marketplaceAreaId_fkey" FOREIGN KEY ("marketplaceAreaId") REFERENCES "MarketplaceArea" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OperationalZone_boundaries_type_check" CHECK (("boundaries" ->> 'type') = ANY (ARRAY['Polygon'::text, 'MultiPolygon'::text])),
  CONSTRAINT "OperationalZone_geom_valid_check" CHECK (extensions.st_isvalid("geom")),
  CONSTRAINT "OperationalZone_activated_boundary_check" CHECK (("activatedAt" IS NULL) OR ("boundaries" IS NOT NULL))
);
-- Create index "OperationalZone_marketplaceAreaId_idx" to table: "OperationalZone"
CREATE INDEX "OperationalZone_marketplaceAreaId_idx" ON "OperationalZone" ("marketplaceAreaId");
-- Create index "OperationalZone_geom_idx" to table: "OperationalZone"
CREATE INDEX "OperationalZone_geom_idx" ON "OperationalZone" USING GIST ("geom");
-- Create index "OperationalZone_marketplaceAreaId_name_active_key" to table: "OperationalZone"
CREATE UNIQUE INDEX "OperationalZone_marketplaceAreaId_name_active_key" ON "OperationalZone" ("marketplaceAreaId", "name") WHERE ("retiredAt" IS NULL);

-- Geography slice 7 (Go ADR-0003 §2.6, §4.3): where activities are
-- restricted. Written only by the Go backend (geography). Independent of
-- zones (L15): the target is exactly one of an own boundary, a marketplace
-- area or an operational zone (CHECK), and an area or zone target uses that
-- row's geometry at evaluation time, so no copy is stored. State is derived
-- from the clock and these columns (SCHEDULED / ACTIVE / EXPIRED / LIFTED);
-- nothing runs when a restriction starts or expires. Restrictions are never
-- deleted. "countryId" is the admin scope of the row; for an area or zone
-- target the service sets it from the target's country (a CHECK cannot
-- compare tables). "boundaries" (GeoJSON) is the one writable copy of an own
-- boundary; "geom" is generated from it. The five "blocks" flags are
-- effects, at least one true; "all delivery" is both delivery flags (L13).
-- Create "GeographicRestriction" table
CREATE TABLE "GeographicRestriction" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "boundaries" jsonb NULL,
  "geom" extensions.geometry(MultiPolygon,4326) NULL GENERATED ALWAYS AS (extensions.st_multi(extensions.st_setsrid(extensions.st_geomfromgeojson("boundaries"), 4326))) STORED,
  "marketplaceAreaId" text NULL,
  "operationalZoneId" text NULL,
  "category" text NOT NULL,
  "reason" text NOT NULL,
  "blocksRegistration" boolean NOT NULL DEFAULT false,
  "blocksOrdering" boolean NOT NULL DEFAULT false,
  "blocksPlatformDelivery" boolean NOT NULL DEFAULT false,
  "blocksMerchantDelivery" boolean NOT NULL DEFAULT false,
  "blocksPickup" boolean NOT NULL DEFAULT false,
  "startsAt" timestamp(3) NOT NULL,
  "endsAt" timestamp(3) NULL,
  "liftedAt" timestamp(3) NULL,
  "liftedById" text NULL,
  "liftReason" text NULL,
  "createdById" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "GeographicRestriction_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "GeographicRestriction_marketplaceAreaId_fkey" FOREIGN KEY ("marketplaceAreaId") REFERENCES "MarketplaceArea" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "GeographicRestriction_operationalZoneId_fkey" FOREIGN KEY ("operationalZoneId") REFERENCES "OperationalZone" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "GeographicRestriction_one_target_check" CHECK (num_nonnulls("boundaries", "marketplaceAreaId", "operationalZoneId") = 1),
  CONSTRAINT "GeographicRestriction_effect_check" CHECK ("blocksRegistration" OR "blocksOrdering" OR "blocksPlatformDelivery" OR "blocksMerchantDelivery" OR "blocksPickup"),
  CONSTRAINT "GeographicRestriction_window_check" CHECK ("endsAt" IS NULL OR "endsAt" > "startsAt"),
  CONSTRAINT "GeographicRestriction_lift_check" CHECK (("liftedAt" IS NULL) = ("liftReason" IS NULL) AND ("liftedAt" IS NULL) = ("liftedById" IS NULL)),
  CONSTRAINT "GeographicRestriction_category_check" CHECK ("category" = ANY (ARRAY['SECURITY'::text, 'CIVIL_UNREST'::text, 'INFRASTRUCTURE'::text, 'REGULATORY'::text, 'ENVIRONMENTAL'::text, 'PERMANENT_NO_SERVICE'::text, 'OTHER'::text])),
  CONSTRAINT "GeographicRestriction_boundaries_type_check" CHECK ("boundaries" IS NULL OR ("boundaries" ->> 'type') = ANY (ARRAY['Polygon'::text, 'MultiPolygon'::text])),
  CONSTRAINT "GeographicRestriction_geom_valid_check" CHECK ("geom" IS NULL OR extensions.st_isvalid("geom"))
);
-- Create index "GeographicRestriction_countryId_idx" to table: "GeographicRestriction"
CREATE INDEX "GeographicRestriction_countryId_idx" ON "GeographicRestriction" ("countryId");
-- Create index "GeographicRestriction_marketplaceAreaId_idx" to table: "GeographicRestriction"
CREATE INDEX "GeographicRestriction_marketplaceAreaId_idx" ON "GeographicRestriction" ("marketplaceAreaId");
-- Create index "GeographicRestriction_operationalZoneId_idx" to table: "GeographicRestriction"
CREATE INDEX "GeographicRestriction_operationalZoneId_idx" ON "GeographicRestriction" ("operationalZoneId");
-- Create index "GeographicRestriction_geom_idx" to table: "GeographicRestriction"
CREATE INDEX "GeographicRestriction_geom_idx" ON "GeographicRestriction" USING GIST ("geom");
-- ─── Merchant Management, Part 1 (docs/merchant/PLAN.md) ────────────────────
-- Create "MerchantMember" table
-- A person's membership of a merchant (architecture §2.4). Keyed by IAM's
-- MerchantUser (PLAN G-2); an INVITED member has no identity until it
-- accepts. The member row holds the current role and outlet scope.
CREATE TABLE "MerchantMember" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "merchantUserId" text NULL,
  "role" "MerchantRole" NOT NULL,
  "status" "MerchantMemberStatus" NOT NULL,
  "outletScope" "OutletScopeType" NOT NULL,
  "joinedAt" timestamp(3) NULL,
  "removedAt" timestamp(3) NULL,
  "removedByMerchantUserId" text NULL,
  "removedByAdminId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantMember_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantMember_merchantUserId_fkey" FOREIGN KEY ("merchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantMember_removedByMerchantUserId_fkey" FOREIGN KEY ("removedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "MerchantMember_removedByAdminId_fkey" FOREIGN KEY ("removedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6). A MERCHANT_ADMIN always covers every outlet.
  CONSTRAINT "MerchantMember_admin_scope_check" CHECK ("role" <> 'MERCHANT_ADMIN'::"MerchantRole" OR "outletScope" = 'ALL'::"OutletScopeType"),
  -- INVITED has no identity yet; ACTIVE has one and a join time; REMOVED a removal time.
  CONSTRAINT "MerchantMember_status_check" CHECK (
    ("status" = 'INVITED'::"MerchantMemberStatus" AND "merchantUserId" IS NULL AND "removedAt" IS NULL)
    OR ("status" = 'ACTIVE'::"MerchantMemberStatus" AND "merchantUserId" IS NOT NULL AND "joinedAt" IS NOT NULL AND "removedAt" IS NULL)
    OR ("status" = 'REMOVED'::"MerchantMemberStatus" AND "removedAt" IS NOT NULL))
);
-- Create index "MerchantMember_id_merchantId_key" to table: "MerchantMember"
CREATE UNIQUE INDEX "MerchantMember_id_merchantId_key" ON "MerchantMember" ("id", "merchantId");
-- Create index "MerchantMember_merchantId_status_idx" to table: "MerchantMember"
CREATE INDEX "MerchantMember_merchantId_status_idx" ON "MerchantMember" ("merchantId", "status");
-- Create index "MerchantMember_merchantUserId_active_key" to table: "MerchantMember"
-- Hand-written (ADR-0006 §6): one ACTIVE membership per person (architecture §2.4).
CREATE UNIQUE INDEX "MerchantMember_merchantUserId_active_key" ON "MerchantMember" ("merchantUserId") WHERE ("status" = 'ACTIVE'::"MerchantMemberStatus");
-- Create index "MerchantMember_merchantId_merchantUserId_key" to table: "MerchantMember"
-- Hand-written (ADR-0006 §6): a person is a merchant's member once, while not REMOVED.
CREATE UNIQUE INDEX "MerchantMember_merchantId_merchantUserId_key" ON "MerchantMember" ("merchantId", "merchantUserId") WHERE ("status" <> 'REMOVED'::"MerchantMemberStatus");
-- Create "MerchantMemberOutlet" table
-- The outlets a RESTRICTED member covers. The composite FKs keep both the
-- member and the outlet inside one merchant.
CREATE TABLE "MerchantMemberOutlet" (
  "memberId" text NOT NULL,
  "merchantId" text NOT NULL,
  "outletId" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("memberId", "outletId"),
  CONSTRAINT "MerchantMemberOutlet_memberId_merchantId_fkey" FOREIGN KEY ("memberId", "merchantId") REFERENCES "MerchantMember" ("id", "merchantId") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "MerchantMemberOutlet_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantMemberOutlet_outletId_idx" to table: "MerchantMemberOutlet"
CREATE INDEX "MerchantMemberOutlet_outletId_idx" ON "MerchantMemberOutlet" ("outletId");
-- Create "MerchantInvitation" table
-- One offer of membership (PLAN I-5): what was offered, to which email, by
-- whom. Immutable but for its status: a change is a revoke and a reissue.
-- Only the token's SHA-256 is stored.
CREATE TABLE "MerchantInvitation" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "memberId" text NOT NULL,
  "email" text NOT NULL,
  "role" "MerchantRole" NOT NULL,
  "outletScope" "OutletScopeType" NOT NULL,
  "tokenHash" text NOT NULL,
  "expiresAt" timestamp(3) NOT NULL,
  "status" "MerchantInvitationStatus" NOT NULL DEFAULT 'PENDING',
  "invitedByMerchantUserId" text NOT NULL,
  "acceptedAt" timestamp(3) NULL,
  "acceptedByMerchantUserId" text NULL,
  "revokedAt" timestamp(3) NULL,
  "revokedByMerchantUserId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantInvitation_memberId_merchantId_fkey" FOREIGN KEY ("memberId", "merchantId") REFERENCES "MerchantMember" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantInvitation_invitedByMerchantUserId_fkey" FOREIGN KEY ("invitedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantInvitation_acceptedByMerchantUserId_fkey" FOREIGN KEY ("acceptedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantInvitation_revokedByMerchantUserId_fkey" FOREIGN KEY ("revokedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "MerchantInvitation_email_lower_check" CHECK ("email" = lower("email")),
  CONSTRAINT "MerchantInvitation_admin_scope_check" CHECK ("role" <> 'MERCHANT_ADMIN'::"MerchantRole" OR "outletScope" = 'ALL'::"OutletScopeType"),
  CONSTRAINT "MerchantInvitation_status_check" CHECK (
    ("status" = 'PENDING'::"MerchantInvitationStatus" AND "acceptedAt" IS NULL AND "revokedAt" IS NULL)
    OR ("status" = 'ACCEPTED'::"MerchantInvitationStatus" AND "acceptedAt" IS NOT NULL AND "acceptedByMerchantUserId" IS NOT NULL)
    OR ("status" = 'REVOKED'::"MerchantInvitationStatus" AND "revokedAt" IS NOT NULL))
);
-- Create index "MerchantInvitation_tokenHash_key" to table: "MerchantInvitation"
CREATE UNIQUE INDEX "MerchantInvitation_tokenHash_key" ON "MerchantInvitation" ("tokenHash");
-- Create index "MerchantInvitation_memberId_idx" to table: "MerchantInvitation"
CREATE INDEX "MerchantInvitation_memberId_idx" ON "MerchantInvitation" ("memberId");
-- Create index "MerchantInvitation_merchantId_email_pending_key" to table: "MerchantInvitation"
-- Hand-written (ADR-0006 §6): one open invitation per email per merchant.
CREATE UNIQUE INDEX "MerchantInvitation_merchantId_email_pending_key" ON "MerchantInvitation" ("merchantId", "email") WHERE ("status" = 'PENDING'::"MerchantInvitationStatus");
-- Create "MerchantInvitationOutlet" table
CREATE TABLE "MerchantInvitationOutlet" (
  "invitationId" text NOT NULL,
  "merchantId" text NOT NULL,
  "outletId" text NOT NULL,
  PRIMARY KEY ("invitationId", "outletId"),
  CONSTRAINT "MerchantInvitationOutlet_invitationId_fkey" FOREIGN KEY ("invitationId") REFERENCES "MerchantInvitation" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "MerchantInvitationOutlet_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create "MerchantSuspension" table
-- One suspension of a merchant (PLAN I-4). The merchant is SUSPENDED while
-- any is active: not lifted, and not past its end. Lifting one source never
-- lifts another.
CREATE TABLE "MerchantSuspension" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "source" "SuspensionSource" NOT NULL,
  "reason" text NOT NULL,
  "startsAt" timestamp(3) NOT NULL,
  "endsAt" timestamp(3) NULL,
  "createdByAdminId" text NULL,
  "liftedAt" timestamp(3) NULL,
  "liftedByAdminId" text NULL,
  "liftReason" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantSuspension_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MerchantSuspension_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "MerchantSuspension_liftedByAdminId_fkey" FOREIGN KEY ("liftedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "MerchantSuspension_period_check" CHECK ("endsAt" IS NULL OR "endsAt" > "startsAt")
);
-- Create index "MerchantSuspension_merchantId_open_idx" to table: "MerchantSuspension"
CREATE INDEX "MerchantSuspension_merchantId_open_idx" ON "MerchantSuspension" ("merchantId") WHERE ("liftedAt" IS NULL);
-- Create index "MerchantSuspension_merchantId_compliance_open_key" to table: "MerchantSuspension"
CREATE UNIQUE INDEX "MerchantSuspension_merchantId_compliance_open_key" ON "MerchantSuspension" ("merchantId") WHERE ("liftedAt" IS NULL AND "source" = 'COMPLIANCE');
-- Create "OutletSuspension" table
-- One suspension of an outlet (PLAN I-4), as MerchantSuspension.
CREATE TABLE "OutletSuspension" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "outletId" text NOT NULL,
  "merchantId" text NOT NULL,
  "source" "SuspensionSource" NOT NULL,
  "reason" text NOT NULL,
  "startsAt" timestamp(3) NOT NULL,
  "endsAt" timestamp(3) NULL,
  "createdByAdminId" text NULL,
  "liftedAt" timestamp(3) NULL,
  "liftedByAdminId" text NULL,
  "liftReason" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletSuspension_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletSuspension_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletSuspension_liftedByAdminId_fkey" FOREIGN KEY ("liftedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "OutletSuspension_period_check" CHECK ("endsAt" IS NULL OR "endsAt" > "startsAt")
);
-- Create index "OutletSuspension_outletId_open_idx" to table: "OutletSuspension"
CREATE INDEX "OutletSuspension_outletId_open_idx" ON "OutletSuspension" ("outletId") WHERE ("liftedAt" IS NULL);
-- Create index "OutletSuspension_outletId_compliance_open_key" to table: "OutletSuspension"
CREATE UNIQUE INDEX "OutletSuspension_outletId_compliance_open_key" ON "OutletSuspension" ("outletId") WHERE ("liftedAt" IS NULL AND "source" = 'COMPLIANCE');
-- Create "MerchantProfileBusinessCategory" table
CREATE TABLE "MerchantProfileBusinessCategory" (
  "merchantProfileId" text NOT NULL,
  "businessCategoryId" text NOT NULL,
  PRIMARY KEY ("merchantProfileId", "businessCategoryId"),
  CONSTRAINT "MerchantProfileBusinessCategory_merchantProfileId_fkey" FOREIGN KEY ("merchantProfileId") REFERENCES "MerchantProfile" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "MerchantProfileBusinessCategory_businessCategoryId_fkey" FOREIGN KEY ("businessCategoryId") REFERENCES "BusinessCategory" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "MerchantProfileBusinessCategory_businessCategoryId_idx" to table: "MerchantProfileBusinessCategory"
CREATE INDEX "MerchantProfileBusinessCategory_businessCategoryId_idx" ON "MerchantProfileBusinessCategory" ("businessCategoryId");
-- Create "OutletProfile" table
-- An outlet's overrides of its merchant's profile (architecture §3): a NULL
-- field inherits the merchant's value.
CREATE TABLE "OutletProfile" (
  "outletId" text NOT NULL,
  "merchantId" text NOT NULL,
  "displayName" text NULL,
  "tagline" text NULL,
  "description" text NULL,
  "publicEmail" text NULL,
  "publicPhone" text NULL,
  "logoStorageKey" text NULL,
  "coverStorageKey" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("outletId"),
  CONSTRAINT "OutletProfile_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create "OutletProfileBusinessCategory" table
-- ADD a category the merchant lacks, or EXCLUDE one it has; no row inherits.
CREATE TABLE "OutletProfileBusinessCategory" (
  "outletId" text NOT NULL,
  "businessCategoryId" text NOT NULL,
  "mode" "ProfileOverrideMode" NOT NULL,
  PRIMARY KEY ("outletId", "businessCategoryId"),
  CONSTRAINT "OutletProfileBusinessCategory_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "OutletProfile" ("outletId") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "OutletProfileBusinessCategory_businessCategoryId_fkey" FOREIGN KEY ("businessCategoryId") REFERENCES "BusinessCategory" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create "OutletProfileCuisine" table
CREATE TABLE "OutletProfileCuisine" (
  "outletId" text NOT NULL,
  "cuisineId" text NOT NULL,
  "mode" "ProfileOverrideMode" NOT NULL,
  PRIMARY KEY ("outletId", "cuisineId"),
  CONSTRAINT "OutletProfileCuisine_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "OutletProfile" ("outletId") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "OutletProfileCuisine_cuisineId_fkey" FOREIGN KEY ("cuisineId") REFERENCES "Cuisine" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Modify "AuditLog" table
-- Declared here because both are created after "AuditLog".
ALTER TABLE "AuditLog" ADD CONSTRAINT "AuditLog_consumerAccountId_fkey" FOREIGN KEY ("consumerAccountId") REFERENCES "ConsumerAccount" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
ALTER TABLE "AuditLog" ADD CONSTRAINT "AuditLog_merchantUserId_fkey" FOREIGN KEY ("merchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL;
-- ─── Merchant Management, Part 2 (docs/merchant/PLAN.md 2.1–2.8) ────────────
-- Create enum type "OutletApplicationStatus"
CREATE TYPE "OutletApplicationStatus" AS ENUM ('DRAFT', 'SUBMITTED', 'UNDER_REVIEW', 'APPROVED', 'REJECTED', 'NEEDS_REVISION', 'WITHDRAWN');
-- Create enum type "OutletApplicationKind"
CREATE TYPE "OutletApplicationKind" AS ENUM ('NEW_OUTLET', 'REASSESSMENT');
-- Create enum type "ReviewRiskLevel"
CREATE TYPE "ReviewRiskLevel" AS ENUM ('STANDARD', 'HIGH');
-- Create enum type "ReviewAssignmentAction"
CREATE TYPE "ReviewAssignmentAction" AS ENUM ('CLAIMED', 'REASSIGNED', 'ESCALATED', 'RECOMMENDED', 'MIGRATED');
-- Create enum type "ReviewDecisionKind"
CREATE TYPE "ReviewDecisionKind" AS ENUM ('APPROVAL_RECOMMENDED', 'APPROVED', 'REJECTED', 'REVISION_REQUESTED');
-- Create enum type "ReviewItemTarget"
CREATE TYPE "ReviewItemTarget" AS ENUM ('FIELD', 'DOCUMENT', 'GENERAL');
-- Create "OutletApplication" table
-- A merchant's request for one outlet (architecture §2.3, §4): a new one, or
-- the reassessment of a DECOMMISSIONED one (PLAN I-6). Approval creates the
-- outlet PENDING_ACTIVATION; it never activates it.
CREATE TABLE "OutletApplication" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "countryId" text NOT NULL,
  "kind" "OutletApplicationKind" NOT NULL DEFAULT 'NEW_OUTLET',
  -- The outlet approval created, or the one being reassessed.
  "outletId" text NULL,
  "status" "OutletApplicationStatus" NOT NULL DEFAULT 'DRAFT',
  "operatingFormatId" text NULL,
  "cityId" text NULL,
  "name" text NULL,
  "addressLine1" text NULL,
  "addressLine2" text NULL,
  "neighborhood" text NULL,
  "postalCode" text NULL,
  "latitude" double precision NULL,
  "longitude" double precision NULL,
  "phone" text NULL,
  "email" text NULL,
  "bio" text NULL,
  "deliveryRadius" double precision NULL,
  "deliveryFeeMinor" integer NULL,
  "minimumOrderMinor" integer NULL,
  "revisionCount" integer NOT NULL DEFAULT 0,
  "submittedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "withdrawnAt" timestamp(3) NULL,
  "createdByMerchantUserId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletApplication_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletApplication_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletApplication_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletApplication_operatingFormatId_fkey" FOREIGN KEY ("operatingFormatId") REFERENCES "OperatingFormat" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletApplication_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletApplication_createdByMerchantUserId_fkey" FOREIGN KEY ("createdByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "OutletApplication_withdrawn_check" CHECK (("status" = 'WITHDRAWN'::"OutletApplicationStatus") = ("withdrawnAt" IS NOT NULL)),
  -- A new outlet's application names its outlet exactly when it is approved; a reassessment always does.
  CONSTRAINT "OutletApplication_outlet_check" CHECK (
    ("kind" = 'REASSESSMENT'::"OutletApplicationKind" AND "outletId" IS NOT NULL)
    OR ("kind" = 'NEW_OUTLET'::"OutletApplicationKind" AND ("outletId" IS NOT NULL) = ("status" = 'APPROVED'::"OutletApplicationStatus"))),
  -- Anything past DRAFT is complete enough to become an outlet.
  CONSTRAINT "OutletApplication_complete_check" CHECK (
    "status" IN ('DRAFT'::"OutletApplicationStatus", 'NEEDS_REVISION'::"OutletApplicationStatus", 'WITHDRAWN'::"OutletApplicationStatus")
    OR ("operatingFormatId" IS NOT NULL AND "cityId" IS NOT NULL AND "name" IS NOT NULL AND "addressLine1" IS NOT NULL
        AND "latitude" IS NOT NULL AND "longitude" IS NOT NULL AND "submittedAt" IS NOT NULL))
);
-- Create index "OutletApplication_id_countryId_key" to table: "OutletApplication"
CREATE UNIQUE INDEX "OutletApplication_id_countryId_key" ON "OutletApplication" ("id", "countryId");
-- Create index "OutletApplication_merchantId_status_idx" to table: "OutletApplication"
CREATE INDEX "OutletApplication_merchantId_status_idx" ON "OutletApplication" ("merchantId", "status");
-- Create index "OutletApplication_countryId_status_idx" to table: "OutletApplication"
CREATE INDEX "OutletApplication_countryId_status_idx" ON "OutletApplication" ("countryId", "status");
-- Create index "OutletApplication_outletId_new_key" to table: "OutletApplication"
-- Hand-written (ADR-0006 §6): one application creates an outlet.
CREATE UNIQUE INDEX "OutletApplication_outletId_new_key" ON "OutletApplication" ("outletId") WHERE ("kind" = 'NEW_OUTLET'::"OutletApplicationKind");
-- Create index "OutletApplication_outletId_open_key" to table: "OutletApplication"
-- Hand-written (ADR-0006 §6): one open reassessment per outlet.
CREATE UNIQUE INDEX "OutletApplication_outletId_open_key" ON "OutletApplication" ("outletId") WHERE ("kind" = 'REASSESSMENT'::"OutletApplicationKind" AND "status" IN ('DRAFT'::"OutletApplicationStatus", 'SUBMITTED'::"OutletApplicationStatus", 'UNDER_REVIEW'::"OutletApplicationStatus", 'NEEDS_REVISION'::"OutletApplicationStatus"));
-- Create "ReviewCase" table
-- One application's review (PLAN 2.1): who holds it now, and its risk. The
-- status is the application's; clocks are derived from the rows below.
CREATE TABLE "ReviewCase" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantApplicationId" text NULL,
  "outletApplicationId" text NULL,
  "countryId" text NOT NULL,
  "assignedReviewerId" text NULL,
  "assignedAt" timestamp(3) NULL,
  "escalatedAt" timestamp(3) NULL,
  "escalatedByAdminId" text NULL,
  "escalationReason" text NULL,
  "riskLevel" "ReviewRiskLevel" NOT NULL DEFAULT 'STANDARD',
  -- Codes: what raised it (the submission's matches, or a reviewer).
  "riskReasons" text[] NOT NULL DEFAULT '{}',
  "riskFlaggedByAdminId" text NULL,
  "riskNote" text NULL,
  -- Set on a case built from Express-era columns: its earlier rounds and
  -- assignments were never recorded.
  "migratedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewCase_merchantApplicationId_countryId_fkey" FOREIGN KEY ("merchantApplicationId", "countryId") REFERENCES "MerchantApplication" ("id", "countryId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewCase_outletApplicationId_countryId_fkey" FOREIGN KEY ("outletApplicationId", "countryId") REFERENCES "OutletApplication" ("id", "countryId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewCase_assignedReviewerId_fkey" FOREIGN KEY ("assignedReviewerId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "ReviewCase_escalatedByAdminId_fkey" FOREIGN KEY ("escalatedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "ReviewCase_riskFlaggedByAdminId_fkey" FOREIGN KEY ("riskFlaggedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "ReviewCase_subject_check" CHECK (("merchantApplicationId" IS NULL) <> ("outletApplicationId" IS NULL))
);
-- Create index "ReviewCase_merchantApplicationId_key" to table: "ReviewCase"
CREATE UNIQUE INDEX "ReviewCase_merchantApplicationId_key" ON "ReviewCase" ("merchantApplicationId");
-- Create index "ReviewCase_outletApplicationId_key" to table: "ReviewCase"
CREATE UNIQUE INDEX "ReviewCase_outletApplicationId_key" ON "ReviewCase" ("outletApplicationId");
-- Create index "ReviewCase_assignedReviewerId_idx" to table: "ReviewCase"
CREATE INDEX "ReviewCase_assignedReviewerId_idx" ON "ReviewCase" ("assignedReviewerId");
-- Create index "ReviewCase_countryId_idx" to table: "ReviewCase"
CREATE INDEX "ReviewCase_countryId_idx" ON "ReviewCase" ("countryId");
-- Create "ReviewSubmission" table
-- What was submitted, per round. Append-only: never updated or deleted.
CREATE TABLE "ReviewSubmission" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "caseId" text NOT NULL,
  "round" integer NOT NULL,
  "submittedAt" timestamp(3) NOT NULL,
  "submittedByMerchantUserId" text NULL,
  "snapshot" jsonb NOT NULL,
  "documents" jsonb NOT NULL,
  -- The anti-bypass matches found at submission (reviewers only).
  "riskMatches" jsonb NOT NULL DEFAULT '[]',
  "termsVersion" text NULL,
  -- The requirements it answered (Compliance; NULL before Part 3).
  "requirementSetId" text NULL,
  "migrated" boolean NOT NULL DEFAULT false,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewSubmission_caseId_fkey" FOREIGN KEY ("caseId") REFERENCES "ReviewCase" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewSubmission_submittedByMerchantUserId_fkey" FOREIGN KEY ("submittedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "ReviewSubmission_round_check" CHECK ("round" >= 1)
);
-- Create index "ReviewSubmission_caseId_round_key" to table: "ReviewSubmission"
CREATE UNIQUE INDEX "ReviewSubmission_caseId_round_key" ON "ReviewSubmission" ("caseId", "round");
-- Create index "ReviewSubmission_id_caseId_key" to table: "ReviewSubmission"
CREATE UNIQUE INDEX "ReviewSubmission_id_caseId_key" ON "ReviewSubmission" ("id", "caseId");
-- Create "ReviewDecision" table
-- Every decision on a round, with its reason. Append-only.
CREATE TABLE "ReviewDecision" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "caseId" text NOT NULL,
  "submissionId" text NULL,
  "kind" "ReviewDecisionKind" NOT NULL,
  "decidedByAdminId" text NULL,
  "decidedAt" timestamp(3) NOT NULL,
  "reasonCode" text NULL,
  -- What the applicant is told, and what only reviewers see.
  "message" text NULL,
  "internalNote" text NULL,
  "riskLevel" "ReviewRiskLevel" NOT NULL DEFAULT 'STANDARD',
  -- The first of the two people a HIGH-risk approval needs.
  "firstApproverAdminId" text NULL,
  -- Justified overrides taken with the approval: [{code, subject, justification}].
  "overrides" jsonb NOT NULL DEFAULT '[]',
  "migrated" boolean NOT NULL DEFAULT false,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewDecision_caseId_fkey" FOREIGN KEY ("caseId") REFERENCES "ReviewCase" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewDecision_submissionId_caseId_fkey" FOREIGN KEY ("submissionId", "caseId") REFERENCES "ReviewSubmission" ("id", "caseId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewDecision_decidedByAdminId_fkey" FOREIGN KEY ("decidedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewDecision_firstApproverAdminId_fkey" FOREIGN KEY ("firstApproverAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6). Only Express-era decisions may lack a round or a person.
  CONSTRAINT "ReviewDecision_recorded_check" CHECK ("migrated" OR ("submissionId" IS NOT NULL AND "decidedByAdminId" IS NOT NULL)),
  CONSTRAINT "ReviewDecision_reason_check" CHECK ("migrated" OR "kind" IN ('APPROVAL_RECOMMENDED'::"ReviewDecisionKind", 'APPROVED'::"ReviewDecisionKind") OR ("reasonCode" IS NOT NULL AND "message" IS NOT NULL)),
  -- A HIGH-risk approval has two different people.
  CONSTRAINT "ReviewDecision_two_person_check" CHECK (
    "migrated" OR "kind" <> 'APPROVED'::"ReviewDecisionKind" OR "riskLevel" = 'STANDARD'::"ReviewRiskLevel"
    OR ("firstApproverAdminId" IS NOT NULL AND "firstApproverAdminId" <> "decidedByAdminId"))
);
-- Create index "ReviewDecision_caseId_decidedAt_idx" to table: "ReviewDecision"
CREATE INDEX "ReviewDecision_caseId_decidedAt_idx" ON "ReviewDecision" ("caseId", "decidedAt");
-- Create index "ReviewDecision_submissionId_outcome_key" to table: "ReviewDecision"
-- Hand-written (ADR-0006 §6): a round has one outcome, and one recommendation.
CREATE UNIQUE INDEX "ReviewDecision_submissionId_outcome_key" ON "ReviewDecision" ("submissionId") WHERE ("kind" <> 'APPROVAL_RECOMMENDED'::"ReviewDecisionKind");
-- Create index "ReviewDecision_submissionId_recommended_key" to table: "ReviewDecision"
CREATE UNIQUE INDEX "ReviewDecision_submissionId_recommended_key" ON "ReviewDecision" ("submissionId") WHERE ("kind" = 'APPROVAL_RECOMMENDED'::"ReviewDecisionKind");
-- Create index "ReviewDecision_caseId_terminal_key" to table: "ReviewDecision"
-- Hand-written (ADR-0006 §6): a case ends once.
CREATE UNIQUE INDEX "ReviewDecision_caseId_terminal_key" ON "ReviewDecision" ("caseId") WHERE ("kind" IN ('APPROVED'::"ReviewDecisionKind", 'REJECTED'::"ReviewDecisionKind"));
-- Create "ReviewRevisionItem" table
-- What a revision request asks for, item by item. Append-only; the next round answers it.
CREATE TABLE "ReviewRevisionItem" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "decisionId" text NOT NULL,
  "position" integer NOT NULL,
  "target" "ReviewItemTarget" NOT NULL,
  "field" text NULL,
  "documentTypeId" text NULL,
  "message" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewRevisionItem_decisionId_fkey" FOREIGN KEY ("decisionId") REFERENCES "ReviewDecision" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewRevisionItem_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "ReviewRevisionItem_target_check" CHECK (
    (("target" = 'FIELD'::"ReviewItemTarget") = ("field" IS NOT NULL))
    AND (("target" = 'DOCUMENT'::"ReviewItemTarget") = ("documentTypeId" IS NOT NULL)))
);
-- Create index "ReviewRevisionItem_decisionId_position_key" to table: "ReviewRevisionItem"
CREATE UNIQUE INDEX "ReviewRevisionItem_decisionId_position_key" ON "ReviewRevisionItem" ("decisionId", "position");
-- Create "ReviewAssignment" table
-- Who a case or an appeal went to, from whom, and why. Append-only.
CREATE TABLE "ReviewAssignment" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "caseId" text NULL,
  "appealId" text NULL,
  "action" "ReviewAssignmentAction" NOT NULL,
  "fromAdminId" text NULL,
  -- NULL: the senior pool.
  "toAdminId" text NULL,
  -- NULL: the system.
  "byAdminId" text NULL,
  "reason" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ReviewAssignment_caseId_fkey" FOREIGN KEY ("caseId") REFERENCES "ReviewCase" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewAssignment_appealId_fkey" FOREIGN KEY ("appealId") REFERENCES "MerchantAppeal" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ReviewAssignment_fromAdminId_fkey" FOREIGN KEY ("fromAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "ReviewAssignment_toAdminId_fkey" FOREIGN KEY ("toAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "ReviewAssignment_byAdminId_fkey" FOREIGN KEY ("byAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "ReviewAssignment_subject_check" CHECK (("caseId" IS NULL) <> ("appealId" IS NULL))
);
-- Create index "ReviewAssignment_caseId_createdAt_idx" to table: "ReviewAssignment"
CREATE INDEX "ReviewAssignment_caseId_createdAt_idx" ON "ReviewAssignment" ("caseId", "createdAt");
-- Create index "ReviewAssignment_appealId_createdAt_idx" to table: "ReviewAssignment"
CREATE INDEX "ReviewAssignment_appealId_createdAt_idx" ON "ReviewAssignment" ("appealId", "createdAt");
-- Modify "MerchantApplication" table
ALTER TABLE "MerchantApplication" ADD CONSTRAINT "MerchantApplication_appealId_fkey" FOREIGN KEY ("appealId") REFERENCES "MerchantAppeal" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create index "MerchantApplication_appealId_key" to table: "MerchantApplication"
-- An overturned appeal allows one new application.
CREATE UNIQUE INDEX "MerchantApplication_appealId_key" ON "MerchantApplication" ("appealId");
-- Modify "OutletDocument" table
ALTER TABLE "OutletDocument" ADD CONSTRAINT "OutletDocument_outletApplicationId_fkey" FOREIGN KEY ("outletApplicationId") REFERENCES "OutletApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- ---------------------------------------------------------------------------
-- Documents and compliance (merchant Part 3)
-- ---------------------------------------------------------------------------
-- Create enum type "DocumentVerificationMethod"
CREATE TYPE "DocumentVerificationMethod" AS ENUM ('MANUAL', 'EXTERNAL', 'HYBRID');
-- Create enum type "RequirementEnforcementAction"
CREATE TYPE "RequirementEnforcementAction" AS ENUM ('WARN', 'RESTRICT_ORDERS', 'SUSPEND_OUTLET', 'SUSPEND_MERCHANT');
-- Create enum type "RequirementSetReason"
CREATE TYPE "RequirementSetReason" AS ENUM ('SUBMISSION', 'SCOPE_CHANGED', 'REEVALUATION', 'BACKFILL');
-- Create enum type "DocumentDecisionKind"
CREATE TYPE "DocumentDecisionKind" AS ENUM ('VERIFIED', 'SENT_BACK', 'INVALIDATED');
-- Create "DocumentRequirement" table
-- When a document type is asked for, and what follows when it is not there
-- (architecture §5.2). A row is one version of a rule ("ruleId"); a change
-- closes the version in force and adds the next, so what applied at any time
-- can be read back. Only "effectiveTo" is ever updated.
CREATE TABLE "DocumentRequirement" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "ruleId" text NOT NULL,
  "version" integer NOT NULL,
  "documentTypeId" text NOT NULL,
  -- MERCHANT or OUTLET.
  "scope" "DocumentScope" NOT NULL,
  "countryId" text NOT NULL,
  -- NULL in each of these: any.
  "cityId" text NULL,
  "merchantTypeId" text NULL,
  "operatingFormatId" text NULL,
  "isRequired" boolean NOT NULL,
  -- Required by law: no narrower rule, waiver or override removes it.
  "legallyMandatory" boolean NOT NULL DEFAULT false,
  "verificationMethod" "DocumentVerificationMethod" NOT NULL DEFAULT 'MANUAL',
  "severity" "DocumentComplianceSeverity" NOT NULL,
  "requiresExpiry" boolean NOT NULL,
  "expiryWarningDays" integer NOT NULL,
  "gracePeriodDays" integer NOT NULL,
  "enforcementAction" "RequirementEnforcementAction" NOT NULL,
  "effectiveFrom" timestamp(3) NOT NULL,
  "effectiveTo" timestamp(3) NULL,
  "createdByAdminId" text NULL,
  "changeReason" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "DocumentRequirement_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_merchantTypeId_fkey" FOREIGN KEY ("merchantTypeId") REFERENCES "MerchantType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_operatingFormatId_fkey" FOREIGN KEY ("operatingFormatId") REFERENCES "OperatingFormat" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentRequirement_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "DocumentRequirement_scope_check" CHECK ("scope" IN ('MERCHANT', 'OUTLET') AND ("scope" = 'OUTLET' OR ("cityId" IS NULL AND "operatingFormatId" IS NULL))),
  CONSTRAINT "DocumentRequirement_action_check" CHECK (("enforcementAction" <> 'SUSPEND_OUTLET' OR "scope" = 'OUTLET') AND ("enforcementAction" <> 'SUSPEND_MERCHANT' OR "scope" = 'MERCHANT')),
  CONSTRAINT "DocumentRequirement_legal_check" CHECK ("isRequired" OR NOT "legallyMandatory"),
  -- What the law requires has no grace period.
  CONSTRAINT "DocumentRequirement_legal_grace_check" CHECK ("gracePeriodDays" = 0 OR NOT "legallyMandatory"),
  CONSTRAINT "DocumentRequirement_values_check" CHECK ("version" >= 1 AND "expiryWarningDays" BETWEEN 0 AND 365 AND "gracePeriodDays" BETWEEN 0 AND 365),
  CONSTRAINT "DocumentRequirement_period_check" CHECK ("effectiveTo" IS NULL OR "effectiveTo" >= "effectiveFrom")
);
-- Create index "DocumentRequirement_ruleId_version_key" to table: "DocumentRequirement"
CREATE UNIQUE INDEX "DocumentRequirement_ruleId_version_key" ON "DocumentRequirement" ("ruleId", "version");
-- Create index "DocumentRequirement_countryId_scope_idx" to table: "DocumentRequirement"
CREATE INDEX "DocumentRequirement_countryId_scope_idx" ON "DocumentRequirement" ("countryId", "scope");
-- Create index "DocumentRequirement_cityId_idx" to table: "DocumentRequirement"
CREATE INDEX "DocumentRequirement_cityId_idx" ON "DocumentRequirement" ("cityId");
-- Create index "DocumentRequirement_open_key" to table: "DocumentRequirement"
-- One open rule for the same type and applicability.
CREATE UNIQUE INDEX "DocumentRequirement_open_key" ON "DocumentRequirement" ("documentTypeId", (COALESCE("cityId", '')), (COALESCE("merchantTypeId", '')), (COALESCE("operatingFormatId", ''))) WHERE ("effectiveTo" IS NULL);
-- Create "ApplicationRequirementSet" table
-- The requirements an application answers, frozen at submission (architecture
-- §5.2): every one that applied, optional ones and those without a document
-- included. Append-only; an application is held to its latest.
-- Append-only: a trigger refuses every UPDATE and DELETE. It is only in
-- migration 20261222230957, because Atlas's community edition refuses functions
-- in this file; TestAppendOnlyRecords holds it.
CREATE TABLE "ApplicationRequirementSet" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantApplicationId" text NULL,
  "outletApplicationId" text NULL,
  "revision" integer NOT NULL,
  "reason" "RequirementSetReason" NOT NULL,
  -- What they were resolved for.
  "countryId" text NOT NULL,
  "cityId" text NULL,
  "merchantTypeId" text NOT NULL,
  "operatingFormatId" text NULL,
  "requirements" jsonb NOT NULL,
  "resolvedAt" timestamp(3) NOT NULL,
  "createdByAdminId" text NULL,
  "createdByMerchantUserId" text NULL,
  "justification" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ApplicationRequirementSet_merchantApplicationId_fkey" FOREIGN KEY ("merchantApplicationId") REFERENCES "MerchantApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ApplicationRequirementSet_outletApplicationId_fkey" FOREIGN KEY ("outletApplicationId") REFERENCES "OutletApplication" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ApplicationRequirementSet_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "ApplicationRequirementSet_createdByMerchantUserId_fkey" FOREIGN KEY ("createdByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "ApplicationRequirementSet_owner_check" CHECK (("merchantApplicationId" IS NULL) <> ("outletApplicationId" IS NULL)),
  CONSTRAINT "ApplicationRequirementSet_revision_check" CHECK ("revision" >= 1),
  CONSTRAINT "ApplicationRequirementSet_reevaluation_check" CHECK ("reason" <> 'REEVALUATION' OR ("createdByAdminId" IS NOT NULL AND "justification" IS NOT NULL))
);
-- Create index "ApplicationRequirementSet_merchantApplicationId_revision_key" to table: "ApplicationRequirementSet"
CREATE UNIQUE INDEX "ApplicationRequirementSet_merchantApplicationId_revision_key" ON "ApplicationRequirementSet" ("merchantApplicationId", "revision");
-- Create index "ApplicationRequirementSet_outletApplicationId_revision_key" to table: "ApplicationRequirementSet"
CREATE UNIQUE INDEX "ApplicationRequirementSet_outletApplicationId_revision_key" ON "ApplicationRequirementSet" ("outletApplicationId", "revision");
-- Modify "ReviewSubmission" table
ALTER TABLE "ReviewSubmission" ADD CONSTRAINT "ReviewSubmission_requirementSetId_fkey" FOREIGN KEY ("requirementSetId") REFERENCES "ApplicationRequirementSet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create "DocumentDecision" table
-- Each decision on a document, with the exact version and content decided on.
-- Append-only.
-- Append-only: a trigger refuses every UPDATE and DELETE. It is only in
-- migration 20261222230957, because Atlas's community edition refuses functions
-- in this file; TestAppendOnlyRecords holds it.
CREATE TABLE "DocumentDecision" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantDocumentId" text NULL,
  "outletDocumentId" text NULL,
  "documentVersion" integer NOT NULL,
  -- NULL: decided before its file was hashed.
  "contentSha256" text NULL,
  "kind" "DocumentDecisionKind" NOT NULL,
  "previousStatus" "DocumentStatus" NOT NULL,
  "reasonCode" text NULL,
  -- What the merchant is told.
  "message" text NULL,
  -- Admins only.
  "internalNote" text NULL,
  -- The submission under review, for an application's document.
  "reviewSubmissionId" text NULL,
  "decidedByAdminId" text NOT NULL,
  "decidedAt" timestamp(3) NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "DocumentDecision_merchantDocumentId_fkey" FOREIGN KEY ("merchantDocumentId") REFERENCES "MerchantDocument" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentDecision_outletDocumentId_fkey" FOREIGN KEY ("outletDocumentId") REFERENCES "OutletDocument" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentDecision_reviewSubmissionId_fkey" FOREIGN KEY ("reviewSubmissionId") REFERENCES "ReviewSubmission" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "DocumentDecision_decidedByAdminId_fkey" FOREIGN KEY ("decidedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "DocumentDecision_document_check" CHECK (("merchantDocumentId" IS NULL) <> ("outletDocumentId" IS NULL)),
  CONSTRAINT "DocumentDecision_reason_check" CHECK ("kind" = 'VERIFIED' OR ("reasonCode" IS NOT NULL AND "message" IS NOT NULL))
);
-- Create index "DocumentDecision_merchantDocumentId_idx" to table: "DocumentDecision"
CREATE INDEX "DocumentDecision_merchantDocumentId_idx" ON "DocumentDecision" ("merchantDocumentId");
-- Create index "DocumentDecision_outletDocumentId_idx" to table: "DocumentDecision"
CREATE INDEX "DocumentDecision_outletDocumentId_idx" ON "DocumentDecision" ("outletDocumentId");
-- Create "InspectionEvidence" table
-- The files of an inspection, sealed like documents. None is added or removed
-- once the inspection has its outcome.
CREATE TABLE "InspectionEvidence" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "inspectionId" text NOT NULL,
  "storageKey" text NOT NULL,
  "mimeType" text NULL,
  "fileSize" integer NULL,
  "uploadId" text NULL,
  -- NULL: attached before Part 3, never hashed.
  "contentSha256" text NULL,
  "contentEtag" text NULL,
  "hashedAt" timestamp(3) NULL,
  "sealedAt" timestamp(3) NULL,
  "uploadedByAdminId" text NULL,
  "uploadedAt" timestamp(3) NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "InspectionEvidence_inspectionId_fkey" FOREIGN KEY ("inspectionId") REFERENCES "OutletInspection" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "InspectionEvidence_uploadedByAdminId_fkey" FOREIGN KEY ("uploadedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "InspectionEvidence_content_check" CHECK ((("contentSha256" IS NULL) = ("hashedAt" IS NULL)) AND ("sealedAt" IS NULL OR ("contentSha256" IS NOT NULL AND "contentEtag" IS NOT NULL)))
);
-- Create index "InspectionEvidence_inspectionId_storageKey_key" to table: "InspectionEvidence"
CREATE UNIQUE INDEX "InspectionEvidence_inspectionId_storageKey_key" ON "InspectionEvidence" ("inspectionId", "storageKey");
-- Create index "InspectionEvidence_uploadId_key" to table: "InspectionEvidence"
CREATE UNIQUE INDEX "InspectionEvidence_uploadId_key" ON "InspectionEvidence" ("uploadId");
-- Create "PayoutAccountProof" table
-- Finance's proof of ownership of a payout account. It is not a compliance
-- document: Finance decides on it with the account.
CREATE TABLE "PayoutAccountProof" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "payoutAccountId" text NOT NULL,
  "documentTypeId" text NOT NULL,
  "storageKey" text NOT NULL,
  "documentName" text NULL,
  "fileSize" integer NULL,
  "mimeType" text NULL,
  "status" "DocumentStatus" NOT NULL DEFAULT 'PENDING',
  "uploadedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "PayoutAccountProof_payoutAccountId_fkey" FOREIGN KEY ("payoutAccountId") REFERENCES "MerchantPayoutAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "PayoutAccountProof_documentTypeId_fkey" FOREIGN KEY ("documentTypeId") REFERENCES "DocumentTypeConfig" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "PayoutAccountProof_payoutAccountId_idx" to table: "PayoutAccountProof"
CREATE INDEX "PayoutAccountProof_payoutAccountId_idx" ON "PayoutAccountProof" ("payoutAccountId");
-- Merchant Management Part 4: readiness, activation and availability. Go only.
-- Create "MerchantOperatingHours" table
-- A merchant's default week, used by the outlets that say they follow it.
-- A replaced week stays as history: "isActive" false, "validUntil" its end.
CREATE TABLE "MerchantOperatingHours" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "dayOfWeek" "DayOfWeek" NOT NULL,
  "openTime" text NOT NULL,
  "closeTime" text NOT NULL,
  "isClosed" boolean NOT NULL DEFAULT false,
  "isActive" boolean NOT NULL DEFAULT true,
  "validUntil" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "MerchantOperatingHours_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "MerchantOperatingHours_history_check" CHECK ("isActive" = ("validUntil" IS NULL))
);
-- Create index "MerchantOperatingHours_merchantId_idx" to table: "MerchantOperatingHours"
CREATE INDEX "MerchantOperatingHours_merchantId_idx" ON "MerchantOperatingHours" ("merchantId");
-- Hand-written (ADR-0006 §6): one entry per day of the week in force.
-- Create index "MerchantOperatingHours_merchantId_dayOfWeek_active_key" to table: "MerchantOperatingHours"
CREATE UNIQUE INDEX "MerchantOperatingHours_merchantId_dayOfWeek_active_key" ON "MerchantOperatingHours" ("merchantId", "dayOfWeek") WHERE "isActive";
-- Create enum type "OutletOverrideMode"
CREATE TYPE "OutletOverrideMode" AS ENUM ('FORCE_OPEN', 'FORCE_CLOSED');
-- Create "OutletAvailabilityOverride" table
-- A merchant's say over an outlet's schedule (architecture §7). No row in force
-- is AUTO. It always ends: at the schedule's next boundary, or at an explicit
-- time within the platform's maximum. It is availability, never lifecycle.
CREATE TABLE "OutletAvailabilityOverride" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "outletId" text NOT NULL,
  "merchantId" text NOT NULL,
  "mode" "OutletOverrideMode" NOT NULL,
  "startsAt" timestamp(3) NOT NULL,
  "endsAt" timestamp(3) NOT NULL,
  -- true: "endsAt" was the schedule's next boundary, not a time the merchant chose.
  "untilBoundary" boolean NOT NULL,
  -- Why the outlet was closed by hand. NULL on an opening, and on rows older than it.
  "reason" text NULL,
  "createdByMerchantUserId" text NULL,
  -- Ended before "endsAt": back to AUTO, or replaced by another override.
  "endedAt" timestamp(3) NULL,
  "endedByMerchantUserId" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletAvailabilityOverride_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletAvailabilityOverride_createdByMerchantUserId_fkey" FOREIGN KEY ("createdByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletAvailabilityOverride_endedByMerchantUserId_fkey" FOREIGN KEY ("endedByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "OutletAvailabilityOverride_period_check" CHECK ("endsAt" > "startsAt")
);
-- Create index "OutletAvailabilityOverride_outletId_idx" to table: "OutletAvailabilityOverride"
CREATE INDEX "OutletAvailabilityOverride_outletId_idx" ON "OutletAvailabilityOverride" ("outletId");
-- Hand-written (ADR-0006 §6): an outlet has one override at most; the next one
-- ends the last, expired or not.
-- Create index "OutletAvailabilityOverride_outletId_open_key" to table: "OutletAvailabilityOverride"
CREATE UNIQUE INDEX "OutletAvailabilityOverride_outletId_open_key" ON "OutletAvailabilityOverride" ("outletId") WHERE ("endedAt" IS NULL);
-- Create "OutletReadinessPolicy" table
-- What an outlet needs before it is activated, where a country, city, business
-- type or operating format says otherwise than the platform's default
-- (architecture §6). A NULL level says nothing. Of the policies that reach an
-- outlet the strictest one that speaks decides. Ended, never deleted.
CREATE TABLE "OutletReadinessPolicy" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "countryId" text NOT NULL,
  "cityId" text NULL,
  "merchantTypeId" text NULL,
  "operatingFormatId" text NULL,
  "activation" text NULL,
  "finance" text NULL,
  "catalogue" text NULL,
  "inspection" text NULL,
  "reason" text NOT NULL,
  "financeLegalBasis" text NULL,
  "createdByAdminId" text NULL,
  "updatedByAdminId" text NULL,
  "endedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "OutletReadinessPolicy_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletReadinessPolicy_cityId_fkey" FOREIGN KEY ("cityId") REFERENCES "City" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletReadinessPolicy_merchantTypeId_fkey" FOREIGN KEY ("merchantTypeId") REFERENCES "MerchantType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletReadinessPolicy_operatingFormatId_fkey" FOREIGN KEY ("operatingFormatId") REFERENCES "OperatingFormat" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletReadinessPolicy_createdByAdminId_fkey" FOREIGN KEY ("createdByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "OutletReadinessPolicy_updatedByAdminId_fkey" FOREIGN KEY ("updatedByAdminId") REFERENCES "AdminUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6). A policy that ended before the legal basis was
  -- asked for keeps what it said (finance_basis_check).
  CONSTRAINT "OutletReadinessPolicy_levels_check" CHECK ("activation" IN ('AUTOMATIC', 'MANUAL') AND "finance" IN ('ADVISORY', 'REVIEW', 'REQUIRED') AND "catalogue" IN ('ADVISORY', 'REVIEW', 'REQUIRED') AND "inspection" = 'REQUIRED'),
  CONSTRAINT "OutletReadinessPolicy_finance_basis_check" CHECK (CASE WHEN "finance" IS NOT DISTINCT FROM 'REQUIRED' THEN "endedAt" IS NOT NULL OR ("financeLegalBasis" IS NOT NULL AND char_length(btrim("financeLegalBasis")) >= 10) ELSE "financeLegalBasis" IS NULL END),
  CONSTRAINT "OutletReadinessPolicy_speaks_check" CHECK (num_nonnulls("activation", "finance", "catalogue", "inspection") > 0)
);
-- Hand-written (ADR-0006 §6): one policy in force per scope.
-- Create index "OutletReadinessPolicy_scope_open_key" to table: "OutletReadinessPolicy"
CREATE UNIQUE INDEX "OutletReadinessPolicy_scope_open_key" ON "OutletReadinessPolicy" ("countryId", (COALESCE("cityId", ''::text)), (COALESCE("merchantTypeId", ''::text)), (COALESCE("operatingFormatId", ''::text))) WHERE ("endedAt" IS NULL);
-- ─── Outlet Catalogue Management (Menu & Catalogue Part 2) ───────────────────
-- Create enum type "CatalogueMenuStatus"
CREATE TYPE "CatalogueMenuStatus" AS ENUM ('DRAFT', 'PUBLISHED', 'RETIRED');
-- Create enum type "CatalogueChangeKind"
CREATE TYPE "CatalogueChangeKind" AS ENUM ('MENU_PUBLISH', 'MENU_RETIRE', 'ITEM_PRICE', 'OFFERING_PRICE');
-- Create enum type "CatalogueChangeStatus"
CREATE TYPE "CatalogueChangeStatus" AS ENUM ('PENDING', 'APPLIED', 'CANCELLED', 'FAILED', 'NO_EFFECT');
-- Create "OutletSection" table
-- How an outlet arranges its merchant's sections, for all its menus. No row, or
-- a NULL place: as the merchant has it.
CREATE TABLE "OutletSection" (
  "outletId" text NOT NULL,
  "sectionId" text NOT NULL,
  "merchantId" text NOT NULL,
  "isHidden" boolean NOT NULL DEFAULT false,
  "position" integer NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("outletId", "sectionId"),
  CONSTRAINT "OutletSection_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletSection_sectionId_merchantId_fkey" FOREIGN KEY ("sectionId", "merchantId") REFERENCES "MenuSection" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "OutletSection_sectionId_idx" to table: "OutletSection"
CREATE INDEX "OutletSection_sectionId_idx" ON "OutletSection" ("sectionId");
-- Create "OutletChoiceSoldOut" table
-- A row: the choice cannot be had at this outlet, until then or (NULL) until
-- somebody says so. Beside "ModifierOption"."isAvailable", which is for every outlet.
CREATE TABLE "OutletChoiceSoldOut" (
  "outletId" text NOT NULL,
  "optionId" text NOT NULL,
  "merchantId" text NOT NULL,
  "until" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("outletId", "optionId"),
  CONSTRAINT "OutletChoiceSoldOut_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletChoiceSoldOut_optionId_merchantId_fkey" FOREIGN KEY ("optionId", "merchantId") REFERENCES "ModifierOption" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "OutletChoiceSoldOut_optionId_idx" to table: "OutletChoiceSoldOut"
CREATE INDEX "OutletChoiceSoldOut_optionId_idx" ON "OutletChoiceSoldOut" ("optionId");
-- Create "OutletAddOnSoldOut" table
CREATE TABLE "OutletAddOnSoldOut" (
  "outletId" text NOT NULL,
  "addOnId" text NOT NULL,
  "merchantId" text NOT NULL,
  "until" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("outletId", "addOnId"),
  CONSTRAINT "OutletAddOnSoldOut_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "OutletAddOnSoldOut_addOnId_merchantId_fkey" FOREIGN KEY ("addOnId", "merchantId") REFERENCES "AddOn" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "OutletAddOnSoldOut_addOnId_idx" to table: "OutletAddOnSoldOut"
CREATE INDEX "OutletAddOnSoldOut_addOnId_idx" ON "OutletAddOnSoldOut" ("addOnId");
-- Create "ComboSlot" table
-- One place in a combo: the customer takes one of its items.
CREATE TABLE "ComboSlot" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "comboId" text NOT NULL,
  "merchantId" text NOT NULL,
  "name" text NOT NULL,
  "isRequired" boolean NOT NULL,
  "position" integer NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "ComboSlot_comboId_merchantId_fkey" FOREIGN KEY ("comboId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "ComboSlot_comboId_idx" to table: "ComboSlot"
CREATE INDEX "ComboSlot_comboId_idx" ON "ComboSlot" ("comboId");
-- Create index "ComboSlot_id_merchantId_key" to table: "ComboSlot"
CREATE UNIQUE INDEX "ComboSlot_id_merchantId_key" ON "ComboSlot" ("id", "merchantId");
-- Create "ComboSlotItem" table
CREATE TABLE "ComboSlotItem" (
  "slotId" text NOT NULL,
  "menuItemId" text NOT NULL,
  "merchantId" text NOT NULL,
  -- What taking this one adds to the combo's price.
  "upchargeMinor" integer NOT NULL,
  "position" integer NOT NULL,
  PRIMARY KEY ("slotId", "menuItemId"),
  CONSTRAINT "ComboSlotItem_slotId_merchantId_fkey" FOREIGN KEY ("slotId", "merchantId") REFERENCES "ComboSlot" ("id", "merchantId") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "ComboSlotItem_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE NO ACTION,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "ComboSlotItem_upchargeMinor_check" CHECK ("upchargeMinor" >= 0 AND "upchargeMinor" <= 100000000)
);
-- Create index "ComboSlotItem_menuItemId_idx" to table: "ComboSlotItem"
CREATE INDEX "ComboSlotItem_menuItemId_idx" ON "ComboSlotItem" ("menuItemId");
-- Create "CatalogueMenu" table
-- A merchant's reusable menu.
CREATE TABLE "CatalogueMenu" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "name" text NOT NULL,
  "description" text NULL,
  "status" "CatalogueMenuStatus" NOT NULL DEFAULT 'DRAFT',
  -- Served all day, every day, but for its special dates; false: its windows.
  "alwaysOn" boolean NOT NULL DEFAULT true,
  "imageOriginalKey" text NULL,
  "imageKey" text NULL,
  "imageWidth" integer NULL,
  "imageHeight" integer NULL,
  "imageBlurDataUrl" text NULL,
  -- The words of the label, as "MenuSection" has them. One that is not cleared is shown
  -- to customers under a neutral heading; what is under it stays on sale.
  "reviewStatus" "ProfileReviewStatus" NOT NULL DEFAULT 'AUTO_APPROVED',
  "flagReasons" text[] NULL,
  "flaggedAt" timestamp(3) NULL,
  "reviewedAt" timestamp(3) NULL,
  "reviewedByAdminId" text NULL,
  "rejectionReason" text NULL,
  "merchantUpdatedAt" timestamp(3) NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "CatalogueMenu_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  -- Hand-written (ADR-0006 §6): a picture is whole, or there is none.
  CONSTRAINT "CatalogueMenu_image_check" CHECK (num_nonnulls("imageOriginalKey", "imageKey", "imageWidth", "imageHeight", "imageBlurDataUrl") IN (0, 5))
);
-- Create index "CatalogueMenu_id_merchantId_key" to table: "CatalogueMenu"
CREATE UNIQUE INDEX "CatalogueMenu_id_merchantId_key" ON "CatalogueMenu" ("id", "merchantId");
-- Create index "CatalogueMenu_imageKey_key" to table: "CatalogueMenu"
CREATE UNIQUE INDEX "CatalogueMenu_imageKey_key" ON "CatalogueMenu" ("imageKey");
-- Create index "CatalogueMenu_imageOriginalKey_key" to table: "CatalogueMenu"
CREATE UNIQUE INDEX "CatalogueMenu_imageOriginalKey_key" ON "CatalogueMenu" ("imageOriginalKey");
-- Create index "CatalogueMenu_merchantId_idx" to table: "CatalogueMenu"
CREATE INDEX "CatalogueMenu_merchantId_idx" ON "CatalogueMenu" ("merchantId");
-- Create index "CatalogueMenu_reviewStatus_idx" to table: "CatalogueMenu"
CREATE INDEX "CatalogueMenu_reviewStatus_idx" ON "CatalogueMenu" ("reviewStatus");
-- Create "CatalogueMenuItem" table
CREATE TABLE "CatalogueMenuItem" (
  "menuId" text NOT NULL,
  "menuItemId" text NOT NULL,
  "merchantId" text NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("menuId", "menuItemId"),
  CONSTRAINT "CatalogueMenuItem_menuId_merchantId_fkey" FOREIGN KEY ("menuId", "merchantId") REFERENCES "CatalogueMenu" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CatalogueMenuItem_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "CatalogueMenuItem_menuItemId_idx" to table: "CatalogueMenuItem"
CREATE INDEX "CatalogueMenuItem_menuItemId_idx" ON "CatalogueMenuItem" ("menuItemId");
-- Create "CatalogueMenuOutlet" table
CREATE TABLE "CatalogueMenuOutlet" (
  "menuId" text NOT NULL,
  "outletId" text NOT NULL,
  "merchantId" text NOT NULL,
  -- NULL: the menu's own schedule. Set: this outlet has a schedule of its own.
  "alwaysOn" boolean NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("menuId", "outletId"),
  CONSTRAINT "CatalogueMenuOutlet_menuId_merchantId_fkey" FOREIGN KEY ("menuId", "merchantId") REFERENCES "CatalogueMenu" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CatalogueMenuOutlet_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create index "CatalogueMenuOutlet_outletId_idx" to table: "CatalogueMenuOutlet"
CREATE INDEX "CatalogueMenuOutlet_outletId_idx" ON "CatalogueMenuOutlet" ("outletId");
-- Create "OutletCatalogue" table
-- An outlet that published a menu. From then on its published menus say what it
-- sells, and retiring them all leaves nothing on sale; an outlet without a row
-- sells everything it offers, always. Never deleted: a menu may be unassigned or
-- retired, and that the outlet once chose menus stays true.
CREATE TABLE "OutletCatalogue" (
  "outletId" text NOT NULL,
  "merchantId" text NOT NULL,
  "menusSince" timestamp(3) NOT NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("outletId"),
  CONSTRAINT "OutletCatalogue_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT
);
-- Create "CatalogueMenuWindow" table
-- When a menu is served each week, on the clock of the outlet serving it. One
-- that closes at or before it opens closes the next day.
CREATE TABLE "CatalogueMenuWindow" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "menuId" text NOT NULL,
  -- NULL: of the menu's own schedule.
  "outletId" text NULL,
  "dayOfWeek" "DayOfWeek" NOT NULL,
  "openTime" text NOT NULL,
  "closeTime" text NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "CatalogueMenuWindow_menuId_fkey" FOREIGN KEY ("menuId") REFERENCES "CatalogueMenu" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CatalogueMenuWindow_menuId_outletId_fkey" FOREIGN KEY ("menuId", "outletId") REFERENCES "CatalogueMenuOutlet" ("menuId", "outletId") ON UPDATE CASCADE ON DELETE CASCADE,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "CatalogueMenuWindow_time_check" CHECK ("openTime" ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$' AND "closeTime" ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$')
);
-- Create index "CatalogueMenuWindow_menuId_outletId_idx" to table: "CatalogueMenuWindow"
CREATE INDEX "CatalogueMenuWindow_menuId_outletId_idx" ON "CatalogueMenuWindow" ("menuId", "outletId");
-- Create "CatalogueMenuDate" table
-- A date served otherwise: these windows replace the week's that open that day.
-- One row without times: not served.
CREATE TABLE "CatalogueMenuDate" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "menuId" text NOT NULL,
  -- NULL: of the menu's own schedule.
  "outletId" text NULL,
  "date" date NOT NULL,
  "openTime" text NULL,
  "closeTime" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "CatalogueMenuDate_menuId_fkey" FOREIGN KEY ("menuId") REFERENCES "CatalogueMenu" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CatalogueMenuDate_menuId_outletId_fkey" FOREIGN KEY ("menuId", "outletId") REFERENCES "CatalogueMenuOutlet" ("menuId", "outletId") ON UPDATE CASCADE ON DELETE CASCADE,
  -- Hand-written (ADR-0006 §6).
  CONSTRAINT "CatalogueMenuDate_time_check" CHECK (
    ("openTime" IS NULL AND "closeTime" IS NULL)
    OR ("openTime" IS NOT NULL AND "closeTime" IS NOT NULL
        AND "openTime" ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$' AND "closeTime" ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'))
);
-- Create index "CatalogueMenuDate_menuId_outletId_idx" to table: "CatalogueMenuDate"
CREATE INDEX "CatalogueMenuDate_menuId_outletId_idx" ON "CatalogueMenuDate" ("menuId", "outletId");
-- Create "CatalogueScheduledChange" table
-- A change a merchant decided on for later. It is checked again when it is due;
-- one that cannot be made any more is FAILED, with why, and changes nothing.
CREATE TABLE "CatalogueScheduledChange" (
  "id" text NOT NULL DEFAULT (gen_random_uuid())::text,
  "merchantId" text NOT NULL,
  "kind" "CatalogueChangeKind" NOT NULL,
  "menuId" text NULL,
  "menuItemId" text NULL,
  "outletId" text NULL,
  -- The price rule, as the API writes one; NULL for a menu.
  "price" jsonb NULL,
  "effectiveAt" timestamp(3) NOT NULL,
  -- The clock the merchant named the time on.
  "timezone" text NOT NULL,
  "status" "CatalogueChangeStatus" NOT NULL DEFAULT 'PENDING',
  "createdByMerchantUserId" text NULL,
  -- When it was applied, cancelled or failed.
  "endedAt" timestamp(3) NULL,
  "cancelledByMerchantUserId" text NULL,
  "failureCode" text NULL,
  "failureMessage" text NULL,
  "createdAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id"),
  CONSTRAINT "CatalogueScheduledChange_menuId_merchantId_fkey" FOREIGN KEY ("menuId", "merchantId") REFERENCES "CatalogueMenu" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CatalogueScheduledChange_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CatalogueScheduledChange_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "CatalogueScheduledChange_createdByMerchantUserId_fkey" FOREIGN KEY ("createdByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "CatalogueScheduledChange_cancelledByMerchantUserId_fkey" FOREIGN KEY ("cancelledByMerchantUserId") REFERENCES "MerchantUser" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  -- Hand-written (ADR-0006 §6): what each kind names, and what each end records.
  CONSTRAINT "CatalogueScheduledChange_target_check" CHECK (CASE
    WHEN "kind" IN ('MENU_PUBLISH', 'MENU_RETIRE') THEN "menuId" IS NOT NULL AND "menuItemId" IS NULL AND "outletId" IS NULL AND "price" IS NULL
    WHEN "kind" = 'ITEM_PRICE' THEN "menuId" IS NULL AND "menuItemId" IS NOT NULL AND "outletId" IS NULL AND "price" IS NOT NULL
    ELSE "menuId" IS NULL AND "menuItemId" IS NOT NULL AND "outletId" IS NOT NULL AND "price" IS NOT NULL END),
  CONSTRAINT "CatalogueScheduledChange_end_check" CHECK (
    ("status" = 'PENDING') = ("endedAt" IS NULL) AND ("status" = 'FAILED') = ("failureCode" IS NOT NULL) AND ("failureCode" IS NULL) = ("failureMessage" IS NULL))
);
-- Create index "CatalogueScheduledChange_merchantId_status_idx" to table: "CatalogueScheduledChange"
CREATE INDEX "CatalogueScheduledChange_merchantId_status_idx" ON "CatalogueScheduledChange" ("merchantId", "status");
-- Hand-written (ADR-0006 §6): what is due, and one pending change for one value.
CREATE INDEX "CatalogueScheduledChange_due_idx" ON "CatalogueScheduledChange" ("effectiveAt") WHERE ("status" = 'PENDING');
CREATE UNIQUE INDEX "CatalogueScheduledChange_menu_pending_key" ON "CatalogueScheduledChange" ("menuId") WHERE ("status" = 'PENDING');
CREATE UNIQUE INDEX "CatalogueScheduledChange_item_pending_key" ON "CatalogueScheduledChange" ("menuItemId") WHERE ("status" = 'PENDING' AND "outletId" IS NULL);
CREATE UNIQUE INDEX "CatalogueScheduledChange_offering_pending_key" ON "CatalogueScheduledChange" ("menuItemId", "outletId") WHERE ("status" = 'PENDING' AND "outletId" IS NOT NULL);
