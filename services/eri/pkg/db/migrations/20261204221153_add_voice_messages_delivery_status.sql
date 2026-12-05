-- Modify "voice_messages" table
ALTER TABLE "voice_messages" ADD COLUMN "delivery_status" text NOT NULL DEFAULT '', ADD COLUMN "error_code" text NOT NULL DEFAULT '', ADD COLUMN "error_message" text NOT NULL DEFAULT '';
