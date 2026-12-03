-- Modify "AdminActionReason" table
ALTER TABLE "AdminActionReason" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "AdminNotification" table
ALTER TABLE "AdminNotification" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "AdminPermission" table
ALTER TABLE "AdminPermission" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "AdminPermissionSetup" table
ALTER TABLE "AdminPermissionSetup" ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "AdminRole" table
ALTER TABLE "AdminRole" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "AdminUser" table
ALTER TABLE "AdminUser" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "AdminUserPermission" table
ALTER TABLE "AdminUserPermission" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "AdminUserScope" table
ALTER TABLE "AdminUserScope" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "AuditLog" table
ALTER TABLE "AuditLog" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "AuditLogArchive" table
ALTER TABLE "AuditLogArchive" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "City" table
ALTER TABLE "City" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "ConsumerAccount" table
ALTER TABLE "ConsumerAccount" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "ConsumerAddress" table
ALTER TABLE "ConsumerAddress" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "ConsumerMarket" table
ALTER TABLE "ConsumerMarket" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "Country" table
ALTER TABLE "Country" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "CountryFinancialConfig" table
ALTER TABLE "CountryFinancialConfig" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "CountryPaymentMethod" table
ALTER TABLE "CountryPaymentMethod" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "CountryProviderAccount" table
ALTER TABLE "CountryProviderAccount" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "CountryTaxConfig" table
ALTER TABLE "CountryTaxConfig" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "CountryTaxRate" table
ALTER TABLE "CountryTaxRate" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "Cuisine" table
ALTER TABLE "Cuisine" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "CuisineCountry" table
ALTER TABLE "CuisineCountry" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "Currency" table
ALTER TABLE "Currency" ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "DashboardStat" table
ALTER TABLE "DashboardStat" ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "DeliveryZone" table
ALTER TABLE "DeliveryZone" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "DietaryTag" table
ALTER TABLE "DietaryTag" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "DietaryTagCountry" table
ALTER TABLE "DietaryTagCountry" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "Discount" table
ALTER TABLE "Discount" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "DocumentTypeConfig" table
ALTER TABLE "DocumentTypeConfig" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "DocumentTypeMerchantType" table
ALTER TABLE "DocumentTypeMerchantType" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "HeroPromotion" table
ALTER TABLE "HeroPromotion" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MarketSignal" table
ALTER TABLE "MarketSignal" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "Meal" table
ALTER TABLE "Meal" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MealEscalation" table
ALTER TABLE "MealEscalation" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MealPlan" table
ALTER TABLE "MealPlan" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MealPlanBatchZone" table
ALTER TABLE "MealPlanBatchZone" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MealPlanSubscription" table
ALTER TABLE "MealPlanSubscription" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "Menu" table
ALTER TABLE "Menu" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MenuItem" table
ALTER TABLE "MenuItem" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MenuItemImage" table
ALTER TABLE "MenuItemImage" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "MenuSection" table
ALTER TABLE "MenuSection" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantAccount" table
ALTER TABLE "MerchantAccount" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantAppeal" table
ALTER TABLE "MerchantAppeal" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantApplication" table
ALTER TABLE "MerchantApplication" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantCommissionConfig" table
ALTER TABLE "MerchantCommissionConfig" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "MerchantCommissionRateHistory" table
ALTER TABLE "MerchantCommissionRateHistory" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "MerchantComplianceCase" table
ALTER TABLE "MerchantComplianceCase" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantComplianceWaiver" table
ALTER TABLE "MerchantComplianceWaiver" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantDocument" table
ALTER TABLE "MerchantDocument" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantNotification" table
ALTER TABLE "MerchantNotification" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "MerchantPayoutAccount" table
ALTER TABLE "MerchantPayoutAccount" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantProfile" table
ALTER TABLE "MerchantProfile" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "MerchantType" table
ALTER TABLE "MerchantType" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "MerchantTypeCountry" table
ALTER TABLE "MerchantTypeCountry" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "MerchantUser" table
ALTER TABLE "MerchantUser" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "ModifierGroup" table
ALTER TABLE "ModifierGroup" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "ModifierOption" table
ALTER TABLE "ModifierOption" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "Outlet" table
ALTER TABLE "Outlet" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "OutletDocument" table
ALTER TABLE "OutletDocument" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "OutletDocumentInheritance" table
ALTER TABLE "OutletDocumentInheritance" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "OutletInspection" table
ALTER TABLE "OutletInspection" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "OutletOperatingHours" table
ALTER TABLE "OutletOperatingHours" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "PaymentMethod" table
ALTER TABLE "PaymentMethod" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "PaymentProvider" table
ALTER TABLE "PaymentProvider" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "ProviderWebhookEvent" table
ALTER TABLE "ProviderWebhookEvent" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text;
-- Modify "Region" table
ALTER TABLE "Region" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "ServiceArea" table
ALTER TABLE "ServiceArea" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "TaxCategory" table
ALTER TABLE "TaxCategory" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
-- Modify "Zone" table
ALTER TABLE "Zone" ALTER COLUMN "id" SET DEFAULT (gen_random_uuid())::text, ALTER COLUMN "updatedAt" SET DEFAULT CURRENT_TIMESTAMP;
