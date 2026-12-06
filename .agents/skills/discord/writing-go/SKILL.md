---
name: writing-go
description: TRIGGER — read FIRST when building, implementing, authoring, refactoring, hardening, fixing, reviewing, or testing any Go (.go) service, HTTP API, CLI, library, module (go.mod), PostgreSQL/pgx backend, schema.sql, or Go test suite — load this skill before writing or editing any .go file even if you have already started exploring the workspace.
---

# Writing Go: Service Architecture, Hermetic Testing & Durable Execution

Load this skill alongside the pinned community Go skills (`golang-code-style`, `golang-safety`, `golang-security`, `golang-concurrency`, `golang-context`, `golang-database`, `golang-error-handling`, `golang-testing`, `golang-troubleshooting`, `golang-modernize`, `golang-performance`, `golang-structs-interfaces`) whenever authoring, reviewing, refactoring, or testing Go (`.go`) code in any repository. For declarative PostgreSQL `schema.sql` / Ariga Atlas migrations, read [`references/atlas-migrations.md`](references/atlas-migrations.md).

## Non-Negotiable Checklist

- **Canonical L0 -> L3 layout (greenfield AND brownfield refactors)**: Root `package main` has `<= 3` `.go` files (`main.go`, `main_test.go`, `goleak_test.go`) for bootstrap/wiring only; move all domain, config, store, client, service, and HTTP handler code into `internal/{model,config,store,clients,service,ticker,server,router}` with strictly downward imports (never sideways) and delete legacy grab-bag files (`helpers.go`, `utils.go`, `common.go`, `types.go`).
- **`testify` mandatory**: Use `github.com/stretchr/testify/require` and `assert` across all `*_test.go` files — zero raw `t.Fatal`/`t.Fatalf`/`t.Error`/`t.Errorf` calls.
- **`samber/oops` mandatory**: Every production package declares `const errDomain = "<svc>.<pkg>"` and wraps/creates errors via `oops.In(errDomain)` — zero `fmt.Errorf` and zero in-function `errors.New` in non-test `.go` files (package-level `var ErrX = errors.New(...)` sentinels stay stdlib).
- **Declarative `schema.sql` only**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL strings in non-test `.go` files (use `//go:embed schema.sql` in `main.go` if standalone self-initialization is needed).
- **Hermetic parallel tests**: Use `pkg/pgtest` (`pgtest.Main` + `pgtest.NewDSN(t)`), `t.Parallel()` in every DB-touching `Test*` function and subtest, zero `time.Sleep`, zero `http.DefaultClient`/`http.Get`/`http.Post`/`http.Client{}` without explicit `Transport`, and zero binary subprocess tests.
- **Homogeneous table tests**: `<= 16` struct fields, zero `func(...)` closure fields, zero mode-discriminator switches.

## Completion Gate (Run Before Reporting Any Go Work Done)

Applies to every new or changed service, including standalone modules. Tests are part of the deliverable even when the request only describes runtime behavior. Work bottom-up (`model`, `config`, `store`, clients, `service`/`ticker`, `server`, `main`): write one package, write its `internal/<pkg>/<pkg>_test.go`, get `go test -cover ./internal/<pkg>` to compile and reach 95%, then start the next. A single root `main_test.go` end-to-end suite earns the `internal/*` packages nothing, and written first it fails with `[setup failed]`; write it last. Get this gate passing before smoke runs and design notes. After the last code edit, run it from the module root; fix what it reports and rerun until it prints `GATE PASS`:

```bash
bash <<'EOF'
target=.  # set to ./services/<svc> (or ./mcp/<srv>) when working in the monorepo
fail=0; log=$(mktemp); prof=$(mktemp)
bad() { echo "GATE FAIL: $1"; fail=1; }
none() { m=$1; shift; out=$("$@"); [ -z "$out" ] || { echo "$out"; bad "$m"; }; }
go vet "$target/..." || bad "go vet failed"
pkgs=$(go list "$target/..." | grep -v '/pkg/pgtest$')
go test -race -count=1 -coverprofile="$prof" $pkgs >"$log" 2>&1 || bad "tests or build"
cat "$log"
none "package below 95%" grep -E 'coverage: ([0-9]|[1-8][0-9]|9[0-4])\.[0-9]%' "$log"
for p in $(awk '/\[no test files\]/{print $2}' "$log"); do
  dir=$(go list -f '{{.Dir}}' "$p")
  grep -qE '^func ' "$dir"/*.go 2>/dev/null && bad "$p has statements but no test files"
done
total=$(go tool cover -func="$prof" | awk 'END{print $3+0}')
awk -v t="$total" 'BEGIN{exit !(t>=95)}' || bad "total ${total}% below 95%"
none "raw t.Fatal/t.Error in tests (use testify)" grep -rnE '\bt\.(Fatal|Fatalf|Error|Errorf)\(' --include='*_test.go' --exclude-dir=.git --exclude-dir=pgtest "$target"
none "fmt.Errorf in production Go (use samber/oops)" grep -rnE '\bfmt\.Errorf\(' --include='*.go' --exclude='*_test.go' --exclude-dir=.git --exclude-dir=pgtest "$target"
if [ "$(go list -f '{{.Name}}' "$target" 2>/dev/null)" = "main" ]; then
  root_go=$(find "$target" -maxdepth 1 -name '*.go' | wc -l)
  [ "$root_go" -le 3 ] || bad "root package main has ${root_go} .go files (max 3: main.go, main_test.go, goleak_test.go)"
  internal_go=$(find "$target/internal" -name '*.go' 2>/dev/null | wc -l)
  [ "$internal_go" -ge 1 ] || bad "no .go files under internal/ (use canonical L0 -> L3 layout)"
fi
none "sleep or shared HTTP client in tests" grep -rnE 'time\.Sleep|http\.DefaultClient|http\.(Get|Head|Post|PostForm)\(|new\(http\.Client\)' --include='*_test.go' --exclude-dir=.git "$target"
none "http.Client without Transport" sh -c 'grep -rlE "http\.Client\{" --include="*_test.go" --exclude-dir=.git "$1" | xargs -r awk '\''/http\.Client\{/{in_c=1;start=FNR;line=$0;has_t=0;d=0} in_c{if(/Transport:/)has_t=1;t=$0;d+=gsub(/\{/,"{",t)-gsub(/\}/,"}",t);if(d<=0){if(!has_t)print FILENAME":"start":"line;in_c=0}}'\''' _ "$target"
none "DDL in Go source" grep -rniE '(create|alter|drop) +(unique +)?(table|index)' --include='*.go' --exclude='*_test.go' --exclude-dir=.git --exclude-dir=pgtest --exclude-dir=scripts "$target"
none "test file without t.Parallel" sh -c 'grep -rlE "^func Test.*[*]testing[.]T[)]" --include="*_test.go" --exclude-dir=.git --exclude-dir=pgtest "$1" | xargs -r grep -L "t[.]Parallel()"' _ "$target"
[ $fail = 0 ] && echo "GATE PASS (total ${total}%)"
# layering: check each internal import against L0 -> L3
go list -f '{{.ImportPath}} -> {{join .Imports " "}}' "$target/..."
EOF
```

- **Pass bar**: `GATE PASS` (total and every package >= 95%) and every import strictly downward. NEVER stop or report work done if any `GATE FAIL` line appears (including coverage slightly below 95%, `0.0%`, `[setup failed]`, or `FAIL`). Fix every failure by adding code or tests—never by only describing the gap—and rerun until the gate prints `GATE PASS`. Report the gate's last line with your result.
- **Where the missing coverage usually is**: `model`/`config` (table tests of every validation branch), `store` (its own `_test.go` with `pgtest`: each method's success, not-found, conflict, and closed-pool error), `service`/`ticker`/`server` (each error return, driven through the consumer interface or a closed store), and `package main` (`run` with a bad env, an unreachable DB, an occupied port, and a clean cancel).
- **Store test starting point** (`internal/store/store_test.go`; adapt names, and use the same `TestMain` in every package that touches the DB):

```go
func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestStore_ClosedPool(t *testing.T) {
	t.Parallel()
	st, err := store.Open(t.Context(), pgtest.NewDSN(t))
	require.NoError(t, err)
	st.Close()
	_, err = st.List(t.Context())
	assert.Error(t, err)
}
```

- **Safe test client**, including in `main_test.go` (a `Timeout` alone is not enough):

```go
client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
t.Cleanup(client.CloseIdleConnections)
```

## Invariants

- **Community Go Skill Overrides & Library Recommendations**:
  - **Testing (`testify` mandatory; supersedes `samber/cc-skills-golang@golang-testing`)**: Condition + `t.Fatal`/`t.Fatalf` becomes `require.<Specific>` and condition + `t.Error`/`t.Errorf` becomes `assert.<Specific>`, using the most specific matcher (`NoError`, `ErrorIs`, `ErrorAs`, `EqualError`, `ErrorContains`, `Equal(t, want, got)`, `Len`, `Contains`, `ElementsMatch`, `JSONEq`, `Eventually`) with the expected value first; never call `require` in a goroutine the test spawned (use `assert` or send the error back). Fixture errors built inside tests may stay stdlib. Banned: `testify/mock` hand-written mocks and call-count assertions (test purity), `testify/suite`, `//go:build integration` tags (DB tests run inline via `pkg/pgtest`), and `gotests` (not installed). `scripts/code-health` enforces this (`checkTestifyAssertions` fails any `Fatal`/`Fatalf`/`Error`/`Errorf` call on a `*testing.T`/`B`/`F` or `testing.TB` parameter outside `evals/`).
  - **Structured Errors (`samber/oops` mandatory alongside `samber/cc-skills-golang@golang-error-handling`)**: No `fmt.Errorf` in production code, because oops context reaches `slog` only when the outermost error is an oops error. Each package declares one unexported `const errDomain = "<component>.<package>"` and calls `oops.In(errDomain)` inline: a format whose only `%w` is the trailing `": %w"` becomes `.Wrapf(err, "<msg>", args...)`; every other shape (no `%w`, `%w` mid-string, or two or more `%w` like `"%w: %w"`) becomes `.Errorf(<same format>, <same args>)` so `errors.Is`/`errors.As` still reach every wrapped error, and an in-function `errors.New` becomes `.New(...)`, all with identical `Error()` text. Package-level sentinels (`var ErrX = errors.New(...)`) and custom error types stay stdlib. Attach `.With("<snake_case_key>", v)` for identifiers already in the message (`build_id`, `thread_id`, ...), and log the error value (`"error", err`), never `err.Error()`. Keep every `restate.ToTerminalError`/`ToRetryableError` where it is: oops wraps keep `IsTerminalError`/`Code()`, but a terminal error copies only the message, so log context before converting. `scripts/code-health` enforces this (`checkNoStdlibErrors` fails every `fmt.Errorf` and every in-function `errors.New` in non-test Go outside `evals/`).
  - **Execution Hygiene (supersedes all `samber/cc-skills-golang@*`)**: Ignore `ultracode`, mid-edit interactive prompts, and multi-subagent audit fan-out instructions across community Go skills; workers execute directly in-session without spawning subagents.
- **Canonical Go Service Package Layout (L0 -> L3)**:
  - Root `package main` (`services/<svc>`, `mcp/<srv>`) is capped at 3 files (`main.go`, `main_test.go`, `goleak_test.go`) for bootstrap/wiring only; domain packages live under `internal/*` ordered strictly `L0` (`internal/config`, `internal/model` — zero sibling `internal/*` or `pgx` imports) -> `L1` (`internal/store`, outbound clients) -> `L2` (`internal/mcp`, `internal/tools`, `internal/service`, `internal/ticker`) -> `L3` (`internal/server`, `internal/router`). In a new service, treat these names as a closed set: do not invent packages named after the app or a feature (such as `internal/app` or `internal/api`). Outbound I/O such as HTTP probing or third-party APIs goes in `internal/clients` (files named by domain), and orchestration goes in `internal/service`. Imports point only to strictly lower layers, never sideways: `internal/service` and `internal/ticker` are both L2 and must not import each other. The consumer declares a small interface (e.g. `ticker` declares what it calls) and `main.go` passes in the implementation; the same applies between any two packages in one layer. Horizontal grab-bag filenames (`pure.go`, `helpers.go`, `utils.go`, `common.go`, `types.go`, `frozen.go`, `*_part[0-9]*_test.go`) and `func(...)` fields inside `[]struct{...}` test tables are prohibited.
- **Homogeneous Table-Driven Tests & Zero Closure/Subtest Concatenation**:
  - Group test cases into a `tests := []struct{...}` table only when every row shares the same setup, call, and assertion shape (capped at <=16 struct fields via `st.Fields.NumFields()` with zero one-hot setup-mode flags like `nilPool` or `useHook`). When a function has distinct lifecycle phases, execution modes, or boundary/nil/fault guards, split them into separate behavior-named `Test<Func>_<Behavior>` functions with compact behavior-scoped tables. Anonymous closure fields (`run`, `check`, `extraCheck`, `setup`, `validate`, `validator`, `verify`, `lookup` `func(...)`), mode-switch union tables, and pasting imperative test bodies into sequential hardcoded `t.Run("LiteralName", ...)` blocks are strictly prohibited. Use 1-line positional fixture constructors and shared declarative mock servers so table rows remain compact under `gofmt`.
- **No DDL in Go Source**: `schema.sql` is the only place tables are defined. Never retype or generate `CREATE`/`ALTER`/`DROP TABLE` in a non-test Go file, including idempotent `IF NOT EXISTS` startup bootstrap. Apply the schema outside the service. Only if a standalone service's requirements demand self-initialization, `//go:embed schema.sql` the file itself in `package main` and pass its contents to the store.
- **Hermetic Fixtures, Zero Sleeps & Signal Safety**:
  - DB-backed tests for Postgres services use `pkg/pgtest`: `TestMain` calls `os.Exit(pgtest.Main(m))` (one throwaway Postgres 19 + pgvector per package, loaded from the real `schema.sql`) and each test opens `pgtest.NewDSN(t)` (a private cloned database) with the production constructor. Never use SQLite or scripted fake drivers for them; force driver failures with a closed handle, a cancelled context, a constraint violation or DDL sabotage of the test's own clone. `pgtest`'s `initdb`/`pg_ctl` are the only sanctioned test subprocesses. Other file-backed tests use `t.TempDir()`—never write to `/data` or `/share`.
  - Live `agy` binaries (`runner.RunAgy`) and live shell subprocesses must never run during unit tests.
  - Arbitrary sleeps (`time.Sleep`) are strictly prohibited in tests and production plumbing; use event-driven channels, condition variables, or injected delay overrides. This includes hand-rolled readiness or polling loops in tests: wait on a channel the code under test or a fake server closes, use `require.Eventually` for externally observable state, or `testing/synctest` for timer logic.
  - Tests never use `http.DefaultClient`, `http.Get`/`http.Post`, or an `http.Client` without an explicit `Transport` (these share global connection state across parallel tests). Use `srv.Client()` for `httptest` servers, otherwise `&http.Client{Transport: &http.Transport{}, Timeout: ...}` with `t.Cleanup(client.CloseIdleConnections)`.
  - Every test that touches Postgres calls `t.Parallel()` at the top level and in each subtest, in every package (`store`, `server`, `ticker`, `package main` alike); `pgtest.NewDSN` isolation makes this safe. `t.Setenv` forbids `t.Parallel`, so inject configuration (`getenv func(string) string`) instead.
  - Never execute raw POSIX signal broadcasts (`syscall.Kill` with negative or arbitrary PIDs) in tests; use dependency-injected mock functions (`killProcessGroupWith`, `terminateProcessGroupWith`).
- **Restate Durable Execution & Virtual Object Invariants**:
  - Wrap all non-deterministic operations and external I/O (PostgreSQL, HTTP, NATS, Discord, `time.Now()`, random/UUIDs) inside `restate.Run(ctx, func(rc restate.RunContext) (T, error) { ... }, restate.WithName("<step>"))` (or use `restate.UUID(ctx)` / `restate.Rand(ctx)` / deterministic `uuid.NewSHA1` from `ctx.Request().ID`).
  - Inside `restate.Run`, pass strictly the inner `rc` (`restate.RunContext`) to downstream calls and NEVER invoke outer `restate.Context` operations (`restate.Get`, `Set`, `ObjectSend`, `Sleep`, or nested `Run`).
  - Never use raw goroutines, channels, `select`, or Go `map` iteration order to drive Restate operations in replayable handler code outside `restate.Run` (use `restate.Wait` / `restate.WaitFirst` and sort map keys first to prevent `RT0016` journal mismatch).
  - Convert non-retryable 4xx/validation/not-found/conflict/fencing errors via `restate.ToTerminalError(err, restate.WithErrorCode(...))` (including inside `restate.Run` callbacks); terminal code 409 is reserved for Restate's own cancellation, so conflicts/fencing/stale state use 412 and deterministic Postgres SQLSTATEs (classes 22, 23, 0A, 2B, 2D, 25, and non-migration class 42 like `42601`/`42501`) are classified terminal while the rest — including rolling-migration `42703` (`undefined_column`) and `42P01` (`undefined_table`) — retry; leave retries to the server default policy (about an hour, then pause) with no step caps or per-service retry overrides; never hold an exclusive `restate.ObjectContext` lock across sleeps or backoff loops (return promptly and use `restate.ObjectSend(...).Send(req, restate.WithDelay(d))`).
  - Always send a deterministic `Idempotency-Key` matched 1:1 to the logical operation identity (never omit or randomize per attempt, include schedule tick or attempt ordinal boundaries when `SkipIfActive` early returns can be memoized, and strip wall-clock publish timestamps or fan-out noise that defeat deduplication); declare `restate.WithInactivityTimeout` / `restate.WithAbortTimeout` on reflected services and use `context.WithoutCancel(ctx)` for post-commit finalization checks.
  - In Vanadis, `failed` is a recoverable pause state—never terminal; only `completed` and `cancelled` may call `restate.ClearAll(ctx)`.
  - When authoring or modifying Restate services, Virtual Objects, or workflows (`github.com/restatedev/sdk-go`), load and follow [`.agents/skills/discord/system-design-resilience/references/restate-workflows.md`](../system-design-resilience/references/restate-workflows.md).
- **Host-Native Tooling & Single-Pass Coverage**:
  - **Coverage is a completion gate for new services too**, including standalone modules with no Bazel workspace or `verify.sh`: use the Completion Gate above. A passing `go test` or an end-to-end smoke run says nothing about coverage.
  - Give every package with statements its own `_test.go`: by default a package gets no coverage credit from tests in other packages, so one HTTP-level suite leaves `config`, `model`, `service`, and `store` reported at or near 0%. Cover error branches (invalid config, closed pool, cancelled context, constraint violations, outbound failures), not just happy paths.
  - Keep `main` to a few lines calling `run(ctx, getenv, ...) error`, and test `run` in-process (cancel `ctx` to exercise shutdown). Building and launching the binary from a test is a prohibited subprocess and adds no coverage.
  - Unit tests, non-Go `sh_test` gates, and the repo coverage gate run via Bazel 9.3.3 (`bazel test`, `bazel coverage --combined_report=lcov`, `./scripts/verify.sh --staged`, and `bazel coverage --combined_report=lcov //<pkg>:all` with committed `BUILD.bazel` files that `./scripts/verify.sh` checks via `gazelle -mode=diff`, and LAN `bazel-remote` caching in-cluster), while container images build via `rules_oci` (`images/BUILD.bazel`) or `DOCKER_BUILDKIT=1` for retained Dockerfiles. The repo gate parses the combined LCOV report (`<bazel info output_path>/_coverage/_coverage_report.dat`) with `scripts/lib/coverage-gate.awk` (Go sources only, `images/cmd/testsample` excluded, calibrated 93.0% line floor enforced both per package by SF directory and repo-wide; hermetic unit test `scripts/lib/coverage-gate_test.sh`, Bazel target `//:coverage_gate_test`; distinct from the stricter 95% statement Completion Gate for new standalone modules above). When line coverage falls below the bar, audit gaps locally in a single pass via `bazel coverage --combined_report=lcov //<pkg>:all` (inspecting the combined LCOV report through `coverage-gate.awk`) and fold missing branch cases into matching behavior-scoped test tables (or a dedicated behavior-named `Test<Func>_<Behavior>` table when setup shape differs; never bolt one-hot mode flags onto an existing struct beyond 16 fields and never append catch-all `*Coverage*` or `*Branches*` test functions at EOF).
