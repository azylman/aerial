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
-- Grant least-privilege DML on OAuth tables to egress_proxy when the CNPG role exists
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'egress_proxy') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON oauth_connections, oauth_pkce_states TO egress_proxy;
  END IF;
END
$$;
