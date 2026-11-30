-- Modify "vanadis_builds" table
ALTER TABLE "vanadis_builds" DROP COLUMN "sink_requested_seq";
-- Modify "vanadis_chunks" table
ALTER TABLE "vanadis_chunks" DROP COLUMN "active_step";
