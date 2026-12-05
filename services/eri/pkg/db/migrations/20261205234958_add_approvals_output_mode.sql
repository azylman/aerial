-- Modify "approvals" table
ALTER TABLE "approvals" ADD COLUMN "output_mode" text NOT NULL DEFAULT 'none';
