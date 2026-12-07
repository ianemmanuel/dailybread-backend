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
