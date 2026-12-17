-- Modify "cron_schedules" table
ALTER TABLE "cron_schedules" ADD COLUMN "watch_state" jsonb NULL, ADD COLUMN "consecutive_failures" integer NOT NULL DEFAULT 0, ADD COLUMN "max_consecutive_failures" integer NOT NULL DEFAULT 3;
-- Modify "event_triggers" table
ALTER TABLE "event_triggers" ADD COLUMN "watch_state" jsonb NULL;
-- Create "entities" table
CREATE TABLE "entities" (
  "id" bigserial NOT NULL,
  "canonical_name" text NOT NULL,
  "kind" text NOT NULL DEFAULT 'person',
  "summary" text NOT NULL DEFAULT '',
  "source_agent" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id")
);
-- Create index "idx_entities_canonical_name_lower" to table: "entities"
CREATE UNIQUE INDEX "idx_entities_canonical_name_lower" ON "entities" ((lower(canonical_name)));
-- Create "proactive_preferences" table
CREATE TABLE "proactive_preferences" (
  "id" bigserial NOT NULL,
  "agent" text NOT NULL DEFAULT 'aerial',
  "scope" text NOT NULL DEFAULT 'global',
  "rule_text" text NOT NULL,
  "source" text NOT NULL DEFAULT 'user_explicit',
  "active" boolean NOT NULL DEFAULT true,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id"),
  CONSTRAINT "proactive_preferences_source_check" CHECK (source = ANY (ARRAY['user_explicit'::text, 'dream_inferred'::text]))
);
-- Create index "idx_proactive_preferences_agent_active_scope" to table: "proactive_preferences"
CREATE INDEX "idx_proactive_preferences_agent_active_scope" ON "proactive_preferences" ("agent", "active", "scope");
-- Create "entity_aliases" table
CREATE TABLE "entity_aliases" (
  "id" bigserial NOT NULL,
  "entity_id" bigint NOT NULL,
  "alias" text NOT NULL,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id"),
  CONSTRAINT "entity_aliases_entity_id_fkey" FOREIGN KEY ("entity_id") REFERENCES "entities" ("id") ON UPDATE NO ACTION ON DELETE CASCADE
);
-- Create index "idx_entity_aliases_alias_lower" to table: "entity_aliases"
CREATE UNIQUE INDEX "idx_entity_aliases_alias_lower" ON "entity_aliases" ((lower(alias)));
-- Create index "idx_entity_aliases_entity_id" to table: "entity_aliases"
CREATE INDEX "idx_entity_aliases_entity_id" ON "entity_aliases" ("entity_id");
-- Create "entity_edges" table
CREATE TABLE "entity_edges" (
  "id" bigserial NOT NULL,
  "source_entity_id" bigint NOT NULL,
  "target_entity_id" bigint NOT NULL,
  "relation" text NOT NULL,
  "notes" text NOT NULL DEFAULT '',
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id"),
  CONSTRAINT "entity_edges_source_entity_id_fkey" FOREIGN KEY ("source_entity_id") REFERENCES "entities" ("id") ON UPDATE NO ACTION ON DELETE CASCADE,
  CONSTRAINT "entity_edges_target_entity_id_fkey" FOREIGN KEY ("target_entity_id") REFERENCES "entities" ("id") ON UPDATE NO ACTION ON DELETE CASCADE
);
-- Create index "idx_entity_edges_unique" to table: "entity_edges"
CREATE UNIQUE INDEX "idx_entity_edges_unique" ON "entity_edges" ("source_entity_id", "target_entity_id", (lower(relation)));
-- Modify "facts" table
ALTER TABLE "facts" ADD COLUMN "source_thread_id" text NOT NULL DEFAULT '', ADD COLUMN "superseded_from_id" bigint NULL, ADD CONSTRAINT "facts_superseded_from_id_fkey" FOREIGN KEY ("superseded_from_id") REFERENCES "facts" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- Create "entity_facts" table
CREATE TABLE "entity_facts" (
  "id" bigserial NOT NULL,
  "entity_id" bigint NOT NULL,
  "fact_id" bigint NULL,
  "fact_text" text NOT NULL,
  "source_thread_id" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id"),
  CONSTRAINT "entity_facts_entity_id_fkey" FOREIGN KEY ("entity_id") REFERENCES "entities" ("id") ON UPDATE NO ACTION ON DELETE CASCADE,
  CONSTRAINT "entity_facts_fact_id_fkey" FOREIGN KEY ("fact_id") REFERENCES "facts" ("id") ON UPDATE NO ACTION ON DELETE SET NULL
);
-- Create index "idx_entity_facts_entity_id" to table: "entity_facts"
CREATE INDEX "idx_entity_facts_entity_id" ON "entity_facts" ("entity_id");
