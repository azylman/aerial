-- Modify "vanadis_builds" table
ALTER TABLE "vanadis_builds" ADD COLUMN "original_thread_id" text NOT NULL DEFAULT '';
