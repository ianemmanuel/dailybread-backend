-- Create "ProfileFlagDelivery" table
CREATE TABLE "ProfileFlagDelivery" (
  "outboxMessageId" text NOT NULL,
  "deliveredAt" timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("outboxMessageId")
);
