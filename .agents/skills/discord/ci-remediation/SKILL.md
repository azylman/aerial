---
name: ci-remediation
description: Event-driven deterministic CI failure remediation, independent RoboRev evaluation, override-roborev technical rebuttals, merge-queue PR prioritization via draft mode, GitHub Actions workflow management (branch protection ruleset migrations, required status check renames, conditional LLM review bypass gates), and post-merge confirmation standards on CI/RoboRev wakes from vanadis-restate.
---

# Event-Driven CI Remediation & RoboRev Disagreement Playbook

When `vanadis-restate` (`PRObject`) dispatches a CI check failure or `roborev` review failure wake, Aerial **must proactively remediate the PR** rather than merely reporting the failure:

## 1. Deterministic CI Check Failures (Tests, Lint, Coverage, Build)
1. Inspect the pre-extracted failure log in the wake prompt (or fetch check details if needed).
2. Initialize a scratch workspace on the PR branch:
   ```bash
   /share/aerial/scripts/aerial-pr.sh init <repo> --branch <branch>
   cd <scratch_dir>
   ```
3. Fix the root cause locally, sync with `origin/main` via `git fetch origin main && git merge origin/main` (resolving any conflicts) so the fix does not land born-dirty behind sibling PRs that merged mid-turn, run `./scripts/verify.sh --staged` and targeted package tests to confirm exit code 0, and submit the updated PR branch via `/share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "fix(scope): summary"` (never run bare `git push`, which lacks ephemeral `GITHUB_PAT` auth headers). Native auto-merge remains armed and will merge once CI turns green.

## 2. Independent RoboRev Evaluation & Disagreement Protocol
Distinguish deterministic CI checks (authoritative) from `roborev` AI reviews (advisory second opinion with read-only repo tools, lacking Discord thread intent, multi-chunk Vanadis build plans, and cross-repo context):
- **Signal Calibration**:
  - *High Trust (Mechanical & Objective)*: Duplicate code blocks, dead code, repo invariant violations (closure fields in table tests, `time.Sleep`, imperative DDL), unquoted shell/JQ vars, unchecked errors, and concrete logic/concurrency bugs. Fix these locally and push.
  - *Verify First (Subjective Design & Unverified Caller Claims)*: Subjective `design` abstractions, multi-chunk Vanadis boundary claims, or unverified caller assumptions. Verify against the codebase before acting.
- **Resolution Paths**:
  - **True Positive**: Fix the defect in a scratch checkout (`aerial-pr.sh init <repo> --branch <branch>`), sync with `origin/main` via `git fetch origin main && git merge origin/main` (resolving any conflicts), run `./scripts/verify.sh --staged`, and update the PR via `/share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "fix(scope): summary"`.
  - **Context Gap**: Add a concise inline code comment explaining the non-obvious cross-file invariant and submit via `aerial-pr.sh submit <scratch_dir> "docs(scope): clarify invariant"`. Update `.roborev.toml` (`review_guidelines`) only if the gap reflects a general, repo-wide architectural pattern (never narrow one-off exceptions).
  - **False Positive / Architectural Disagreement**: Reject the suggestion and record a commit-SHA-bound technical rebuttal to pass the gate and clear the PR failure banner (the runner automatically syncs `override-roborev` rebuttals into native `roborev` review responses and closes the review so `<prior-range-reviews>` carries the rebuttal forward on subsequent commits without needing to duplicate it in `PR_DESCRIPTION.md`):
    ```bash
    /share/aerial/scripts/aerial-pr.sh --repo <repo> override-roborev <pr_num> '<technical_rebuttal>'
    ```

## 3. Post-Merge Confirmation Standard
- On PR merge and deployment confirmation, deliver responses in plain prose strictly capped at **two sentences max** (no markdown bullet lists, tables, or forward-looking checklists for nominal states; lift the cap only for unrecoverable failures requiring diagnostic logs).

## 4. Prioritizing a PR or Build in the Merge Queue (Draft-Skipping)
`vanadis-restate` (`RepoHandlers.HandleAutoUpdate` / `autoUpdateEligible` in `services/vanadis-restate/internal/prstate/handlers_repo.go`) skips any PR with `draft: true` when auto-updating branches and ordering the merge queue.

### Rules & Pitfalls
- **Keep the entire prioritized build ready**: When fast-tracking a multi-chunk Vanadis build, treat **all** open PRs belonging to that `build_id` as target PRs—never draft sibling PRs of the same build while runners are available. Draft only PRs outside the prioritized build.
- **Drafting does not stop GitHub Actions CI**: Converting a PR to draft stops `vanadis-restate` from auto-updating or merging it, not GitHub Actions from running already-triggered workflows. Cancel non-completed `pull_request` workflow runs on non-target PRs so self-hosted CI runners stay dedicated to the target PR(s).
- **Track only PRs you convert**: Filter `draft == false` before converting and record the exact PR numbers / `node_id`s you drafted (e.g. in your heartbeat prompt or notes) so pre-existing WIP drafts are never accidentally marked ready later. Always inspect `.errors` on GraphQL responses (mutations can fail with HTTP 200).

### Procedure
1. **Use the authenticated egress proxy** (do not rely on `gh` CLI or host `GITHUB_PAT` env vars):
   ```bash
   GITHUB_API="${GITHUB_API_URL:-${AERIAL_EGRESS_PROXY_URL:-http://egress-proxy.default.svc.cluster.local:4029}/internal/github-api}"
   ```
2. **List open non-draft PRs** (`per_page=100` to avoid truncation) and save the non-target PR numbers, `node_id`s, `head.sha`s, and prior `auto_merge` state (`auto_merge.merge_method` when non-null):
   ```bash
   curl -sS -H "Accept: application/vnd.github.v3+json" \
     "$GITHUB_API/repos/<owner>/<repo>/pulls?state=open&per_page=100" \
     | jq '[.[] | select(.draft == false) | {number, node_id, head_sha: .head.sha, auto_merge_method: (.auto_merge.merge_method // null), title}]'
   ```
3. **Convert each saved non-target PR to draft** via GraphQL `convertPullRequestToDraft` (REST `PATCH /pulls/<n>` cannot convert an open PR to draft) and verify both no `.errors` and `isDraft == true`:
   ```bash
   payload=$(jq -n --arg id "$NODE_ID" \
     '{"query":"mutation($id: ID!) { convertPullRequestToDraft(input: {pullRequestId: $id}) { pullRequest { number isDraft } } }","variables":{"id":$id}}')
   curl -fsS -H "Content-Type: application/json" -X POST "$GITHUB_API/graphql" -d "$payload" \
     | jq -e '(.errors // []) == [] and .data.convertPullRequestToDraft.pullRequest.isDraft == true'
   ```
4. **Cancel competing CI runs on non-target PRs** so they release self-hosted runners immediately. Query `event=pull_request` runs by active status (`queued` and `in_progress`, `per_page=100`, paginating if `total_count > 100`), match runs to saved non-target PRs by `head_sha` (never cancel an unmatched run, and do not rely solely on `.pull_requests` which can be empty on fork PRs), and record the cancelled run IDs alongside each PR's `head_sha` for restoration:
   ```bash
   for st in queued in_progress; do
     curl -sS -H "Accept: application/vnd.github.v3+json" \
       "$GITHUB_API/repos/<owner>/<repo>/actions/runs?event=pull_request&status=${st}&per_page=100" \
       | jq -r '.workflow_runs[] | "\(.id) \(.head_sha)"'
   done
   # For each run ID whose head_sha matches a saved non-target PR (save $RUN_ID + $HEAD_SHA):
   curl -sS -X POST -H "Accept: application/vnd.github.v3+json" \
     "$GITHUB_API/repos/<owner>/<repo>/actions/runs/$RUN_ID/cancel"
   ```
5. **Nudge a target PR's branch update** if it is behind `main` without an active CI run:
   ```bash
   curl -sS -X PUT -H "Accept: application/vnd.github.v3+json" \
     "$GITHUB_API/repos/<owner>/<repo>/pulls/$TARGET_PR/update-branch"
   ```
6. **Restore only the saved PRs you drafted** once the prioritized PR(s) land:
   - Mark each saved PR ready for review via `markPullRequestReadyForReview` and check `.errors`.
   - Converting a PR to draft disables GitHub auto-merge, and `ready_for_review` does not re-enable it automatically. For every restored PR that had a non-null `auto_merge_method` before drafting, re-enable auto-merge via GraphQL `enablePullRequestAutoMerge` with that saved merge method (uppercased, e.g. `SQUASH`) and check `.errors`:
     ```bash
     payload=$(jq -n --arg id "$NODE_ID" \
       '{"query":"mutation($id: ID!) { markPullRequestReadyForReview(input: {pullRequestId: $id}) { pullRequest { number isDraft } } }","variables":{"id":$id}}')
     curl -fsS -H "Content-Type: application/json" -X POST "$GITHUB_API/graphql" -d "$payload" \
       | jq -e '(.errors // []) == [] and .data.markPullRequestReadyForReview.pullRequest.isDraft == false'

     # Only if the PR had auto_merge enabled before drafting:
     payload=$(jq -n --arg id "$NODE_ID" --arg method "$AUTO_MERGE_METHOD" \
       '{"query":"mutation($id: ID!, $method: PullRequestMergeMethod!) { enablePullRequestAutoMerge(input: {pullRequestId: $id, mergeMethod: $method}) { pullRequest { number autoMergeRequest { mergeMethod } } } }","variables":{"id":$id,"method":$method}}')
     curl -fsS -H "Content-Type: application/json" -X POST "$GITHUB_API/graphql" -d "$payload" \
       | jq -e '(.errors // []) == [] and (.data.enablePullRequestAutoMerge.pullRequest.autoMergeRequest != null)'
     ```
   - In repositories whose `pull_request` workflow omits `ready_for_review`, marking a PR ready does not trigger a new CI run, and cancelled runs leave `CI Gate` failed. Rerun each saved cancelled run whose `head_sha` is still the PR's current head SHA (cancellation-induced failures on these PRs are expected and need no code remediation):
     ```bash
     curl -sS -X POST -H "Accept: application/vnd.github.v3+json" \
       "$GITHUB_API/repos/<owner>/<repo>/actions/runs/$RUN_ID/rerun-failed-jobs"
     ```
7. **Fast-track progress heartbeat (active blocker resolution)**: When fast-tracking a PR or multi-chunk Vanadis build, register a short persistent `haro` `schedule_recurring` with `silent: true` (e.g. `*/2 * * * *`) that actively checks progress and resolves blockers on every tick rather than passively waiting:
   - **Inspect live PR and build state**: Query `GET $GITHUB_API/repos/<owner>/<repo>/pulls/$TARGET_PR` (and GraphQL `mergeStateStatus`, `autoMergeRequest`, `statusCheckRollup`) plus `vanadis` `get_build(build_id)` when tracking a build. Never treat "still open" as nominal without checking why it has not merged.
   - **Actively resolve blockers**:
     - **Stalled auto-merge**: If `mergeStateStatus == CLEAN` with `autoMergeRequest != null` and all required checks green across consecutive ticks, squash-merge directly (`PUT $GITHUB_API/repos/<owner>/<repo>/pulls/$TARGET_PR/merge` pinned to `head.sha`) or escalate if the merge fails.
     - **Behind `main`**: If behind with no active CI run, nudge `PUT .../pulls/$TARGET_PR/update-branch`.
     - **Conflicts, CI, or RoboRev failures**: Proactively rebase or remediate per Sections 1–2 instead of waiting for a separate wake.
     - **Hung or missing checks / failed build**: Inspect stuck workflow runs or failed chunks and rerun or fix what is recoverable. For any blocker on a single target PR or a build that cannot be remediated automatically (including a build paused in `failed`, a hung/missing check after rerun, or stalled progress), escalate once to the user without repeating the same alert on subsequent ticks, and wait for direction rather than auto-restoring drafted PRs or cancelling the heartbeat on a timer.
   - **Keep the lane clear**: Keep every open PR in the prioritized `build_id` ready; convert newly opened outside PRs to draft (appending their PR numbers, `node_id`s, `auto_merge` state, and cancelled run IDs to the restoration list) and cancel competing `pull_request` runs.
   - **Restore and clean up**: Never put a wall-clock timer or expiration cutoff on a fast-track heartbeat—it ends only when the build reaches `completed` or `cancelled` (or when a single target PR is merged or closed without merging). At that point, restore every PR converted to draft (including any drafted mid-flight), re-enable saved auto-merge, rerun saved cancelled runs, and call `cancel_schedule`.

## 5. GitHub Actions Workflow Management & Ruleset Migrations

Operational guidelines for triaging missing PR workflow runs, migrating required status checks under branch protection rulesets, and optimizing non-deterministic review gates.

### Triaging Missing Workflow Triggers on Pull Requests
1. **Inspect PR Mergeability**: Query the pull request status via the GitHub API (`$GITHUB_API/repos/<owner>/<repo>/pulls/<pr>`) and inspect `mergeable` and `mergeable_state`.
2. **Check for Dirty Merge State**: Confirm whether `mergeable_state` is `dirty` (indicating merge conflicts with the base branch). GitHub suppresses `pull_request` workflow triggers when conflicts prevent constructing the ephemeral merge commit (`refs/pull/<pr>/merge`)—never wait for CI webhooks on a `dirty` PR.
3. **Resolve Conflicts and Push**: Rebase or merge the latest base branch into the head branch, resolve conflicts, and submit the updated branch to trigger workflow evaluations.

### Renaming Required Status Checks (Branch Protection Rulesets)
Never rename a required status check while the legacy name is strictly enforced in branch protection rulesets—leaving the legacy name required stalls PR auto-merge indefinitely waiting for the retired check.
1. **Uncheck Legacy Rule**: Remove or uncheck the legacy required status check name from the repository branch protection ruleset before running or merging the rename PR.
2. **Maintain Baseline Verification**: Keep temporary non-renamed status checks active during the transition so code validation remains enforced.
3. **Merge Workflow PR**: Merge the pull request introducing the newly named status check into the default branch.
4. **Enforce New Check**: Update the branch protection ruleset to require the newly introduced status check name.

### Conditional LLM Review Bypass Gates on Main Syncs
When configuring GitHub Actions workflows to skip non-deterministic review steps (such as LLM reviews) on pure `main` branch sync merges, never bypass deterministic verification gates (linting, typechecking, or unit tests):
1. **Compute Target Patch Hash**:
   ```bash
   git diff origin/main...${HEAD_SHA} | git patch-id --stable
   ```
2. **Verify Ancestry** (confirm the commit merges `main` into the branch):
   ```bash
   git merge-base --is-ancestor ${HEAD_SHA}^2 origin/main
   ```
3. **Compute Pre-Sync Patch Hash**:
   ```bash
   git diff ${HEAD_SHA}^2...${HEAD_SHA}^1 | git patch-id --stable
   ```
4. **Evaluate and Exit**: If the pre-sync and post-sync patch IDs match and the predecessor commit (`${HEAD_SHA}^1`) already has a successful check-run conclusion on GitHub, exit `0` early to skip re-running the review.
