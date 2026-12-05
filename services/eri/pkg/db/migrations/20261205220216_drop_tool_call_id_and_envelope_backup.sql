-- Modify "transcript_steps" table
ALTER TABLE "transcript_steps" DROP COLUMN "tool_call_id";

-- Drop the hand-made envelope rollback table. It was never declared in schema.sql, so atlas diff cannot emit this.
-- Pre-drop backup: /mnt/nas/backups/postgres/sweep2-followups/messages_legacy_envelope_backup_20261204.sql
-- atlas:nolint destructive
DROP TABLE IF EXISTS public.messages_legacy_envelope_backup_20261204;
