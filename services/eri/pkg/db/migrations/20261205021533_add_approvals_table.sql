-- Create "approvals" table
CREATE TABLE "approvals" (
  "id" text NOT NULL,
  "agent" text NOT NULL DEFAULT 'aerial',
  "channel_id" text NOT NULL,
  "message_id" text NOT NULL DEFAULT '',
  "title" text NOT NULL,
  "summary" text NOT NULL DEFAULT '',
  "options_json" jsonb NOT NULL,
  "status" text NOT NULL DEFAULT 'pending',
  "generation" integer NOT NULL DEFAULT 1,
  "ttl_seconds" integer NOT NULL DEFAULT 0,
  "expires_at" timestamptz NULL,
  "chosen_option_id" text NOT NULL DEFAULT '',
  "chosen_label" text NOT NULL DEFAULT '',
  "decided_by" text NOT NULL DEFAULT '',
  "decided_at" timestamptz NULL,
  "results_json" jsonb NULL,
  "error_message" text NOT NULL DEFAULT '',
  "turn_id" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updated_at" timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("id")
);
-- Create index "idx_approvals_agent_channel_created_at" to table: "approvals"
CREATE INDEX "idx_approvals_agent_channel_created_at" ON "approvals" ("agent", "channel_id", "created_at" DESC);
-- Create index "idx_approvals_agent_status_created_at" to table: "approvals"
CREATE INDEX "idx_approvals_agent_status_created_at" ON "approvals" ("agent", "status", "created_at" DESC);
