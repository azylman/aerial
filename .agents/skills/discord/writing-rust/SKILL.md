---
name: writing-rust
description: MANDATORY — read FIRST before writing, refactoring, hardening, fixing, reviewing, or testing any Rust (.rs, Cargo.toml, Cargo.lock) service, crate, or test suite. Defines Aerial's non-negotiable Rust stack, layout, Docker hygiene, and Completion Gate — load before editing any .rs or Cargo.toml file even if you already explored the workspace.
---

# Writing Rust: Service Architecture & Hermetic Testing

`writing-rust` owns Aerial's Rust service contract and Completion Gate; defer general Rust idioms and style to `rust-best-practices`, `rust-review`, and `rust-port`.

## Non-Negotiable Service Contract

- **Stack**: `tokio` + `axum` + `reqwest` (`default-features = false`, rustls: `"rustls"` on `0.13+`, `"rustls-tls"` on `0.12`, plus `"json"`; zero `native-tls`/`openssl-sys`, or `FFI_ALLOW_OPENSSL=1` for C FFI) + `tracing` / `tracing-subscriber` + `sqlx` (`postgres`, `runtime-tokio`, `tls-rustls` for Postgres).
- **Error boundaries**: Library modules return typed `thiserror::Error` enums (`#[from]` / context variants) and propagate fallible builders (`reqwest::Client::builder()...build()?`) with `?`. Reserve `anyhow::Result` strictly for `src/main.rs` and CLI entrypoints.
- **Layout & shutdown**: Keep `src/main.rs` ultra-thin (`<= 40` lines target, max `80`, no tests): init tracing, load config, bind listener, call `lib::serve`/`run`. Expose `router()`, `serve(listener, state, shutdown)` (`axum::serve(...).with_graceful_shutdown(shutdown)` with a bounded drain deadline), and `shutdown_signal()` (`Ctrl+C`/`SIGINT` + `SIGTERM` via `tokio::signal::unix::SignalKind::terminate()`) from `src/lib.rs`. Keep modules strictly downward (`model`/`config` -> `clients`/`store` -> `service` -> `routes`/`mcp`/`webhook`) so `tests/*.rs` import the crate directly; use a Cargo workspace (`crates/*` + `[workspace.dependencies]`) for multi-binary services.
- **Zero panics in production**: Never call `.unwrap()`/`.expect()` in non-test code; put `#![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]` at the top of `src/lib.rs` and `src/main.rs`. Recover poisoned `std::sync` locks via `.unwrap_or_else(std::sync::PoisonError::into_inner)` (or use `parking_lot` / `tokio::sync`), never hold sync locks across `.await`, and build bind addrs via `SocketAddr::from(([0, 0, 0, 0], port))`.
- **Secrets & tracing**: Wrap secrets in `zeroize::Zeroizing`; compare webhook/HMAC signatures with `subtle::ConstantTimeEq`. Init `tracing_subscriber` once with `EnvFilter` and structured fields; use `#[tracing::instrument(skip(state, secret))]` and never log secrets or URLs that may carry embedded credentials.
- **Declarative schema**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL in `.rs` files; keep schema in `schema.sql` and Atlas migrations.
- **Hermetic tests**: Keep unit tests inline in `#[cfg(test)] mod tests` and integration tests in `tests/*.rs` (no standalone `src/*_test*.rs`). Test Axum routes via `tower::ServiceExt::oneshot` (no TCP ports); bind `127.0.0.1:0` only for outbound HTTP client tests or in-process `serve(..., shutdown_rx)` tests (`tokio::sync::oneshot`). Inject env lookup (`Config::from_env_with(|k| std::env::var(k))`) for parallel `unsafe`-free config tests. Use `tempfile::TempDir`, `tokio::time::pause()` + `advance()` or channels/`Notify` (never `tokio::time::sleep` / `std::thread::sleep`), and zero live network calls.
- **Docker & CI**: Commit `Cargo.lock`; build with multi-stage `cargo-chef` + BuildKit `--mount=type=cache` and copy the release binary into a non-root image (`debian:bookworm-slim`, distroless, or CUDA runtime).

## Completion Gate (Run Before Reporting Done)

Tests are part of every deliverable. Build/test bottom-up, then run from the crate/workspace root after your last edit until it prints `GATE PASS`:

```bash
bash <<'EOF'
set -u; fail=0
bad() { echo "GATE FAIL: $1"; fail=1; }
none() { m=$1; shift; out=$("$@" 2>/dev/null || true); [ -z "$out" ] || { echo "$out"; bad "$m"; }; }

cargo fmt --check || bad "cargo fmt --check failed"
cargo clippy --all-targets -- -D warnings || bad "cargo clippy failed"
if cargo llvm-cov --version >/dev/null 2>&1; then
  cargo llvm-cov --all-targets --show-missing-lines --fail-under-lines 95 || bad "coverage <95% or tests failed"
else
  bad "cargo-llvm-cov missing from toolchain"
fi

for m in src/main.rs crates/*/src/main.rs; do
  [ -f "$m" ] || continue
  d=${m%/main.rs}; [ -f "$d/lib.rs" ] || bad "$m missing sibling $d/lib.rs"
  n=$(wc -l <"$m" | tr -d ' '); [ "$n" -le 80 ] || bad "$m has ${n} lines (max 80)"
done
for r in src/lib.rs src/main.rs crates/*/src/lib.rs crates/*/src/main.rs; do
  [ -f "$r" ] || continue
  grep -q 'clippy::unwrap_used' "$r" && grep -q 'clippy::expect_used' "$r" || bad "$r missing unwrap/expect deny"
done
for c in native-tls openssl-sys; do
  [ "$c" = openssl-sys ] && [ "${FFI_ALLOW_OPENSSL:-0}" = 1 ] && continue
  none "$c in dep graph (use reqwest rustls)" cargo tree --workspace -e normal,build,dev -i "$c"
done

sleep_hits=$(find . -maxdepth 6 -path ./target -prune -o -name '*.rs' -type f -print | awk '
{ f=$0; it=(f~/(^|\/)tests\//); ct=b=imp=p=n=0
  while ((getline l < f) > 0) { n++
    if (l ~ /^[[:space:]]*\/\//) continue
    if (l ~ /use[[:space:]]+(tokio::time|std::thread)::(\{[^}]*sleep|sleep)/) imp=1
    if (!it) {
      if (l ~ /#\[cfg\(test\)\]/) p=1
      if (p && l ~ /\{/) { ct=1; p=0; b=0 } else if (p && l ~ /;/) p=0
    }
    w=ct; if (ct) { t=l; b += gsub(/\{/,"{",t) - gsub(/\}/,"}",t); if (b<=0) ct=0 }
    if ((it || w) && (l ~ /(tokio::time|std::thread|thread)::sleep/ || (imp && l ~ /(^|[^[:alnum:]_])sleep[[:space:]]*\(/))) print f":"n":"l
  } close(f) }')
[ -z "$sleep_hits" ] || { echo "$sleep_hits"; bad "sleep in tests (use tokio::time::pause/advance or channels)"; }

none "DDL in Rust source" grep -rniE '(create|alter|drop) +(unique +)?(table|index)' --include='*.rs' --exclude-dir=target src/ crates/*/src/

[ "$fail" = 0 ] && echo "GATE PASS"; exit "$fail"
EOF
```

- **Reaching >= 95% cleanly**: Avoid untestable dead branches (`LockPoisoned` variants, redundant post-parse checks). Cover `config`/`model` validation errors, `routes` status mappings, `clients` timeout/transport/non-2xx failures, and `store` conflict/not-found/concurrency paths.
- **Hermetic Axum route test**:

```rust
use axum::{body::Body, http::{Request, StatusCode}};
use tower::ServiceExt;

#[tokio::test]
async fn healthz_returns_ok() {
    let app = my_svc::router(my_svc::test_state());
    let res = app.oneshot(Request::builder().uri("/healthz").body(Body::empty()).unwrap()).await.unwrap();
    assert_eq!(res.status(), StatusCode::OK);
}
```
