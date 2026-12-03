# Declarative Database Schema Migrations Runbook (Ariga Atlas)

All database schema modifications across `aerial` and `aerial-sidecars` use declarative Ariga Atlas migrations executed cluster-wide via a standalone Kubernetes `db-migrate` batch `Job` triggered automatically when migration images update.

## 1. Declarative Schema Definition (`schema.sql`)
- Modify the repository's canonical schema file (`services/eri/pkg/db/schema.sql` for `aerial`, `db/schema.sql` for `aerial-sidecars`).
- Never hand-write migration SQL files or embed imperative DDL (`ALTER TABLE`, `DROP TABLE`, `CREATE INDEX`) in Go/Python/TypeScript application code or startup bootstrap routines. `checkNoImperativeDDL` (`bazel run //scripts/code-health`, also run by `scripts/verify.sh`) only matches `CREATE`/`ALTER`/`DROP TABLE` on non-comment lines of non-test `.go`/`.py`/`.ts` files outside `scripts/`. Index and other DDL passes the check but is still prohibited, so a green run does not prove there is none.

## 2. Generate Versioned Migration Diff (`scripts/atlas-diff.sh`)
- From the scratch workspace root, run:
  ```bash
  ./scripts/atlas-diff.sh <migration_name>
  ```
  (e.g., `./scripts/atlas-diff.sh flatten_messages_schema`).
- The script automatically provisions an ephemeral, airgapped local throwaway PostgreSQL 19 cluster in `/tmp/atlas.XXXXXX` via `initdb`/`pg_ctl`, computes the declarative diff against `migrations/`, writes the new timestamped `.sql` migration file, updates `migrations/atlas.sum`, and deterministically cleans up the directory on exit.
- If a migration requires data backfilling prior to a `NOT NULL` or column drop constraint, edit the generated migration `.sql` file and run `atlas migrate hash --dir "file://services/eri/pkg/db/migrations"` to recompute `atlas.sum`.

## 3. Update Hermetic Test Fixtures & Verify Integrity
- DB tests load the real `schema.sql` through `pkg/pgtest` (one throwaway Postgres per test binary), so no test schema copy exists to keep in sync; do not add SQLite or in-memory fake schemas.
- Run local pre-flight verification and package tests:
  ```bash
  ./scripts/verify.sh --staged
  go test -race ./services/eri/pkg/db/...
  ```
- `./scripts/verify.sh --staged` runs `checkNoImperativeDDL` (through `scripts/code-health`) but does **not** check migration checksums. `atlas-diff.sh` runs `atlas migrate validate` after generating a diff; if you edit a migration `.sql` file afterwards, rerun `atlas migrate hash` (above), then validate it yourself against a throwaway PostgreSQL 19 + pgvector dev database (never production):
  ```bash
  (cd services/eri && atlas migrate validate --env local --var dev_url="$ATLAS_DEV_URL")
  ```
- Commit `schema.sql`, the new migration file, and `migrations/atlas.sum` together.
- Cluster-wide schema rollout executes automatically via the standalone `db-migrate` Kubernetes `Job` (`k8s/core-services.yaml`) whenever `TAG_AERIAL_MIGRATOR` or `TAG_AERIAL_SIDECAR_MIGRATOR` updates.
