-- Modify "discord_cards" table
ALTER TABLE "discord_cards" DROP COLUMN "summary";
-- Drop index "idx_schedule_runs_schedule_id" from table: "schedule_runs"
DROP INDEX "idx_schedule_runs_schedule_id";
-- Modify "schedule_runs" table
ALTER TABLE "schedule_runs" DROP COLUMN "model";
