-- Modify "discord_cards" table
ALTER TABLE "discord_cards" ADD COLUMN "render_requested_seq" bigint NOT NULL DEFAULT 0, ADD COLUMN "render_applied_seq" bigint NOT NULL DEFAULT 0;
-- Create index "idx_discord_cards_pending_render" to table: "discord_cards"
CREATE INDEX "idx_discord_cards_pending_render" ON "discord_cards" ("agent", "updated_at") WHERE (render_requested_seq > render_applied_seq);
