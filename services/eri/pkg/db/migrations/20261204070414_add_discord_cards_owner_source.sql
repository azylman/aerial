-- Modify "discord_cards" table
ALTER TABLE "discord_cards" ADD COLUMN "owner_source" text NOT NULL DEFAULT '';
