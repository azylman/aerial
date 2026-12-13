---
name: rrsi
description: >-
  Use when running RRSI (Recursive Self-Improvement) skill evolution sweeps, benchmarking or iterating on agent skills across engines, launching multi-round rrsi-evaluator matrices, resuming a failed evolution round, promoting a Pareto frontier skill candidate, or authoring, reviewing, auditing, and refactoring RRSI benchmark specs (requirements.md), chaos graders, or rrsi.json domain definitions.
---

# RRSI Skill Evolution Loop (`rrsi` + Vanadis Action Builds)

This skill defines the standard operating procedure for running multi-round agent skill evolution sweeps using `/usr/local/bin/rrsi` and `rrsi-evaluator`, orchestrated as chained `vanadis` action builds.

> **Prerequisite**: `rrsi-evaluator` is an optional addon (`k8s/addons/rrsi-evaluator/`) and is not deployed by the core `k8s/` layer. Before running `rrsi run-round` or `rrsi run-matrix`, verify the cluster's `aerial-config` overlay enables `addon-rrsi-evaluator` (see `rrsi/README.md`).

---

## 1. Vanadis Action-Build Pattern (Default for Multi-Round Sweeps)

Multi-round `rrsi` sweeps **MUST** be dispatched as a chained `vanadis` MCP `create_build` using `mode: "action"`, `effort: "low"`, and sequential `depends_on` edges (`round-1` -> `round-2` -> ... -> `round-N`).

Why:
- Each round executes in its own Vanadis chunk turn with a fresh turn budget (`turn_timeout_minutes`, default 120), so no single Discord turn has to hold a whole sweep.
- The primary Discord thread stays unblocked while rounds progress sequentially and report status on the Vanadis build card.
- Failed rounds can be repaired and retried in place without re-running completed rounds.

Inline execution in a Discord turn is only acceptable for quick read-only inspection (`rrsi frontier`, `rrsi summarize`) or at most a single round when explicitly requested.

### Chained `create_build` Chunk Template

```json
{
  "title": "Evolve <skill-name> skill (rounds 1-3)",
  "tier": 1,
  "objective": "Run 3 sequential rrsi rounds for <skill-name> against fixed baseline artifacts and update the Pareto frontier ledger.",
  "chunks": [
    {
      "id": "round-1",
      "title": "Run rrsi round 1",
      "mode": "action",
      "effort": "low",
      "depends_on": [],
      "acceptance_criteria": [
        "rrsi run-round exits 0 and writes /data/eval-artifacts/<suite>-r1-result.json",
        "rrsi frontier -ledger /data/eval-artifacts/<suite>-evolve-ledger.jsonl succeeds and reflects round 1"
      ],
      "instructions": "First shallow-clone the domains repo locally for critic_denylist reads from rrsi.json (rm -rf /tmp/rrsi-domains && git clone --depth 1 http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/<owner>/aerial-rrsi-domains.git /tmp/rrsi-domains). Then run round 1 with /usr/local/bin/rrsi run-round (-evaluator-url http://rrsi-evaluator.aerial.svc.cluster.local:8080 -artifacts-dir /data/eval-artifacts -baseline-dir /data/eval-artifacts/<suite>-baseline -ledger /data/eval-artifacts/<suite>-evolve-ledger.jsonl -domain <skill>/<domain> -domains-dir /tmp/rrsi-domains -skill <skill-name> -run-prefix <suite>-r1 -proposer-cmd \"...\" -cleanup=true -timeout 1800; redirect stdout to /data/eval-artifacts/<suite>-r1-result.json and stderr to /data/eval-artifacts/<suite>-r1.stderr.log), then verify the ledger with /usr/local/bin/rrsi frontier -ledger /data/eval-artifacts/<suite>-evolve-ledger.jsonl and call complete_chunk with a concise summary."
    },
    {
      "id": "round-2",
      "title": "Run rrsi round 2",
      "mode": "action",
      "effort": "low",
      "depends_on": ["round-1"],
      "acceptance_criteria": [
        "rrsi run-round exits 0 and writes /data/eval-artifacts/<suite>-r2-result.json",
        "rrsi frontier -ledger /data/eval-artifacts/<suite>-evolve-ledger.jsonl succeeds and reflects round 2"
      ],
      "instructions": "Ensure /tmp/rrsi-domains is present (rm -rf /tmp/rrsi-domains && git clone --depth 1 http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/<owner>/aerial-rrsi-domains.git /tmp/rrsi-domains), then run round 2 with /usr/local/bin/rrsi run-round using the same -evaluator-url, -artifacts-dir, -baseline-dir, -ledger, -domain, -domains-dir /tmp/rrsi-domains, -skill, -proposer-cmd, -cleanup=true, and -timeout 1800 flags with -run-prefix <suite>-r2 (redirect stdout to /data/eval-artifacts/<suite>-r2-result.json and stderr to /data/eval-artifacts/<suite>-r2.stderr.log), then verify the ledger with /usr/local/bin/rrsi frontier -ledger /data/eval-artifacts/<suite>-evolve-ledger.jsonl and call complete_chunk with a concise summary."
    }
  ]
}
```

---

## 2. Exact `rrsi run-round` Contract

- **Binary**: `/usr/local/bin/rrsi`
- **Evaluator URL (`-evaluator-url`, required)**: `http://rrsi-evaluator.aerial.svc.cluster.local:8080`
- **Artifacts root (`-artifacts-dir`)**: `/data/eval-artifacts`
- **Ledger path (`-ledger`, required)**: `/data/eval-artifacts/<suite>-evolve-ledger.jsonl`
- **Eval domain (`-domain`, required)**: Domain identifier `<skill>/<domain>` (e.g., `system-design-resilience/pulse`) resolved from `aerial-rrsi-domains` (`rrsi.json` defines `spec`, `prompt_file`, `seed_dir`, `verifier`, and `critic_denylist`)
- **Denylist source (`-domains-dir` or `-forbidden-file`, required)**: Local checkout of `aerial-rrsi-domains` (e.g., `-domains-dir /tmp/rrsi-domains`) or an explicit `-forbidden-file <path>`; `rrsi propose` and `rrsi check-diff` fail closed with exit 2 if neither is supplied. Note that `/share/domains` only exists inside spawned trial Jobs (via `git-sync-domains`), not inside `eri-restate` where `/usr/local/bin/rrsi` executes, so shallow-clone `aerial-rrsi-domains` to `/tmp/rrsi-domains` first (this checkout is only for local `critic_denylist` reads from `rrsi.json`).
- **Target skill (`-skill`, required)**: Target skill name under `.agents/skills/discord/<skill>/`
- **Optional matrix selectors**: `-engines <csv>` (comma-separated engine list), `-domains-ref <ref>` (optional git ref for `aerial-rrsi-domains`), and `-runner-image <image>` (operator-authorized OCI image override for the trial runner container; must match `--trial-harness-image`, `--runner-image`, `--runner-image-<engine>`, or `--allowed-runner-images` on `rrsi-evaluator`)

### Dedicated Baseline Symlink Directory

Prefer a dedicated baseline directory (`-baseline-dir /data/eval-artifacts/<suite>-baseline`) containing symlinks to **only** the fixed baseline control and treatment run directories, rather than passing `-baseline-prefix` against `/data/eval-artifacts`. Using `-baseline-prefix` on the shared root directory risks matching subsequent round directories (`<suite>-r1-*`, `<suite>-r2-*`, etc.) as baseline runs.

```bash
mkdir -p /data/eval-artifacts/<suite>-baseline
ln -sfn /data/eval-artifacts/<suite>-base-control-* /data/eval-artifacts/<suite>-baseline/
ln -sfn /data/eval-artifacts/<suite>-base-treatment-* /data/eval-artifacts/<suite>-baseline/
```

### Cluster Egress Git Proxy for `-proposer-cmd`

Always pass `-repo-url http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/<owner>/<repo>.git` and the denylist flags (`-domains-dir /tmp/rrsi-domains -domain <skill>/<domain>`) to `rrsi propose`:

```bash
-proposer-cmd "/usr/local/bin/rrsi propose -engine claude -domains-dir /tmp/rrsi-domains -domain <skill>/<domain> -repo-url http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/<owner>/<repo>.git"
```

**Why this is required**: Child CLI processes (`uid=1000`) have `GITHUB_PAT` scrubbed from their environment. Pushing candidate branches directly to `https://github.com/<owner>/<repo>.git` fails with `git push` exit status 128. Targeting the shared cluster egress Git proxy on `egress-proxy.default.svc.cluster.local:4029` injects ephemeral credentials server-side without exposing tokens to the child process.

### Standard Round Invocation & Verification

```bash
rm -rf /tmp/rrsi-domains && git clone --depth 1 http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/<owner>/aerial-rrsi-domains.git /tmp/rrsi-domains

/usr/local/bin/rrsi run-round \
  -evaluator-url http://rrsi-evaluator.aerial.svc.cluster.local:8080 \
  -artifacts-dir /data/eval-artifacts \
  -baseline-dir /data/eval-artifacts/<suite>-baseline \
  -ledger /data/eval-artifacts/<suite>-evolve-ledger.jsonl \
  -domain <skill>/<domain> -domains-dir /tmp/rrsi-domains \
  -skill <skill-name> \
  -run-prefix <suite>-r1 \
  -proposer-cmd "/usr/local/bin/rrsi propose -engine claude -domains-dir /tmp/rrsi-domains -domain <skill>/<domain> -repo-url http://egress-proxy.default.svc.cluster.local:4029/internal/github-git/<owner>/<repo>.git" \
  -cleanup=true \
  -timeout 1800 \
  > /data/eval-artifacts/<suite>-r1-result.json \
  2> /data/eval-artifacts/<suite>-r1.stderr.log

/usr/local/bin/rrsi frontier -ledger /data/eval-artifacts/<suite>-evolve-ledger.jsonl
```

Always redirect stdout to `/data/eval-artifacts/<run-prefix>-result.json`, stderr to `/data/eval-artifacts/<run-prefix>.stderr.log`, pass `-cleanup=true` and `-timeout 1800`, and verify the updated Pareto frontier immediately afterward with `rrsi frontier -ledger <path>`.

---

## 3. Standalone Multi-Engine Benchmark Matrices (`rrsi run-matrix`)

For standalone multi-engine benchmark or verification runs (without a proposer or evolution ledger), **always** use `/usr/local/bin/rrsi run-matrix`.

**Prohibited in Vanadis action chunks**: Never write hand-rolled `curl` + shell `sleep` polling loops or `kubectl get jobs -w | python3` pipes. Those patterns are fragile and can hang on `SIGPIPE` or watch drops. `rrsi run-matrix` handles parallel `POST /runs` submission, Go-native bounded-backoff polling, `DELETE /runs/{id}` Job cleanup, and optional grade summarization in one process.

### Flag Contract & Standard Invocation

- **Required**: `-domain <skill>/<domain>`
- **Evaluator URL**: `-evaluator-url` (default `http://rrsi-evaluator.aerial.svc.cluster.local:8080`)
- **Matrix & Run Selectors**: `-run-prefix <prefix>` (default `rrsi`), `-engines <csv>` (default `agy,claude,codex,muse`), `-mode <control|treatment>` (default `treatment`), `-model <model>`, `-git-ref <ref>` (default `main`), `-domains-ref <ref>`, `-runner-image <image>`
- **Execution & Output**: `-timeout 1800`, `-max-concurrency 0` (all engines in parallel), `-cleanup=true`, `-artifacts-dir /data/eval-artifacts` (when set, attaches `RunGroupSummary` under `"summary"` alongside `"matrix"`)

```bash
/usr/local/bin/rrsi run-matrix \
  -evaluator-url http://rrsi-evaluator.aerial.svc.cluster.local:8080 \
  -domain <skill>/<domain> \
  -run-prefix <suite>-bench \
  -engines agy,claude,codex,muse \
  -mode treatment \
  -git-ref main \
  -artifacts-dir /data/eval-artifacts \
  -cleanup=true \
  -timeout 1800 \
  > /data/eval-artifacts/<suite>-bench-result.json \
  2> /data/eval-artifacts/<suite>-bench.stderr.log
```

---

## 4. In-Place Recovery for Failed Rounds

When a round fails, do not cancel and restart the entire build. Repair and resume in place while preserving completed rounds:

1. **Inspect the failure**:
   - Call `vanadis` `get_build` and `get_chunk` for the failed chunk to read its `dispatch_id`, current `instructions`, and failure reason.
   - Read `/data/eval-artifacts/<run-prefix>.stderr.log` to identify the root cause (e.g., bad flag, missing baseline symlink, launcher error, or git push auth failure).
2. **Retry the failed chunk in place**:
   - Call `vanadis` `retry_action_chunk` with `expected_dispatch_id` and `expected_instructions` matching the failed chunk.
   - If the command or flags need correction, pass `replacement_instructions` with the fixed command.
3. **Update downstream pending rounds**:
   - If the fix also applies to remaining pending rounds (`round-(N+1)`..`round-K`), call `vanadis` `update_chunk` on each pending chunk before or alongside retrying the failed round so the same bug does not recur downstream.

---

## 5. Clean-Room Eval & Promotion Hygiene

- **Author black-box benchmark specs**: When authoring, reviewing, or refactoring `requirements.md`, chaos graders, or `rrsi.json` domain definitions, follow [`references/spec-authoring.md`](references/spec-authoring.md) so specs never leak failure modes, retry policies, or backing-service hints.
- **4-domain suite minimum**: Require at least 4 domains (3 `id` covering diverse greenfield/brownfield patterns + 1 unseen `ood` holdout) before launching evolution sweeps.
- **Protect unseen holdouts**: Keep unseen holdout specs strictly untouched during all evolution rounds. Never feed holdout tasks or holdout failure logs into the proposer.
- **Do not overfit to harness artifacts**: Never teach a skill to work around chaos-harness timeouts or artificial fault counts when engines are already implementing sane production policies—fix the chaos harness instead.
- **1-pass evolution, multi-pass promotion**: Run 1 pass per candidate during evolution against the fixed baseline to maximize exploration throughput. Once evolution finishes, validate the winning Pareto frontier branch with repeat runs plus the unseen holdout suite before opening a promotion PR to `main`.
