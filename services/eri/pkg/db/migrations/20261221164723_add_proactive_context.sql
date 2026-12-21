-- Modify "dispatches" table
ALTER TABLE "dispatches" ADD COLUMN "proactive_context" text NOT NULL DEFAULT '';
-- Modify "messages" table
ALTER TABLE "messages" ADD COLUMN "proactive_context" text NOT NULL DEFAULT '';
