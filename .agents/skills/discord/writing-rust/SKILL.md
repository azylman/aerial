---
name: writing-rust
description: MANDATORY — read FIRST before writing, refactoring, hardening, fixing, reviewing, or testing any Rust (.rs, Cargo.toml, Cargo.lock) service, crate, or test suite. Defines Aerial's non-negotiable Rust stack, layout, Docker hygiene, and Completion Gate — load before editing any .rs or Cargo.toml file even if you already explored the workspace.
---

# Writing Rust: Service Architecture & Hermetic Testing

`writing-rust` owns Aerial's Rust service contract and Completion Gate. Defer general Rust idioms, ownership, lifetimes, error-handling ergonomics, and style to the pinned community skills (`rust-best-practices`, `rust-review`, `rust-port`).

## Non-Negotiable Checklist

- **2026 standard stack**: `tokio` + `axum` + `reqwest` (`default-features = false`, `features = ["rustls", "json"]` on `0.13+` or `["rustls-tls", "json"]` when an existing workspace pins `0.12` — zero `native-tls` or `openssl-sys`) + `tracing` / `tracing-subscriber` + `sqlx` (`postgres` + `runtime-tokio` + `tls-rustls` when Postgres is needed) + `thiserror` for typed domain errors + `anyhow` strictly at the binary/bootstrap boundary + `zeroize` / `subtle` for secrets and constant-time HMAC verification.
- **2026 standard layout (greenfield AND brownfield)**: Keep `src/main.rs` ultra-thin (`<= 80` lines; ideally 10–25 lines doing tracing init + delegating to the library) alongside a required `src/lib.rs` exposing `router()` and `serve()`/`run()` over strictly downward modules (`model`/`config` -> `clients`/`store` -> `service` -> `routes`/`mcp`/`webhook`) so `tests/*.rs` integration tests import the crate directly and `cargo llvm-cov` covers bootstrap/wiring in-process. Use a Cargo workspace (`crates/*` with `[workspace.dependencies]`) when a service spans multiple binaries.
- **Zero panics in production**: Zero `.unwrap()` or `.expect()` in non-test production code; enforce in `src/lib.rs` and `src/main.rs` with `#![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]` AND via the gate's production Clippy check. Avoid the top traps: never call `.lock().unwrap()`/`.read().unwrap()`/`.write().unwrap()` on `std::sync` locks (use `tokio::sync::RwLock`/`Mutex`, `parking_lot`, or `.unwrap_or_else(PoisonError::into_inner)`, and never hold locks across `.await`), build socket addresses with `SocketAddr::from(([0, 0, 0, 0], port))` instead of `.parse().unwrap()`, and propagate builder errors (`reqwest::Client::builder()...build()?`) via `?`.
- **Declarative `schema.sql` only**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL strings in `.rs` source files; schema lives in `schema.sql` and Atlas migrations.
- **Hermetic testing**: Test Axum routes via `tower::ServiceExt::oneshot` without binding TCP ports; test `Config::from_lookup` via an injectable closure instead of mutating process env; test `serve()` in-process with `127.0.0.1:0` + a `tokio::sync::oneshot` shutdown trigger; use `tempfile::TempDir` for filesystem tests, `tokio::time::pause()` + `advance()` or channels (`oneshot`/`Notify`) instead of `tokio::time::sleep` or `std::thread::sleep` in tests, and loopback stubs/traits instead of live external network calls.
- **Docker & CI hygiene**: Commit `Cargo.lock`; build images with multi-stage `cargo-chef` + BuildKit cache mounts (`--mount=type=cache`) and copy the release binary into a non-root runtime image (`debian:bookworm-slim`, distroless, or CUDA runtime as needed).

## Completion Gate (Run Before Reporting Any Rust Work Done)

Applies to every new or changed Rust service or crate. Tests are part of the deliverable even when the request only describes runtime behavior. Run this gate from the crate/workspace root after your last edit; fix every `GATE FAIL` and rerun until it prints `GATE PASS`:

```bash
bash <<'EOF'
set -u
fail=0
bad() { echo "GATE FAIL: $1"; fail=1; }
none() { m=$1; shift; out=$("$@" 2>/dev/null || true); [ -z "$out" ] || { echo "$out"; bad "$m"; }; }

cargo fmt --all -- --check || bad "cargo fmt --check failed"
cargo clippy --workspace -- -D warnings -D clippy::unwrap_used -D clippy::expect_used || bad "production clippy/unwrap/expect failed"
cargo clippy --workspace --all-targets -- -D warnings || bad "cargo clippy --all-targets failed"
if ! cargo llvm-cov --version >/dev/null 2>&1; then
  bad "cargo-llvm-cov missing from toolchain"
else
  cargo llvm-cov --workspace --all-targets --show-missing-lines --fail-under-lines 95 || bad "coverage below 95% or tests failed"
fi

if [ -f src/main.rs ]; then
  [ -f src/lib.rs ] || bad "src/main.rs present without src/lib.rs (extract logic into library)"
  main_lines=$(wc -l < src/main.rs | tr -d ' ')
  [ "$main_lines" -le 80 ] || bad "src/main.rs has ${main_lines} lines (max 80; keep entrypoint thin)"
fi
for m in crates/*/src/main.rs; do
  [ -f "$m" ] || continue
  ml=$(wc -l < "$m" | tr -d ' ')
  [ "$ml" -le 80 ] || bad "$m has ${ml} lines (max 80; keep entrypoint thin)"
done

for crate in native-tls openssl-sys; do
  [ "$crate" = "openssl-sys" ] && [ "${FFI_ALLOW_OPENSSL:-0}" = "1" ] && continue
  tree_out=$(cargo tree --workspace -e normal,build,dev -i "$crate" 2>/dev/null || true)
  [ -z "$tree_out" ] || { echo "$tree_out"; bad "$crate in dependency graph (use reqwest rustls)"; }
done

sleep_hits=$(find . -maxdepth 6 -path './target' -prune -o -type f -name '*.rs' -print | awk '
  {
    is_integ = ($0 ~ /(^|\/)tests(\/|\.rs$)/)
    in_cfg_test = 0; brace = 0; has_import = 0; pending_cfg = 0; n = 0
    while ((getline line < $0) > 0) {
      n++
      if (line ~ /use[[:space:]]+(tokio::time|std::thread)::(\{[^}]*sleep|sleep)/) has_import = 1
      if (!is_integ) {
        if (line ~ /#\[cfg\(test\)\]/) pending_cfg = 1
        if (pending_cfg && line ~ /\{/) { in_cfg_test = 1; pending_cfg = 0; brace = 0 }
        else if (pending_cfg && line ~ /;/) { pending_cfg = 0 }
      }
      if (in_cfg_test) {
        t = line; brace += gsub(/\{/, "{", t) - gsub(/\}/, "}", t)
        if (brace <= 0) in_cfg_test = 0
      }
      if (is_integ || in_cfg_test) {
        if (line ~ /(tokio::time|std::thread)::sleep/ || (has_import && line ~ /(^|[^[:alnum:]_])sleep[[:space:]]*\(/)) {
          print $0 ":" n ":" line
        }
      }
    }
    close($0)
  }
')
[ -z "$sleep_hits" ] || { echo "$sleep_hits"; bad "wall-clock sleep in tests (use pause/advance or channels)"; }

none "DDL in Rust source" grep -rniE '(create|alter|drop) +(unique +)?(table|index)' --include='*.rs' --exclude-dir=target src/ crates/*/src/

[ "$fail" = 0 ] && echo "GATE PASS"
exit "$fail"
EOF
```

- **Pass bar**: `GATE PASS` with `cargo fmt`, production and `--all-targets` Clippy, `cargo llvm-cov --workspace --all-targets --show-missing-lines --fail-under-lines 95`, thin `src/main.rs` + `src/lib.rs`, and all static checks green. Never report done if any `GATE FAIL` line appears.
- **Where missing coverage usually is**: Uncovered lines in `src/main.rs` (shrink `main` to a thin shell calling `lib::run()`), `config`/`model` validation branches, `routes` error responses and status codes, `clients` timeout/transport/decode failure paths, `store` conflict/not-found/concurrency branches, and `serve()` graceful shutdown.
- **Hermetic Axum route & in-process `serve()` test patterns**:

```rust
use axum::{body::Body, http::{Request, StatusCode}};
use tower::ServiceExt;

#[tokio::test]
async fn healthz_returns_ok() {
    let app = my_svc::router(my_svc::test_state());
    let res = app
        .oneshot(Request::builder().uri("/healthz").body(Body::empty()).unwrap())
        .await
        .unwrap();
    assert_eq!(res.status(), StatusCode::OK);
}

#[tokio::test]
async fn serve_shuts_down_cleanly() {
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let (tx, rx) = tokio::sync::oneshot::channel::<()>();
    let task = tokio::spawn(my_svc::serve(listener, my_svc::test_state(), async {
        let _ = rx.await;
    }));
    let _ = tx.send(());
    task.await.unwrap().unwrap();
}
```

## Invariants

- **Error Boundaries (`thiserror` + `anyhow`)**: Library/domain modules return typed enums via `thiserror::Error` with explicit `#[from]` or context variants; only `src/main.rs` (and CLI entrypoints) uses `anyhow::Result` to format top-level startup failures. Avoid unreachable defensive branches (e.g. redundant post-parse checks already guaranteed by the parser) that drag down line coverage.
- **HTTP Contracts & Extractors**: When an API contract requires specific error status codes for malformed JSON or invalid path segments (such as `400` instead of Axum's default `415`/`422`, or `404` on malformed IDs), extract `axum::body::Bytes` / `Path<String>` or map extractor rejections explicitly instead of relying on Axum's default extractors.
- **TLS, Timeouts & Cryptography**: Configure a shared `reqwest::Client` with `default-features = false` (`features = ["rustls", "json"]` on `0.13+`; `["rustls-tls", "json"]` on `0.12`), explicit `connect_timeout` and total `timeout`, and never hold a mutex/RwLock guard across an `.await`. Never pull `native-tls` or `openssl-sys` unless a C FFI dependency strictly requires it (set `FFI_ALLOW_OPENSSL=1` when running the gate). Wrap secrets in `zeroize::Zeroizing` and compare webhook/HMAC signatures with `subtle::ConstantTimeEq`.
- **Observability**: Initialize `tracing_subscriber` once in `src/main.rs` with `EnvFilter` and structured fields; instrument async spans with `#[tracing::instrument(skip(state, secret))]` so secrets never reach logs.
- **Graceful Shutdown**: Expose `serve(listener, state, shutdown)` in `src/lib.rs` passing `axum::serve(listener, app).with_graceful_shutdown(shutdown)` with a bounded drain deadline, and wire `SIGINT` (`Ctrl+C`) + `SIGTERM` (`tokio::signal::unix`) in `src/main.rs` via `tokio::select!`.
