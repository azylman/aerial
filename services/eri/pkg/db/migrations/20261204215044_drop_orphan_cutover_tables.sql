-- Drop five orphan tables left behind by one-off cutover and cleanup scripts.
-- None of them exist in schema.sql or in any earlier migration, so Atlas cannot
-- diff them; on a fresh database every statement below is a no-op.
-- Inventory: Sweep 2 dead-code purge (cross-cutting.md, orphan tables), gate
-- gt-orphan-tables-gate re-proved no code references, no DB dependents
-- (FKs, views, triggers, functions) and no reads or writes before this drop.
-- Backup: pg_dump of all five tables taken 2026-12-04 before the drop at
-- /data/scratch/sweep2/backups/orphan-tables-2026-12.sql
-- (sha256 3650d778026596766b4972c2fb41a6da44ab876bd82dc93f152b6624f2d93d2a).
-- atlas:nolint destructive
DROP TABLE IF EXISTS "public"."_cutover_marker";
-- atlas:nolint destructive
DROP TABLE IF EXISTS "public"."backup_clean_trivial_history_builds";
-- atlas:nolint destructive
DROP TABLE IF EXISTS "public"."backup_clean_trivial_history_chunks";
-- atlas:nolint destructive
DROP TABLE IF EXISTS "public"."backup_clean_trivial_history_sessions";
-- atlas:nolint destructive
DROP TABLE IF EXISTS "public"."pr_registry_backfill_dropped";
