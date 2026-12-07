-- Create "oauth_connections" table
CREATE TABLE "oauth_connections" (
  "provider" text NOT NULL,
  "access_token_enc" bytea NOT NULL,
  "refresh_token_enc" bytea NULL,
  "token_type" text NOT NULL DEFAULT 'Bearer',
  "scope" text NOT NULL DEFAULT '',
  "expires_at" timestamptz NULL,
  "status" text NOT NULL DEFAULT 'active',
  "last_error" text NOT NULL DEFAULT '',
  "alerted_at" timestamptz NULL,
  "last_refreshed_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
  "updated_at" timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("provider")
);
-- Create "oauth_pkce_states" table
CREATE TABLE "oauth_pkce_states" (
  "state" text NOT NULL,
  "provider" text NOT NULL,
  "code_verifier_enc" bytea NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "created_at" timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY ("state")
);
-- Create index "idx_oauth_pkce_states_expires_at" to table: "oauth_pkce_states"
CREATE INDEX "idx_oauth_pkce_states_expires_at" ON "oauth_pkce_states" ("expires_at");
-- Ensure egress_proxy role exists before granting DML (idempotent; CNPG DatabaseRole adopts it and adds LOGIN/mTLS)
DO $$
BEGIN
  CREATE ROLE egress_proxy WITH NOLOGIN;
EXCEPTION
  WHEN duplicate_object THEN
    RAISE NOTICE 'role egress_proxy already exists, skipping';
  WHEN insufficient_privilege THEN
    RAISE NOTICE 'insufficient privilege to create role egress_proxy, skipping';
END
$$;

DO $$
BEGIN
  GRANT SELECT, INSERT, UPDATE, DELETE ON public.oauth_connections, public.oauth_pkce_states TO egress_proxy;
EXCEPTION
  WHEN insufficient_privilege THEN
    RAISE NOTICE 'insufficient privilege to grant DML on oauth tables, skipping';
  WHEN undefined_object THEN
    RAISE NOTICE 'egress_proxy role or oauth tables missing, skipping DML grant';
END
$$;
