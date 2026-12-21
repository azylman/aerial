-- Modify "dispatches" table
ALTER TABLE "dispatches" ADD COLUMN "prompt_context" text NOT NULL DEFAULT '';
-- Modify "messages" table
ALTER TABLE "messages" ADD COLUMN "prompt_context" text NOT NULL DEFAULT '';
