-- Modify "vanadis_builds" table
ALTER TABLE "vanadis_builds" ADD COLUMN "prep_steps" jsonb NOT NULL DEFAULT '[]';
