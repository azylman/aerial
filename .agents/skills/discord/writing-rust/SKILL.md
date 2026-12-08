---
name: writing-rust
description: MANDATORY — read FIRST before writing, refactoring, hardening, fixing, reviewing, or testing any Rust (.rs, Cargo.toml, Cargo.lock) service, crate, or test suite. Defines Aerial's non-negotiable Rust stack, layout, Docker hygiene, and Completion Gate — load before editing any .rs or Cargo.toml file even if you already explored the workspace.
---

# Writing Rust: Service Architecture & Hermetic Testing

`writing-rust` owns Aerial's Rust service contract and Completion Gate. Defer general Rust idioms, ownership, lifetimes, error-handling ergonomics, and style to the pinned community skills (`rust-best-practices`, `rust-review`, `rust-port`).

## Non-Negotiable Checklist

- **2026 standard stack**: `tokio` + `axum` + `reqwest` (`0.13+` `rustls` — zero `native-tls` or OpenSSL) + `tracing` / `tracing-subscriber` + `sqlx` (`postgres` + `runtime-tokio` + `tls-rustls` when Postgres is needed) + `thiserror` for typed domain errors + `anyhow` strictly at the binary/bootstrap boundary + `zeroize` / `subtle` for secrets and constant-time HMAC verification.
- **2026 standard layout**: Thin `src/main.rs` (startup, tracing, wiring, and `SIGTERM`/`SIGINT` graceful shutdown only) + `src/lib.rs` exposing `router()`/`run()` and strictly downward modules (`model`/`config` -> `clients`/`store` -> `service` -> `routes`/`mcp`/`webhook`) so `tests/*.rs` integration tests import the crate directly. Use a Cargo workspace (`crates/*` with `[workspace.dependencies]`) when a service spans multiple binaries.
- **Zero panics in production**: Zero `.unwrap()` or `.expect()` in non-test production code; enforce in `src/lib.rs` and `src/main.rs` with `#![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]`.
- **Declarative `schema.sql` only**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL strings in `.rs` source files; schema lives in `schema.sql` and Atlas migrations.
- **Hermetic testing**: Test Axum routes via `tower::ServiceExt::oneshot` without binding TCP ports; use `tempfile::TempDir` for filesystem tests, `tokio::time::pause()` + `advance()` or channels instead of `tokio::time::sleep` in tests, and zero live external network calls.
- **Docker & CI hygiene**: Commit `Cargo.lock`; build images with multi-stage `cargo-chef` + BuildKit cache mounts (`--mount=type=cache`) and copy the release binary into a non-root runtime image (`debian:bookworm-slim`, distroless, or CUDA runtime as needed).

## Completion Gate (Run Before Reporting Any Rust Work Done)

Applies to every new or changed Rust service or crate. Tests are part of the deliverable even when the request only describes runtime behavior. Run this gate from the crate/workspace root after your last edit; fix every `GATE FAIL` and rerun until it prints `GATE PASS`:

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
  cargo llvm-cov --all-targets --fail-under-lines 95 || bad "coverage below 95% or tests failed"
fi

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
      if (line ~ /use[[:space:]]+tokio::time::(\{[^}]*sleep|sleep)/) has_import = 1
      if (!is_integ) {
        if (line ~ /#\[cfg\(test\)\]/) pending_cfg = 1
        if (pending_cfg && line ~ /\{/) { in_cfg_test = 1; pending_cfg = 0; brace = 0 }
      }
      if (in_cfg_test) {
        t = line; brace += gsub(/\{/, "{", t) - gsub(/\}/, "}", t)
        if (brace <= 0) in_cfg_test = 0
      }
      if (is_integ || in_cfg_test) {
        if (line ~ /tokio::time::sleep/ || (has_import && line ~ /(^|[^[:alnum:]_])sleep[[:space:]]*\(/)) {
          print $0 ":" n ":" line
        }
      }
    }
    close($0)
  }
')
[ -z "$sleep_hits" ] || { echo "$sleep_hits"; bad "tokio::time::sleep in tests"; }

none "DDL in Rust source" grep -rniE '(create|alter|drop) +(unique +)?(table|index)' --include='*.rs' --exclude-dir=target src/ crates/*/src/

[ "$fail" = 0 ] && echo "GATE PASS"
exit "$fail"
EOF
```

- **Pass bar**: `GATE PASS` with `cargo fmt`, `cargo clippy --all-targets -- -D warnings`, `cargo llvm-cov --all-targets --fail-under-lines 95`, and all static checks green.
- **Where missing coverage usually is**: `config`/`model` validation branches, `routes` error responses and status codes, `clients` HTTP/decode failure paths, `store` error handling, and `lib`/`main` bootstrap wiring.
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

- **Error Boundaries (`thiserror` + `anyhow`)**: Library/domain modules return typed enums via `thiserror::Error` with explicit `#[from]` or context variants; only `src/main.rs` (and CLI entrypoints) uses `anyhow::Result` to format top-level startup failures.
- **TLS & Cryptography**: Configure `reqwest` (`0.13+`) with `default-features = false` and `features = ["rustls", "json"]` (never `native-tls` or `openssl-sys` unless a C FFI dependency strictly requires it, in which case set `FFI_ALLOW_OPENSSL=1` when running the gate). Wrap secrets in `zeroize::Zeroizing` and compare webhook/HMAC signatures with `subtle::ConstantTimeEq`.
- **Observability**: Initialize `tracing_subscriber` once in `src/main.rs` with `EnvFilter` and structured fields; instrument async spans with `#[tracing::instrument(skip(state, secret))]` so secrets never reach logs.
- **Graceful Shutdown**: Bind `tokio::net::TcpListener`, pass `axum::serve(listener, app).with_graceful_shutdown(shutdown_signal())`, and listen for both `Ctrl+C` (`SIGINT`) and `SIGTERM` via `tokio::signal::unix`.
