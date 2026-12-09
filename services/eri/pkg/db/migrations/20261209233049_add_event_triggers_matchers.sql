-- Modify "event_triggers" table
ALTER TABLE "event_triggers" ADD COLUMN "matchers" jsonb NOT NULL DEFAULT '[]';
-- Create index "idx_event_triggers_matchers" to table: "event_triggers"
CREATE INDEX "idx_event_triggers_matchers" ON "event_triggers" USING GIN ("matchers" jsonb_path_ops);
