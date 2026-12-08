-- Modify "oauth_connections" table
ALTER TABLE "oauth_connections" DROP CONSTRAINT "oauth_connections_pkey", ADD COLUMN "account" text NOT NULL DEFAULT 'default', ADD PRIMARY KEY ("provider", "account");
-- Modify "oauth_pkce_states" table
ALTER TABLE "oauth_pkce_states" ADD COLUMN "account" text NOT NULL DEFAULT 'default';
