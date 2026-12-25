-- Disable pre-existing duplicate active titled schedules, keeping the oldest row.
WITH ranked AS (
    SELECT id,
           ROW_NUMBER() OVER (
               PARTITION BY agent, target_id, cron_expr, timezone, title_prefix
               ORDER BY created_at ASC, id ASC
           ) AS rn
    FROM "cron_schedules"
    WHERE enabled = TRUE AND title_prefix <> ''
)
UPDATE "cron_schedules" cs
SET enabled = FALSE
FROM ranked r
WHERE cs.id = r.id AND r.rn > 1;
-- Disable pre-existing duplicate active untitled schedules, keeping the oldest row.
WITH ranked AS (
    SELECT id,
           ROW_NUMBER() OVER (
               PARTITION BY agent, target_id, cron_expr, timezone, md5(prompt)
               ORDER BY created_at ASC, id ASC
           ) AS rn
    FROM "cron_schedules"
    WHERE enabled = TRUE AND title_prefix = ''
)
UPDATE "cron_schedules" cs
SET enabled = FALSE
FROM ranked r
WHERE cs.id = r.id AND r.rn > 1;
-- Create index "uq_cron_schedules_active_titled" to table: "cron_schedules"
CREATE UNIQUE INDEX "uq_cron_schedules_active_titled" ON "cron_schedules" ("agent", "target_id", "cron_expr", "timezone", "title_prefix") WHERE ((enabled = true) AND (title_prefix <> ''::text));
-- Create index "uq_cron_schedules_active_untitled" to table: "cron_schedules"
CREATE UNIQUE INDEX "uq_cron_schedules_active_untitled" ON "cron_schedules" ("agent", "target_id", "cron_expr", "timezone", (md5("prompt"))) WHERE ((enabled = true) AND (title_prefix = ''::text));
