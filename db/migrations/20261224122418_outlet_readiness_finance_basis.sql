-- Fails, and changes nothing, while a policy in force has "finance" REQUIRED: it
-- names no law, and none is made up for it here. What to do first: the preflight
-- in docs/merchant/PLAN.md, Part 4, Deployment.
-- Modify "OutletReadinessPolicy" table
ALTER TABLE "OutletReadinessPolicy" ADD CONSTRAINT "OutletReadinessPolicy_finance_basis_check" CHECK (
CASE
    WHEN (NOT (finance IS DISTINCT FROM 'REQUIRED'::text)) THEN (("endedAt" IS NOT NULL) OR (("financeLegalBasis" IS NOT NULL) AND (char_length(btrim("financeLegalBasis")) >= 10)))
    ELSE ("financeLegalBasis" IS NULL)
END), ADD COLUMN "financeLegalBasis" text NULL;
