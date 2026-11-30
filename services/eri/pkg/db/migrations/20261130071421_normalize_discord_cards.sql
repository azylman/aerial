-- Modify "discord_cards" table
ALTER TABLE "discord_cards" DROP COLUMN "build_id", DROP COLUMN "checklist_json", ADD COLUMN "header" text NOT NULL DEFAULT '', ADD COLUMN "banner" text NOT NULL DEFAULT '', ADD COLUMN "summary" text NOT NULL DEFAULT '', ADD COLUMN "accent_color" integer NOT NULL DEFAULT 0, ADD COLUMN "started_at" timestamptz NULL, ADD COLUMN "completed_at" timestamptz NULL;
-- Create "discord_card_steps" table
CREATE TABLE "discord_card_steps" (
  "card_key" text NOT NULL,
  "step_key" text NOT NULL,
  "position" integer NOT NULL DEFAULT 0,
  "stage" text NOT NULL DEFAULT 'pending',
  "badge" text NOT NULL DEFAULT '',
  "tag" text NOT NULL DEFAULT '',
  "label" text NOT NULL DEFAULT '',
  "prose_line" text NOT NULL DEFAULT '',
  "tool_line" text NOT NULL DEFAULT '',
  "link_label" text NOT NULL DEFAULT '',
  "link_url" text NOT NULL DEFAULT '',
  "started_at" timestamptz NULL,
  "completed_at" timestamptz NULL,
  "updated_at" timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("card_key", "step_key"),
  CONSTRAINT "discord_card_steps_card_key_fkey" FOREIGN KEY ("card_key") REFERENCES "discord_cards" ("card_key") ON UPDATE NO ACTION ON DELETE CASCADE
);
-- Create index "idx_discord_card_steps_card_pos" to table: "discord_card_steps"
CREATE INDEX "idx_discord_card_steps_card_pos" ON "discord_card_steps" ("card_key", "position", "step_key");
