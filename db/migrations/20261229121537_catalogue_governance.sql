-- Menu Part 4, the additive half (docs/menu/PLAN.md §21). It drops no table and no column: every DROP
-- below is a foreign key replaced by the same one with ON DELETE RESTRICT, so that deleting a merchant,
-- an outlet or an item by hand is refused instead of taking its history along.
--
-- Hand-written: what the new keys need of "AdminActionReason". Nothing is repaired here; a person decides.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM "AdminActionReason" r WHERE r."countryId" IS NOT NULL AND NOT EXISTS (SELECT 1 FROM "Country" c WHERE c."id" = r."countryId")) THEN
    RAISE EXCEPTION 'an "AdminActionReason" names a country that does not exist; decide what becomes of it before this migration';
  END IF;
  IF EXISTS (SELECT 1 FROM "AdminActionReason" WHERE "countryId" IS NULL GROUP BY "code" HAVING count(*) > 1) THEN
    RAISE EXCEPTION 'two platform "AdminActionReason" rows share a code; decide which one stays before this migration';
  END IF;
END $$;
-- Add value to enum type: "CatalogueChangeStatus"
ALTER TYPE "CatalogueChangeStatus" ADD VALUE 'NO_EFFECT';
-- Modify "CuisineCountry" table
ALTER TABLE "CuisineCountry" ADD COLUMN "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP;
-- Modify "DietaryTagCountry" table
ALTER TABLE "DietaryTagCountry" ADD COLUMN "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP;
-- Modify "AddOnAllergen" table
ALTER TABLE "AddOnAllergen" DROP CONSTRAINT "AddOnAllergen_addOnId_fkey", ADD CONSTRAINT "AddOnAllergen_addOnId_fkey" FOREIGN KEY ("addOnId") REFERENCES "AddOn" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "AdminActionReason" table
ALTER TABLE "AdminActionReason" ADD COLUMN "updatedAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP, ADD CONSTRAINT "AdminActionReason_countryId_fkey" FOREIGN KEY ("countryId") REFERENCES "Country" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Create index "AdminActionReason_code_platform_key" to table: "AdminActionReason"
CREATE UNIQUE INDEX "AdminActionReason_code_platform_key" ON "AdminActionReason" ("code") WHERE ("countryId" IS NULL);
-- Modify "CatalogueMenu" table
ALTER TABLE "CatalogueMenu" DROP CONSTRAINT "CatalogueMenu_merchantId_fkey", ADD CONSTRAINT "CatalogueMenu_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "CatalogueMenuDate" table
ALTER TABLE "CatalogueMenuDate" DROP CONSTRAINT "CatalogueMenuDate_menuId_fkey", ADD CONSTRAINT "CatalogueMenuDate_menuId_fkey" FOREIGN KEY ("menuId") REFERENCES "CatalogueMenu" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MenuItem" table
ALTER TABLE "MenuItem" DROP CONSTRAINT "MenuItem_merchantId_fkey", ADD CONSTRAINT "MenuItem_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "CatalogueMenuItem" table
ALTER TABLE "CatalogueMenuItem" DROP CONSTRAINT "CatalogueMenuItem_menuId_merchantId_fkey", DROP CONSTRAINT "CatalogueMenuItem_menuItemId_merchantId_fkey", ADD CONSTRAINT "CatalogueMenuItem_menuId_merchantId_fkey" FOREIGN KEY ("menuId", "merchantId") REFERENCES "CatalogueMenu" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "CatalogueMenuItem_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "CatalogueMenuOutlet" table
ALTER TABLE "CatalogueMenuOutlet" DROP CONSTRAINT "CatalogueMenuOutlet_menuId_merchantId_fkey", DROP CONSTRAINT "CatalogueMenuOutlet_outletId_merchantId_fkey", ADD CONSTRAINT "CatalogueMenuOutlet_menuId_merchantId_fkey" FOREIGN KEY ("menuId", "merchantId") REFERENCES "CatalogueMenu" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "CatalogueMenuOutlet_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "CatalogueMenuWindow" table
ALTER TABLE "CatalogueMenuWindow" DROP CONSTRAINT "CatalogueMenuWindow_menuId_fkey", ADD CONSTRAINT "CatalogueMenuWindow_menuId_fkey" FOREIGN KEY ("menuId") REFERENCES "CatalogueMenu" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "CatalogueScheduledChange" table
ALTER TABLE "CatalogueScheduledChange" DROP CONSTRAINT "CatalogueScheduledChange_menuId_merchantId_fkey", DROP CONSTRAINT "CatalogueScheduledChange_menuItemId_merchantId_fkey", DROP CONSTRAINT "CatalogueScheduledChange_outletId_merchantId_fkey", ADD CONSTRAINT "CatalogueScheduledChange_menuId_merchantId_fkey" FOREIGN KEY ("menuId", "merchantId") REFERENCES "CatalogueMenu" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "CatalogueScheduledChange_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "CatalogueScheduledChange_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "ComboSlot" table
ALTER TABLE "ComboSlot" DROP CONSTRAINT "ComboSlot_comboId_merchantId_fkey", ADD CONSTRAINT "ComboSlot_comboId_merchantId_fkey" FOREIGN KEY ("comboId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "Discount" table
ALTER TABLE "Discount" DROP CONSTRAINT "Discount_merchantId_fkey", ADD CONSTRAINT "Discount_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "DiscountMenuItem" table
ALTER TABLE "DiscountMenuItem" DROP CONSTRAINT "DiscountMenuItem_discountId_fkey", DROP CONSTRAINT "DiscountMenuItem_menuItemId_fkey", ADD CONSTRAINT "DiscountMenuItem_discountId_fkey" FOREIGN KEY ("discountId") REFERENCES "Discount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "DiscountMenuItem_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "DiscountOutlet" table
ALTER TABLE "DiscountOutlet" DROP CONSTRAINT "DiscountOutlet_discountId_fkey", DROP CONSTRAINT "DiscountOutlet_outletId_fkey", ADD CONSTRAINT "DiscountOutlet_discountId_fkey" FOREIGN KEY ("discountId") REFERENCES "Discount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "DiscountOutlet_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "Meal" table
ALTER TABLE "Meal" DROP CONSTRAINT "Meal_menuItemId_merchantId_fkey", DROP CONSTRAINT "Meal_outletId_merchantId_fkey", ADD CONSTRAINT "Meal_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "Meal_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MealEscalation" table
ALTER TABLE "MealEscalation" DROP CONSTRAINT "MealEscalation_mealId_fkey", ADD CONSTRAINT "MealEscalation_mealId_fkey" FOREIGN KEY ("mealId") REFERENCES "Meal" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MealPlan" table
ALTER TABLE "MealPlan" DROP CONSTRAINT "MealPlan_outletId_fkey", ADD CONSTRAINT "MealPlan_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MealPlanBatchZone" table
ALTER TABLE "MealPlanBatchZone" DROP CONSTRAINT "MealPlanBatchZone_mealPlanId_fkey", ADD CONSTRAINT "MealPlanBatchZone_mealPlanId_fkey" FOREIGN KEY ("mealPlanId") REFERENCES "MealPlan" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MealPlanMeal" table
ALTER TABLE "MealPlanMeal" DROP CONSTRAINT "MealPlanMeal_mealId_fkey", DROP CONSTRAINT "MealPlanMeal_mealPlanId_fkey", ADD CONSTRAINT "MealPlanMeal_mealId_fkey" FOREIGN KEY ("mealId") REFERENCES "Meal" ("id") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MealPlanMeal_mealPlanId_fkey" FOREIGN KEY ("mealPlanId") REFERENCES "MealPlan" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MealPlanSubscription" table
ALTER TABLE "MealPlanSubscription" DROP CONSTRAINT "MealPlanSubscription_mealPlanId_fkey", ADD CONSTRAINT "MealPlanSubscription_mealPlanId_fkey" FOREIGN KEY ("mealPlanId") REFERENCES "MealPlan" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "Menu" table
ALTER TABLE "Menu" DROP CONSTRAINT "Menu_outletId_fkey", ADD CONSTRAINT "Menu_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MenuItemAllergen" table
ALTER TABLE "MenuItemAllergen" DROP CONSTRAINT "MenuItemAllergen_menuItemId_fkey", ADD CONSTRAINT "MenuItemAllergen_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MenuItemCuisine" table
ALTER TABLE "MenuItemCuisine" DROP CONSTRAINT "MenuItemCuisine_menuItemId_fkey", ADD CONSTRAINT "MenuItemCuisine_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MenuItemDietaryTag" table
ALTER TABLE "MenuItemDietaryTag" DROP CONSTRAINT "MenuItemDietaryTag_menuItemId_fkey", ADD CONSTRAINT "MenuItemDietaryTag_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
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
-- Create "MenuItemDishType" table
CREATE TABLE "MenuItemDishType" (
  "menuItemId" text NOT NULL,
  "dishTypeId" text NOT NULL,
  "position" integer NOT NULL,
  PRIMARY KEY ("menuItemId", "dishTypeId"),
  CONSTRAINT "MenuItemDishType_dishTypeId_fkey" FOREIGN KEY ("dishTypeId") REFERENCES "DishType" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItemDishType_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT,
  CONSTRAINT "MenuItemDishType_position_check" CHECK (("position" >= 0) AND ("position" <= 2))
);
-- Create index "MenuItemDishType_dishTypeId_idx" to table: "MenuItemDishType"
CREATE INDEX "MenuItemDishType_dishTypeId_idx" ON "MenuItemDishType" ("dishTypeId");
-- Create index "MenuItemDishType_menuItemId_position_key" to table: "MenuItemDishType"
CREATE UNIQUE INDEX "MenuItemDishType_menuItemId_position_key" ON "MenuItemDishType" ("menuItemId", "position");
-- Modify "MenuItemImage" table
ALTER TABLE "MenuItemImage" DROP CONSTRAINT "MenuItemImage_menuItemId_fkey", ADD CONSTRAINT "MenuItemImage_menuItemId_fkey" FOREIGN KEY ("menuItemId") REFERENCES "MenuItem" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "ModifierGroup" table
ALTER TABLE "ModifierGroup" DROP CONSTRAINT "ModifierGroup_merchantId_fkey", ADD CONSTRAINT "ModifierGroup_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MenuItemModifierGroup" table
ALTER TABLE "MenuItemModifierGroup" DROP CONSTRAINT "MenuItemModifierGroup_groupId_merchantId_fkey", DROP CONSTRAINT "MenuItemModifierGroup_menuItemId_merchantId_fkey", ADD CONSTRAINT "MenuItemModifierGroup_groupId_merchantId_fkey" FOREIGN KEY ("groupId", "merchantId") REFERENCES "ModifierGroup" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MenuItemModifierGroup_menuItemId_merchantId_fkey" FOREIGN KEY ("menuItemId", "merchantId") REFERENCES "MenuItem" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MenuMeal" table
ALTER TABLE "MenuMeal" DROP CONSTRAINT "MenuMeal_mealId_outletId_fkey", DROP CONSTRAINT "MenuMeal_menuId_outletId_fkey", ADD CONSTRAINT "MenuMeal_mealId_outletId_fkey" FOREIGN KEY ("mealId", "outletId") REFERENCES "Meal" ("id", "outletId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "MenuMeal_menuId_outletId_fkey" FOREIGN KEY ("menuId", "outletId") REFERENCES "Menu" ("id", "outletId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MenuSection" table
ALTER TABLE "MenuSection" DROP CONSTRAINT "MenuSection_merchantId_fkey", ADD CONSTRAINT "MenuSection_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MerchantCommissionRateHistory" table
ALTER TABLE "MerchantCommissionRateHistory" DROP CONSTRAINT "MerchantCommissionRateHistory_merchantId_fkey", ADD CONSTRAINT "MerchantCommissionRateHistory_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MerchantNotification" table
ALTER TABLE "MerchantNotification" DROP CONSTRAINT "MerchantNotification_merchantId_fkey", ADD CONSTRAINT "MerchantNotification_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MerchantPayoutAccount" table
ALTER TABLE "MerchantPayoutAccount" DROP CONSTRAINT "MerchantPayoutAccount_merchantId_fkey", ADD CONSTRAINT "MerchantPayoutAccount_merchantId_fkey" FOREIGN KEY ("merchantId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "MerchantProfile" table
ALTER TABLE "MerchantProfile" DROP CONSTRAINT "MerchantProfile_merchantAccountId_fkey", ADD CONSTRAINT "MerchantProfile_merchantAccountId_fkey" FOREIGN KEY ("merchantAccountId") REFERENCES "MerchantAccount" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "ModifierOption" table
ALTER TABLE "ModifierOption" DROP CONSTRAINT "ModifierOption_groupId_merchantId_fkey", ADD CONSTRAINT "ModifierOption_groupId_merchantId_fkey" FOREIGN KEY ("groupId", "merchantId") REFERENCES "ModifierGroup" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "OutletAddOnSoldOut" table
ALTER TABLE "OutletAddOnSoldOut" DROP CONSTRAINT "OutletAddOnSoldOut_addOnId_merchantId_fkey", DROP CONSTRAINT "OutletAddOnSoldOut_outletId_merchantId_fkey", ADD CONSTRAINT "OutletAddOnSoldOut_addOnId_merchantId_fkey" FOREIGN KEY ("addOnId", "merchantId") REFERENCES "AddOn" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletAddOnSoldOut_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "OutletCatalogue" table
ALTER TABLE "OutletCatalogue" DROP CONSTRAINT "OutletCatalogue_outletId_merchantId_fkey", ADD CONSTRAINT "OutletCatalogue_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "OutletChoiceSoldOut" table
ALTER TABLE "OutletChoiceSoldOut" DROP CONSTRAINT "OutletChoiceSoldOut_optionId_merchantId_fkey", DROP CONSTRAINT "OutletChoiceSoldOut_outletId_merchantId_fkey", ADD CONSTRAINT "OutletChoiceSoldOut_optionId_merchantId_fkey" FOREIGN KEY ("optionId", "merchantId") REFERENCES "ModifierOption" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletChoiceSoldOut_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "OutletDocumentInheritance" table
ALTER TABLE "OutletDocumentInheritance" DROP CONSTRAINT "OutletDocumentInheritance_outletId_fkey", ADD CONSTRAINT "OutletDocumentInheritance_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "OutletOperatingHours" table
ALTER TABLE "OutletOperatingHours" DROP CONSTRAINT "OutletOperatingHours_outletId_fkey", ADD CONSTRAINT "OutletOperatingHours_outletId_fkey" FOREIGN KEY ("outletId") REFERENCES "Outlet" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Modify "OutletSection" table
ALTER TABLE "OutletSection" DROP CONSTRAINT "OutletSection_outletId_merchantId_fkey", DROP CONSTRAINT "OutletSection_sectionId_merchantId_fkey", ADD CONSTRAINT "OutletSection_outletId_merchantId_fkey" FOREIGN KEY ("outletId", "merchantId") REFERENCES "Outlet" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT, ADD CONSTRAINT "OutletSection_sectionId_merchantId_fkey" FOREIGN KEY ("sectionId", "merchantId") REFERENCES "MenuSection" ("id", "merchantId") ON UPDATE CASCADE ON DELETE RESTRICT;
-- Hand-written: what was there was last changed, as far as anyone knows, when it was made.
UPDATE "CuisineCountry" SET "updatedAt" = "createdAt";
UPDATE "DietaryTagCountry" SET "updatedAt" = "createdAt";
UPDATE "AdminActionReason" SET "updatedAt" = "createdAt";
-- The starting lists. They were the Express backend's seeds, which wrote an admin's changes over;
-- here each entry is added only where nothing has its code (or slug), and is an admin's from then on.
-- Which country offers a cuisine or a dietary tag is decided in the ERP: nothing is switched on.
INSERT INTO "Cuisine" ("code", "slug", "name", "description") VALUES
  ('AFRICAN', 'african', 'African', 'Pan-African dishes not tied to one national cuisine'),
  ('KENYAN', 'kenyan', 'Kenyan', 'Nyama choma, ugali, sukuma wiki and other Kenyan staples'),
  ('ETHIOPIAN', 'ethiopian', 'Ethiopian', 'Injera-based dishes, wat stews and Ethiopian coffee service'),
  ('NIGERIAN', 'nigerian', 'Nigerian', 'Jollof, suya, egusi and other Nigerian staples'),
  ('SWAHILI', 'swahili', 'Swahili coast', 'Coastal East African cooking — pilau, biryani, coconut curries'),
  ('INDIAN', 'indian', 'Indian', 'Curries, tandoor, biryani and Indian street food'),
  ('CHINESE', 'chinese', 'Chinese', 'Stir-fry, noodles, dim sum and Chinese takeaway staples'),
  ('ITALIAN', 'italian', 'Italian', 'Pasta, risotto and Italian mains'),
  ('PIZZA', 'pizza', 'Pizza', 'Pizza-led menus, by the slice or whole'),
  ('BURGERS', 'burgers', 'Burgers', 'Burger-led menus and sides'),
  ('CHICKEN', 'chicken', 'Chicken', 'Fried, grilled and rotisserie chicken'),
  ('SEAFOOD', 'seafood', 'Seafood', 'Fish and shellfish-led menus'),
  ('BBQ_GRILL', 'bbq-grill', 'BBQ & grill', 'Grilled and barbecued meats'),
  ('MIDDLE_EASTERN', 'middle-eastern', 'Middle Eastern', 'Shawarma, mezze, falafel and grilled kebabs'),
  ('MEXICAN', 'mexican', 'Mexican', 'Tacos, burritos and Mexican-style plates'),
  ('JAPANESE', 'japanese', 'Japanese', 'Sushi, ramen and Japanese mains'),
  ('THAI', 'thai', 'Thai', 'Thai curries, noodles and stir-fries'),
  ('BREAKFAST', 'breakfast', 'Breakfast', 'Breakfast and brunch-led menus'),
  ('BAKERY', 'bakery', 'Bakery', 'Bread, pastries and baked goods'),
  ('DESSERTS', 'desserts', 'Desserts', 'Cakes, ice cream and sweet menus'),
  ('HEALTHY', 'healthy', 'Healthy', 'Salads, bowls and lighter menus'),
  ('STREET_FOOD', 'street-food', 'Street food', 'Quick, informal street-style plates'),
  ('BEVERAGES', 'beverages', 'Drinks', 'Coffee, juice, smoothies and other drinks-led menus')
ON CONFLICT DO NOTHING;
INSERT INTO "DietaryTag" ("code", "slug", "name", "description") VALUES
  ('VEGETARIAN', 'vegetarian', 'Vegetarian options', 'Dishes containing no meat or fish'),
  ('VEGAN', 'vegan', 'Vegan options', 'Dishes containing no animal products at all'),
  ('HALAL', 'halal', 'Halal', 'Prepared to halal standards'),
  ('KOSHER', 'kosher', 'Kosher', 'Prepared to kosher standards'),
  ('GLUTEN_FREE', 'gluten-free', 'Gluten-free options', 'Dishes prepared without gluten-containing ingredients'),
  ('NUT_FREE', 'nut-free', 'Nut-free options', 'Dishes prepared without nuts'),
  ('DAIRY_FREE', 'dairy-free', 'Dairy-free options', 'Dishes prepared without dairy'),
  ('LOW_CARB', 'low-carb', 'Low carb options', 'Dishes with reduced carbohydrate content')
ON CONFLICT DO NOTHING;
INSERT INTO "AdminActionReason" ("code", "label", "description", "appliesTo") VALUES
  ('POLICY_VIOLATION', 'Policy violation', 'Violated platform terms of service or operational policies.', '{merchant_account.suspended,outlet.suspended}'),
  ('QUALITY_ISSUES', 'Quality issues', 'Repeated complaints about food quality or hygiene.', '{merchant_account.suspended,outlet.suspended}'),
  ('SAFETY_CONCERN', 'Food safety concern', 'A food safety issue has been reported or identified.', '{merchant_account.suspended,menu_item.suspended,menu_item.banned,meal.hidden,meal.suspended}'),
  ('FRAUDULENT_ACTIVITY', 'Fraudulent activity', 'Suspected or confirmed fraudulent behaviour.', '{merchant_account.suspended,merchant_account.banned,customer.suspended}'),
  ('DOCUMENT_ISSUES', 'Document issues', 'Documents are expired, invalid, or have not been submitted.', '{merchant_account.suspended}'),
  ('INCOMPLETE_DOCUMENTS', 'Incomplete documents', 'Required documents are missing or have not been uploaded.', '{merchant_application.rejected,merchant_application.needs_revision,outlet_application.rejected,outlet_application.needs_revision}'),
  ('DOCUMENT_EXPIRED', 'Expired documents', 'One or more submitted documents have expired.', '{merchant_application.rejected,merchant_application.needs_revision,outlet_application.rejected,outlet_application.needs_revision}'),
  ('INVALID_INFORMATION', 'Invalid business info', 'Business details cannot be verified or are inconsistent.', '{merchant_application.rejected,merchant_application.needs_revision,outlet_application.rejected,outlet_application.needs_revision}'),
  ('INELIGIBLE_TYPE', 'Merchant type not supported', 'This merchant type is not supported in the selected country.', '{merchant_application.rejected}'),
  ('INVALID_BUSINESS_REGISTRATION', 'Invalid Business Registration Document', 'The submitted business registration document could not be verified.', '{merchant_application.needs_revision}'),
  ('TAX_DOCUMENT_UNCLEAR', 'Tax Document Unclear', 'The submitted tax document is illegible, incomplete, or does not match the business details provided.', '{merchant_application.needs_revision}'),
  ('REFUND_POLICY', 'Refund per policy', 'Refund issued per platform refund policy.', '{customer.refund}'),
  ('CUSTOMER_ABUSE', 'Abusive behaviour', 'Customer engaged in abuse towards merchants, couriers, or staff.', '{customer.suspended}'),
  ('EMPLOYMENT_ENDED', 'Employment ended', 'Team member has left the organisation.', '{admin_user.deactivated}'),
  ('TEMPORARY_REVIEW', 'Temporary — under review', 'Account suspended pending investigation or review.', '{admin_user.suspended,merchant_account.suspended}'),
  ('MEAL_INCORRECT_ALLERGENS', 'Incorrect allergen information', 'The allergen information for this dish appears to be inaccurate or incomplete. Please correct it so customers can order safely.', '{menu_item.sent_back,meal.hidden,meal.suspended}'),
  ('MEAL_MISLEADING_DESCRIPTION', 'Misleading name or description', 'The name or description does not accurately describe what the customer receives. Please update it to match the dish.', '{menu_item.sent_back,modifier_group.sent_back,meal.hidden,meal.suspended}'),
  ('MEAL_UNREPRESENTATIVE_PHOTO', 'Photo does not show the dish', 'The photo does not show this dish as it is served. Please upload a photo of the actual dish.', '{menu_item.sent_back,meal.hidden}'),
  ('MEAL_INAPPROPRIATE_CONTENT', 'Inappropriate wording or imagery', 'This dish contains wording or imagery that does not meet our marketplace content standards. Please revise it.', '{menu_item.sent_back,modifier_group.sent_back,meal.hidden,meal.suspended}'),
  ('MEAL_UNCLEAR_OPTIONS', 'Unclear or misleading options', 'One or more of this dish''s options are unclear or do not match what is served. Please revise the options.', '{menu_item.sent_back,modifier_group.sent_back}'),
  ('MEAL_PRICING_ERROR', 'Apparent pricing error', 'The price at this location appears to be entered incorrectly. Please check and correct it.', '{meal.hidden,meal.suspended}'),
  ('MEAL_DUPLICATE_LISTING', 'Duplicate listing', 'This dish appears more than once at this location. We have hidden the duplicate.', '{meal.hidden}'),
  ('MEAL_CUSTOMER_COMPLAINTS', 'Repeated customer complaints', 'We have received repeated customer complaints about this dish and have paused it while we look into them.', '{meal.suspended,menu_item.suspended}'),
  ('MEAL_PROHIBITED_ITEM', 'Prohibited food or product', 'This item cannot be sold on DailyBread under our marketplace policies.', '{meal.hidden,meal.suspended,menu_item.suspended,menu_item.banned}')
ON CONFLICT DO NOTHING;
