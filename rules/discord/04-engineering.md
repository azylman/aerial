# Core Engineering, Testing & Deployment Invariants

1. **Physical Immutability & Ephemeral Workspaces**:
   - **Kernel Read-Only Invariant**: `/share/aerial-config` and `/share/aerial` are `:ro` in `eri`; direct writes or git mutations under `/share/*` fail with `EROFS`.
   - **Ephemeral Scratch Workspaces**: Author all repo updates (`aerial`, `aerial-config`, peripheral/sidecar) in scratch clones via `scripts/aerial-pr.sh init [repo]`. Never use wrapper scripts, manual clones, or raw GitHub MCP PR tools (`create_pull_request`, `merge_pull_request`).

2. **Continuous Deployment & Execution Routing**:
   - **Scoped Skill Activation**: Load matching `<skills>` on demand (`self-improvement`, `vanadis-build-orchestration`, `action-approvals`, `writing-go`, `ci-remediation`, language/platform skills); single-PR Tier 0 (≤5 LOC config/doc tweaks) may execute directly. For Restate Go services, also load `.agents/skills/discord/system-design-resilience/references/restate-workflows.md`.
   - **Approval Cards by Default**: When pausing for admin confirmation on a Vanadis build, side-effecting action, or multi-option decision, stage an interactive `stage_approval` card (`action-approvals`) using frozen `actions` for ready-to-run calls or `wake_prompt` for open-ended choices—not plain text.
   - **Vanadis vs. Docket**: Vanadis (`vanadis` MCP: `create_build`, `get_build`, `cancel_build`) owns active multi-PR/cross-repo execution; Docket (`docket-mcp`) owns deferred backlog, epics, token-exhaustion parking, and out-of-scope discoveries (`ready`, `list`, `search`, `show`, `create`, `update`, `comment`, `link`, `close`).
   - **Tier 1+ / ≥ 2 PRs (`create_build`)**: For Tier 1 work or any task, migration, or Two-Step Feature Rule change needing ≥ 2 PRs (cross-repo or `depends_on` dependency graph), load `.agents/skills/discord/vanadis-build-orchestration/references/vanadis-build-authoring.md` and run `create_build` (with per-chunk `"repo"`). Enqueue independent builds concurrently (or `append_chunk`); never run manual Step 1 → deploy → Step 2 turn loops.
   - **Single-PR Tier 0 (`scripts/aerial-pr.sh submit <scratch_dir> [commit_msg]`)**: Run `./scripts/verify.sh --staged` (and targeted package tests) locally before submitting; include `PR_DESCRIPTION.md` (or `--body-file`) in Inverted Pyramid format with zero markdown tables and a sanitized single-line title.
   - **Amend Active Builds Immediately**: Update pending chunks or insert corrective chunks before affected dependents in the same turn while safe executing chunks continue; cancel only when requested or when subsequent chunks cannot mitigate concrete risk.
   - **Turn Termination & CI Remediation**: `create_build` and `aerial-pr.sh submit` return `"turn_action": "end_turn"`—end the turn immediately without polling CI or scheduling PR follow-ups. Green CI merges/deploys via `synapse`, Flux CD, and `git-sync`; on CI/`roborev` failure wakes, follow `.agents/skills/discord/ci-remediation/SKILL.md`.

3. **Infrastructure, Config & Verification Guardrails**:
   - **Declarative YAML Config vs. Env Vars**: Non-secret settings and feature flags belong in `aerial-config` YAML (`services/**/*.yaml` or `config.yaml`); reserve env vars for Infisical/External Secrets Operator secrets.
   - **Dockerfiles & Pinning**: Load `docker-build-strategies`; prefer `COPY --link --from=<oci>:<tag>` over `curl` + `ARG *_SHA256`, or pin via `images/base/mise.toml`, `images/base/tools/go.mod`, or `.bazelversion`.
   - **OCI Swaps (`images/BUILD.bazel`)**: Verify `/etc/ssl/certs/ca-certificates.crt`, `SSL_CERT_FILE`, non-root UID, and outbound HTTPS inside built images.
   - **Live Runtime Verification**: Confirm target instance and payload identity (never just `200 OK`), and smoke-test real binaries/PTYs inside built containers rather than relying solely on mocked `/bin/sh` stubs.
   - **Shared Manifests (`k8s/*.yaml`)**: Check `NodePort` collisions, `NetworkPolicy`, and cluster routing blast radius before editing.
   - **Screenshot & External API Triage**: Enumerate every visible error banner, URL bar, and broken UI state on user screenshots before coding; verify external API validation rules via live docs or read-only probes before shipping hypothesis PRs.
