-- Modify "entities" table
ALTER TABLE "entities" ADD COLUMN "closeness_score" double precision NOT NULL DEFAULT 0.0, ADD COLUMN "last_mentioned_at" timestamptz NOT NULL DEFAULT now();
-- Create index "idx_entities_closeness" to table: "entities"
CREATE INDEX "idx_entities_closeness" ON "entities" ("closeness_score" DESC, "last_mentioned_at" DESC);
-- Create index "idx_transcript_steps_agent_created_at" to table: "transcript_steps"
CREATE INDEX "idx_transcript_steps_agent_created_at" ON "transcript_steps" ("agent", "created_at" DESC);
-- Create "alignment_repairs" table
CREATE TABLE "alignment_repairs" (
  "id" bigserial NOT NULL,
  "agent" text NOT NULL DEFAULT 'aerial',
  "summary" text NOT NULL,
  "source_thread_id" text NOT NULL DEFAULT '',
  "status" text NOT NULL DEFAULT 'open',
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "resolved_at" timestamptz NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "alignment_repairs_status_check" CHECK (status = ANY (ARRAY['open'::text, 'resolved'::text]))
);
-- Create index "idx_alignment_repairs_agent_status_created_at" to table: "alignment_repairs"
CREATE INDEX "idx_alignment_repairs_agent_status_created_at" ON "alignment_repairs" ("agent", "status", "created_at" DESC);
-- Create "alignment_synthesis" table
CREATE TABLE "alignment_synthesis" (
  "agent" text NOT NULL,
  "synthesis_text" text NOT NULL DEFAULT '',
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("agent")
);
-- Create "curated_ideas" table
CREATE TABLE "curated_ideas" (
  "id" bigserial NOT NULL,
  "agent" text NOT NULL DEFAULT 'aerial',
  "title" text NOT NULL,
  "summary" text NOT NULL,
  "rationale" text NOT NULL DEFAULT '',
  "feasibility_score" double precision NOT NULL DEFAULT 0,
  "fit_score" double precision NOT NULL DEFAULT 0,
  "novelty_score" double precision NOT NULL DEFAULT 0,
  "status" text NOT NULL DEFAULT 'active',
  "dedup_hash" text NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id"),
  CONSTRAINT "curated_ideas_status_check" CHECK (status = ANY (ARRAY['active'::text, 'accepted'::text, 'dismissed'::text, 'expired'::text]))
);
-- Create index "idx_curated_ideas_agent_dedup_hash" to table: "curated_ideas"
CREATE UNIQUE INDEX "idx_curated_ideas_agent_dedup_hash" ON "curated_ideas" ("agent", "dedup_hash");
-- Create index "idx_curated_ideas_agent_status_expires_at" to table: "curated_ideas"
CREATE INDEX "idx_curated_ideas_agent_status_expires_at" ON "curated_ideas" ("agent", "status", "expires_at");
-- Create "skill_calibration_records" table
CREATE TABLE "skill_calibration_records" (
  "id" bigserial NOT NULL,
  "agent" text NOT NULL DEFAULT 'aerial',
  "skill_name" text NOT NULL,
  "pr_number" integer NOT NULL DEFAULT 0,
  "action" text NOT NULL,
  "status" text NOT NULL DEFAULT 'monitoring',
  "activation_count" integer NOT NULL DEFAULT 0,
  "friction_count" integer NOT NULL DEFAULT 0,
  "audit_pr_number" integer NOT NULL DEFAULT 0,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "audited_at" timestamptz NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "skill_calibration_records_status_check" CHECK (status = ANY (ARRAY['monitoring'::text, 'healthy'::text, 'retired'::text]))
);
-- Create index "idx_skill_calibration_records_agent_status_created_at" to table: "skill_calibration_records"
CREATE INDEX "idx_skill_calibration_records_agent_status_created_at" ON "skill_calibration_records" ("agent", "status", "created_at");
