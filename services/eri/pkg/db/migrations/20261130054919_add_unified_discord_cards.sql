-- Modify "vanadis_builds" table
ALTER TABLE "vanadis_builds" ADD COLUMN "card_key" text NOT NULL DEFAULT '', ADD COLUMN "sink_requested_seq" bigint NOT NULL DEFAULT 0;
-- Modify "vanadis_chunks" table
ALTER TABLE "vanadis_chunks" ADD COLUMN "active_step" text NOT NULL DEFAULT '';
-- Create "discord_cards" table
CREATE TABLE "discord_cards" (
  "card_key" text NOT NULL,
  "agent" text NOT NULL DEFAULT 'aerial',
  "channel_id" text NOT NULL,
  "message_id" text NOT NULL DEFAULT '',
  "build_id" text NOT NULL DEFAULT '',
  "checklist_json" jsonb NOT NULL DEFAULT '{}',
  "sink_requested_seq" bigint NOT NULL DEFAULT 0,
  "sink_applied_seq" bigint NOT NULL DEFAULT 0,
  "created_at" timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updated_at" timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("card_key")
);
-- Create index "idx_discord_cards_agent_channel" to table: "discord_cards"
CREATE INDEX "idx_discord_cards_agent_channel" ON "discord_cards" ("agent", "channel_id");
-- Create index "idx_discord_cards_build_id" to table: "discord_cards"
CREATE INDEX "idx_discord_cards_build_id" ON "discord_cards" ("build_id") WHERE (build_id <> ''::text);
