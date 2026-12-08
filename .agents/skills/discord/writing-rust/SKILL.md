---
name: writing-rust
description: MANDATORY — read FIRST before writing, refactoring, hardening, fixing, reviewing, or testing any Rust (.rs, Cargo.toml, Cargo.lock) service, crate, or test suite. Defines Aerial's non-negotiable Rust stack, layout, Docker hygiene, and Completion Gate — load before editing any .rs or Cargo.toml file even if you already explored the workspace.
---

# Writing Rust: Service Architecture & Hermetic Testing

`writing-rust` owns Aerial's Rust service contract and Completion Gate. Defer general Rust idioms, ownership, lifetimes, error-handling ergonomics, and style to the pinned community skills (`rust-best-practices`, `rust-review`, `rust-port`).

## Non-Negotiable Checklist

- **Standard stack**: `tokio` + `axum` + `reqwest` (`default-features = false` with rustls: `"rustls"` on `0.13+`, `"rustls-tls"` on `0.12` — zero `native-tls` or `openssl-sys`) + `tracing` / `tracing-subscriber` + `sqlx` (`postgres` + `runtime-tokio` + `tls-rustls` when Postgres is needed) + `thiserror` for typed library errors + `anyhow` strictly at the binary entrypoint + `zeroize` / `subtle` for secrets and constant-time HMAC verification.
- **Standard layout**: Ultra-thin `src/main.rs` (target `<= 40` lines, hard cap `80`; keep tests out of `src/main.rs`: only invoke library `init_tracing()`, load config, bind listener, and delegate to `lib::run`/`serve`) + `src/lib.rs` exposing `router()`, `serve(listener, state, shutdown)` with an injectable shutdown `Future`, and strictly downward modules (`model`/`config` -> `clients`/`store` -> `service` -> `routes`/`mcp`/`webhook`) so `tests/*.rs` integration tests import the crate directly. Use a Cargo workspace (`crates/*` with `[workspace.dependencies]`) when a service spans multiple binaries.
- **Zero panics in production**: Zero `.unwrap()` or `.expect()` in non-test code; put `#![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]` at the top of `src/lib.rs` and `src/main.rs`. Recover poisoned `std::sync` locks via `.unwrap_or_else(std::sync::PoisonError::into_inner)` (or use `parking_lot` / `tokio::sync`) and build listen addresses via `SocketAddr::from(([0, 0, 0, 0], port))` instead of `.parse().unwrap()`.
- **Declarative `schema.sql` only**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL strings in `.rs` source files; schema lives in `schema.sql` and Atlas migrations.
- **Hermetic testing**: Test Axum routes via `tower::ServiceExt::oneshot` without binding TCP ports; bind an ephemeral `127.0.0.1:0` loopback stub only when exercising real outbound HTTP clients or `serve()` lifecycle. Inject env lookup (`Config::from_env_with(|k| std::env::var(k))`) so config tests run parallel and `unsafe`-free; use `tempfile::TempDir` for files, `tokio::time::pause()` + `advance()` or channels/`Notify` instead of `tokio::time::sleep` / `std::thread::sleep`, and zero live external network calls.
- **Docker & CI hygiene**: Commit `Cargo.lock`; build images with multi-stage `cargo-chef` + BuildKit cache mounts (`--mount=type=cache`) and copy the release binary into a non-root runtime image (`debian:bookworm-slim`, distroless, or CUDA runtime as needed).

## Completion Gate (Run Before Reporting Any Rust Work Done)

Applies to every new or changed Rust service or crate. Tests are part of the deliverable even when the request only describes runtime behavior. Build and test bottom-up (`model`/`config` -> `store`/`clients` -> `service` -> `routes`/`lib`), then run this gate from the crate/workspace root after your last edit; fix every `GATE FAIL` and rerun until it prints `GATE PASS`:

```bash
bash <<'EOF'
set -u
fail=0
bad() { echo "GATE FAIL: $1"; fail=1; }
none() { m=$1; shift; out=$("$@" 2>/dev/null || true); [ -z "$out" ] || { echo "$out"; bad "$m"; }; }

cargo fmt --check || bad "cargo fmt --check failed"
cargo clippy --all-targets -- -D warnings || bad "cargo clippy failed"
if ! cargo llvm-cov --version >/dev/null 2>&1; then
  bad "cargo-llvm-cov missing from toolchain"
else
  cargo llvm-cov --all-targets --show-missing-lines --fail-under-lines 95 || bad "coverage below 95% or tests failed"
fi

for main_rs in src/main.rs crates/*/src/main.rs; do
  [ -f "$main_rs" ] || continue
  dir=$(dirname "$main_rs")
  [ -f "$dir/lib.rs" ] || bad "$main_rs missing sibling $dir/lib.rs"
  lines=$(wc -l < "$main_rs" | tr -d ' ')
  [ "$lines" -le 80 ] || bad "$main_rs has ${lines} lines (max 80)"
done

for root in src/lib.rs src/main.rs crates/*/src/lib.rs crates/*/src/main.rs; do
  [ -f "$root" ] || continue
  grep -q 'clippy::unwrap_used' "$root" && grep -q 'clippy::expect_used' "$root" \
    || bad "$root missing #![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]"
done

for crate in native-tls openssl-sys; do
  [ "$crate" = "openssl-sys" ] && [ "${FFI_ALLOW_OPENSSL:-0}" = "1" ] && continue
  tree_out=$(cargo tree --workspace -e normal,build,dev -i "$crate" 2>/dev/null || true)
  [ -z "$tree_out" ] || { echo "$tree_out"; bad "$crate in dependency graph (use reqwest rustls)"; }
done

sleep_hits=$(find . -maxdepth 6 -path './target' -prune -o -type f -name '*.rs' -print | awk '
  {
    is_integ = ($0 ~ /(^|\/)tests\//)
    in_cfg_test = 0; brace = 0; has_import = 0; pending_cfg = 0; n = 0
    while ((getline line < $0) > 0) {
      n++
      if (line ~ /^[[:space:]]*\/\//) continue
      if (line ~ /use[[:space:]]+(tokio::time|std::thread)::(\{[^}]*sleep|sleep)/) has_import = 1
      if (!is_integ) {
        if (line ~ /#\[cfg\(test\)\]/) pending_cfg = 1
        if (pending_cfg && line ~ /\{/) { in_cfg_test = 1; pending_cfg = 0; brace = 0 }
      }
      if (in_cfg_test) {
        t = line; brace += gsub(/\{/, "{", t) - gsub(/\}/, "}", t)
        if (brace <= 0) in_cfg_test = 0
      }
      if (is_integ || in_cfg_test) {
        if (line ~ /(tokio::time|std::thread|thread)::sleep/ || (has_import && line ~ /(^|[^[:alnum:]_])sleep[[:space:]]*\(/)) {
          print $0 ":" n ":" line
        }
      }
    }
    close($0)
  }
')
[ -z "$sleep_hits" ] || { echo "$sleep_hits"; bad "sleep in tests (use tokio::time::pause/advance or channels)"; }

none "DDL in Rust source" grep -rniE '(create|alter|drop) +(unique +)?(table|index)' --include='*.rs' --exclude-dir=target src/ crates/*/src/

[ "$fail" = 0 ] && echo "GATE PASS"
exit "$fail"
EOF
```

- **Pass bar**: `GATE PASS` with `cargo fmt`, `cargo clippy --all-targets -- -D warnings`, `cargo llvm-cov --all-targets --show-missing-lines --fail-under-lines 95`, and all static checks green.
- **Reaching >= 95% cleanly**: Keep `src/main.rs` tiny (uncovered unless spawned) and test `serve(listener, state, shutdown_rx)` in-process via `tokio::sync::oneshot`. Avoid untestable dead branches (such as `LockPoisoned` error variants or redundant post-parse checks already guaranteed by the parser). Cover `config`/`model` validation errors, `routes` status mappings, `clients` timeout/transport/non-2xx failures (against a `127.0.0.1:0` stub), and `store` conflict/not-found/concurrency paths.
- **Hermetic Axum route test pattern (`tower::ServiceExt::oneshot`)**:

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
```

## Invariants

- **Error Boundaries (`thiserror` + `anyhow`)**: Library/domain modules return typed enums via `thiserror::Error` with explicit `#[from]` or context variants; propagate fallible builders (e.g., `reqwest::Client::builder()...build()?`) with `?`; reserve `anyhow::Result` strictly for `src/main.rs` and CLI entrypoints.
- **TLS & Cryptography**: Configure `reqwest` with `default-features = false` and rustls (`"rustls"` on `0.13+`, `"rustls-tls"` on `0.12`, plus `"json"` when needed) — never `native-tls` or `openssl-sys` unless a C FFI dependency strictly requires it (set `FFI_ALLOW_OPENSSL=1` when running the gate). Wrap secrets in `zeroize::Zeroizing` and compare webhook/HMAC signatures with `subtle::ConstantTimeEq`.
- **Observability**: Initialize `tracing_subscriber` once at startup with `EnvFilter` and structured fields; instrument async spans with `#[tracing::instrument(skip(state, secret))]` and omit target URLs that may carry embedded credentials from error logs.
- **Graceful Shutdown**: Expose `serve(listener, state, shutdown)` from `src/lib.rs` using `axum::serve(listener, app).with_graceful_shutdown(shutdown)` with a bounded drain deadline so stalled peers cannot hang exit. In `shutdown_signal()`, listen for both `Ctrl+C` (`SIGINT`) and `SIGTERM` (`tokio::signal::unix::SignalKind::terminate()`).
