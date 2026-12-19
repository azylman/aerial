-- Modify "dispatches" table
ALTER TABLE "dispatches" ADD COLUMN "tool_profile" text NOT NULL DEFAULT '';
-- Modify "event_triggers" table
ALTER TABLE "event_triggers" ADD COLUMN "tool_profile" text NOT NULL DEFAULT '';
