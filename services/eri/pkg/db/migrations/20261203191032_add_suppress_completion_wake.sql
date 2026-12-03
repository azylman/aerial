-- Modify "vanadis_builds" table
ALTER TABLE "vanadis_builds" ADD COLUMN "suppress_completion_wake" boolean NOT NULL DEFAULT false;
