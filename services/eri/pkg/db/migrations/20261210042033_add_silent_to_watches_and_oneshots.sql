-- Modify "event_triggers" table
ALTER TABLE "event_triggers" ADD COLUMN "silent" boolean NOT NULL DEFAULT false;
-- Modify "one_shot_schedules" table
ALTER TABLE "one_shot_schedules" ADD COLUMN "silent" boolean NOT NULL DEFAULT false;
