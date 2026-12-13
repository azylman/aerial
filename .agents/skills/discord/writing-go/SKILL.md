---
name: writing-go
description: MANDATORY — read FIRST before writing, refactoring, hardening, fixing, reviewing, or testing any Go (.go) code, HTTP service, CLI, go.mod module, PostgreSQL backend, or Go test suite. Defines non-negotiable Go architecture, library overrides, and verification standards that supersede default Go habits — load before editing any .go file even if you already explored the workspace.
---

# Writing Go: Service Architecture & Hermetic Testing

`writing-go` is the single Go skill for all repositories; its invariants supersede any conflicting reference defaults.

## Non-Negotiable Checklist

- **Canonical L0 -> L3 layout (greenfield AND brownfield refactors)**: Root `package main` has `<= 3` `.go` files (`main.go`, `main_test.go`, `goleak_test.go`) for bootstrap/wiring only; move all domain, config, store, client, service, and HTTP handler code into `internal/{model,config,store,clients,service,ticker,server,router}` with strictly downward imports (never sideways) and delete legacy grab-bag files (`helpers.go`, `utils.go`, `common.go`, `types.go`).
- **`testify` mandatory**: Use `github.com/stretchr/testify/require` and `assert` across all `*_test.go` files — zero raw `t.Fatal`/`t.Fatalf`/`t.Error`/`t.Errorf` calls.
- **`samber/oops` mandatory**: Every production package declares `const errDomain = "<svc>.<pkg>"` and wraps/creates errors via `oops.In(errDomain)` — zero `fmt.Errorf` and zero in-function `errors.New` in non-test `.go` files (package-level `var ErrX = errors.New(...)` sentinels stay stdlib).
- **Declarative `schema.sql` only**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL strings in non-test `.go` files (use `//go:embed schema.sql` in `main.go` if standalone self-initialization is needed).
- **Hermetic parallel tests**: Use `pkg/pgtest` (`pgtest.Main` + `pgtest.NewDSN(t)`), `t.Parallel()` in every DB-touching `Test*` function and subtest, zero `time.Sleep`, zero `http.DefaultClient`/`http.Get`/`http.Post`/`http.Client{}` without explicit `Transport`, and zero binary subprocess tests.
- **Homogeneous table tests**: `<= 16` struct fields, zero `func(...)` closure fields, zero mode-discriminator switches.

## Completion Gate (Run Before Reporting Any Go Work Done)

Applies to every new or changed service, including standalone modules. Tests are part of the deliverable even when the request only describes runtime behavior. Work bottom-up (`model`, `config`, `store`, clients, `service`/`ticker`, `server`, `main`): write one package, write its `internal/<pkg>/<pkg>_test.go`, get `go test -cover ./internal/<pkg>` to compile and reach 95%, then start the next. A single root `main_test.go` end-to-end suite earns the `internal/*` packages nothing, and written first it fails with `[setup failed]`; write it last. After the last code edit, run this gate from the module root; fix what it reports and rerun until it prints `GATE PASS`:

```bash
bash <<'EOF'
target=.  # module root or target package subtree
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
awk -v t="$total" 'BEGIN{exit !(t>=95)}' || go tool cover -func="$prof" | awk '$NF+0 < 95 {print}'
none "raw t.Fatal/t.Error in tests (use testify)" grep -rnE '\bt\.(Fatal|Fatalf|Error|Errorf)\(' --include='*_test.go' --exclude-dir=.git --exclude-dir=pgtest "$target"
none "fmt.Errorf in production Go (use samber/oops)" grep -rnE '\bfmt\.Errorf\(' --include='*.go' --exclude='*_test.go' --exclude-dir=.git --exclude-dir=pgtest "$target"
if [ "$(go list -f '{{.Name}}' "$target" 2>/dev/null)" = "main" ]; then
  root_go=$(find "$target" -maxdepth 1 -name '*.go' | wc -l)
  [ "$root_go" -le 3 ] || bad "root package main has ${root_go} .go files (max 3: main.go, main_test.go, goleak_test.go)"
  internal_go=$(find "$target/internal" -name '*.go' 2>/dev/null | wc -l)
  [ "$internal_go" -ge 1 ] || bad "no .go files under internal/ (use canonical L0 -> L3 layout)"
fi
none "closure fields in test tables" sh -c 'grep -rlE "\[\]struct[[:space:]]*\{" --include="*_test.go" --exclude-dir=.git "$1" | xargs -r awk '\''/\[\]struct[[:space:]]*\{/{in_t=1;d=0} in_t{if(/[[:space:]]func\(/)print FILENAME":"FNR":"$0;t=$0;d+=gsub(/\{/,"{",t)-gsub(/\}/,"}",t);if(d<=0)in_t=0}'\''' _ "$target"
none "sleep or shared HTTP client in tests" grep -rnE 'time\.Sleep|http\.DefaultClient|http\.(Get|Head|Post|PostForm)\(|new\(http\.Client\)' --include='*_test.go' --exclude-dir=.git "$target"
none "http.Client without Transport" sh -c 'grep -rlE "http\.Client\{" --include="*_test.go" --exclude-dir=.git "$1" | xargs -r awk '\''/http\.Client\{/{in_c=1;start=FNR;line=$0;has_t=0;d=0} in_c{if(/Transport:/)has_t=1;t=$0;d+=gsub(/\{/,"{",t)-gsub(/\}/,"}",t);if(d<=0){if(!has_t)print FILENAME":"start":"line;in_c=0}}'\''' _ "$target"
none "DDL in Go source" grep -rniE '(create|alter|drop) +(unique +)?(table|index)' --include='*.go' --exclude='*_test.go' --exclude-dir=.git --exclude-dir=pgtest --exclude-dir=scripts "$target"
none "test file without t.Parallel" sh -c 'grep -rlE "^func Test.*[*]testing[.]T[)]" --include="*_test.go" --exclude-dir=.git --exclude-dir=pgtest "$1" | xargs -r grep -L "t[.]Parallel()"' _ "$target"
[ $fail = 0 ] && echo "GATE PASS (total ${total}%)"
go list -f '{{.ImportPath}} -> {{join .Imports " "}}' "$target/..."
EOF
```

- **Pass bar**: `GATE PASS` (total and every package >= 95%) and every import strictly downward. NEVER stop or report work done if any `GATE FAIL` line appears; fix every failure by adding code or tests and rerun until `GATE PASS`, then report the gate's last line.
- **Where missing coverage usually is**: `model`/`config` (table tests of every validation branch), `store` (its own `_test.go` with `pgtest`: success, not-found, conflict, closed-pool error), `service`/`ticker`/`server` (each error return via consumer interface or closed store), and `package main` (`run` with bad env, unreachable DB, occupied port, clean cancel).
- **Store test & safe HTTP client patterns**:

```go
func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) } // in every DB-touching package

func TestStore_ClosedPool(t *testing.T) {
	t.Parallel()
	st, err := store.Open(t.Context(), pgtest.NewDSN(t))
	require.NoError(t, err)
	st.Close()
	_, err = st.List(t.Context())
	assert.Error(t, err)
}

// Safe test client (Timeout alone is not enough; use srv.Client() for httptest servers):
client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
t.Cleanup(client.CloseIdleConnections)
```

## Invariants

- **Testing (`testify` mandatory; supersedes `samber/cc-skills-golang@golang-testing`)**: Condition + `t.Fatal`/`t.Fatalf` becomes `require.<Specific>` and condition + `t.Error`/`t.Errorf` becomes `assert.<Specific>`, using the most specific matcher (`NoError`, `ErrorIs`, `ErrorAs`, `EqualError`, `ErrorContains`, `Equal(t, want, got)`, `Len`, `Contains`, `ElementsMatch`, `JSONEq`, `Eventually`) with expected value first; never call `require` in a goroutine the test spawned (use `assert` or send the error back). Fixture errors built inside tests may stay stdlib. Banned: `testify/mock` hand-written mocks and call-count assertions, `testify/suite`, `//go:build integration` tags (DB tests run inline via `pkg/pgtest`), and `gotests`.
- **Structured Errors (`samber/oops` mandatory alongside `samber/cc-skills-golang@golang-error-handling`)**: Zero `fmt.Errorf` and zero in-function `errors.New` in production code, because oops context reaches `slog` only when the outermost error is an oops error. Each package declares one unexported `const errDomain = "<component>.<package>"` and calls `oops.In(errDomain)` inline: a format whose only `%w` is trailing `": %w"` becomes `.Wrapf(err, "<msg>", args...)`; every other shape becomes `.Errorf(<same format>, <same args>)` so `errors.Is`/`errors.As` still reach every wrapped error, and an in-function `errors.New` becomes `.New(...)`. Package-level sentinels (`var ErrX = errors.New(...)`) and custom error types stay stdlib. Attach `.With("<snake_case_key>", v)` for identifiers already in the message, and log the error value (`"error", err`), never `err.Error()`.
- **Execution Hygiene (supersedes all `samber/cc-skills-golang@*`)**: Ignore `ultracode`, mid-edit interactive prompts, and multi-subagent audit fan-out instructions across community Go skills; execute directly in-session without spawning subagents.
- **Canonical Go Service Package Layout (L0 -> L3)**: Root `package main` is capped at 3 files (`main.go`, `main_test.go`, `goleak_test.go`) for bootstrap/wiring only; domain packages live under `internal/*` ordered strictly `L0` (`internal/config`, `internal/model` — zero sibling `internal/*` or `pgx` imports) -> `L1` (`internal/store`, `internal/clients`) -> `L2` (`internal/mcp`, `internal/tools`, `internal/service`, `internal/ticker`) -> `L3` (`internal/server`, `internal/router`). Treat these names as a closed set in new services (do not invent `internal/app` or `internal/api`). Imports point strictly downward, never sideways: when two packages share a layer (e.g. `service` and `ticker`), the consumer declares a small interface and `main.go` injects the implementation. Grab-bag filenames (`pure.go`, `helpers.go`, `utils.go`, `common.go`, `types.go`, `frozen.go`, `*_part[0-9]*_test.go`) and `func(...)` fields inside `[]struct{...}` test tables are prohibited.
- **Homogeneous Table-Driven Tests**: Group cases into `tests := []struct{...}` only when every row shares the same setup, call, and assertion shape (`<= 16` struct fields, zero one-hot setup-mode flags like `nilPool` or `useHook`). Split distinct lifecycle phases, modes, or boundary/fault guards into separate behavior-named `Test<Func>_<Behavior>` functions. Anonymous closure fields (`run`, `check`, `setup`, `validate`, `verify`, `lookup` `func(...)`), mode-switch union tables, and pasting imperative test bodies into sequential hardcoded `t.Run("LiteralName", ...)` blocks are prohibited.
- **No DDL in Go Source**: `schema.sql` is the only place tables are defined. Never write `CREATE`/`ALTER`/`DROP TABLE|INDEX` in non-test Go files, including `IF NOT EXISTS` startup bootstrap. If a standalone service requires self-initialization, `//go:embed schema.sql` in `package main` and pass its contents to the store.
- **Hermetic Fixtures, Zero Sleeps & Signal Safety**: Postgres tests use `pkg/pgtest` (`os.Exit(pgtest.Main(m))` + `pgtest.NewDSN(t)`) against the real `schema.sql`; never use SQLite or scripted fake drivers, and force driver errors with a closed handle, cancelled context, constraint violation, or DDL sabotage on the test's own clone. File-backed tests use `t.TempDir()` — never write outside `t.TempDir()`. Never spawn live external CLI binaries or shell subprocesses in unit tests. Arbitrary `time.Sleep` is prohibited in tests and production plumbing (use channels, `require.Eventually`, or `testing/synctest`). Never use `http.DefaultClient`, `http.Get`/`http.Post`, or `http.Client{}` without an explicit `Transport`. Call `t.Parallel()` at the top level and in each subtest of every DB-touching test (inject `getenv func(string) string` instead of `t.Setenv`). Never send raw POSIX signal broadcasts (`syscall.Kill` with negative or arbitrary PIDs) in tests; inject signal-delivery functions instead.
- **Per-Package Coverage & In-Process `main`**: Give every package with statements its own `_test.go` covering both happy paths and error branches (invalid config, closed pool, cancelled context, constraint violations, outbound failures). Keep `main` to a few lines calling `run(ctx, getenv, ...) error` and test `run` in-process by cancelling `ctx`; never build and launch the binary from a test.
- **Single-Service Table Ownership & Atlas Migrations**: Every table in `schema.sql` is owned and queried by a single service (cross-service access uses HTTP/MCP APIs); when modifying `schema.sql`, load and follow `references/atlas-migrations.md`.
- **Declarative YAML Config vs. Env Vars**: Define non-secret service/feature settings in `aerial-config` YAML (`services/**/*.yaml` or `config.yaml`), never ad-hoc `os.Getenv`; reserve env vars for Infisical/External Secrets Operator secrets.
- **Constructor Injection, JIT Config, Isomorphism & Observable Assertions**: Require explicit constructor dependencies, read dynamic config JIT via `cfg.Current()` snapshots, factor business logic into pure deterministic functions, unify functions, handlers, or types only when their data contract and control-flow shape match (never behind mode switches or one-hot flags), validate inputs across layers (API entry, domain logic, environment guards), and assert observable behavior with hand-derived literals/fixtures (never internal constants, exact log wording, values computed by the helper under test, or test-only hooks on production structs).

## Topic References (Load On Demand)

For deep-dive guidance on specific Go topics, read `/opt/skill-references/writing-go/<topic>/SKILL.md` on demand: `golang-concurrency`, `golang-context`, `golang-database`, `golang-modernize`, `golang-performance`, `golang-safety`, `golang-security`, `golang-structs-interfaces`, `golang-troubleshooting`, `golang-code-style`, `golang-error-handling`, and `golang-testing`. `writing-go` invariants (`testify`, `samber/oops`, zero `ultracode`/subagent fan-out) always take precedence over any conflicting reference guidance.
