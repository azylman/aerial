-- Modify "cron_schedules" table
ALTER TABLE "cron_schedules" ADD COLUMN "silent" boolean NOT NULL DEFAULT false, ADD COLUMN "last_completed_at" timestamptz NULL;
