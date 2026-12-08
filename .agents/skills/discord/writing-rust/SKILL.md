---
name: writing-rust
description: MANDATORY — read FIRST before writing, refactoring, hardening, fixing, reviewing, or testing any Rust (.rs, Cargo.toml, Cargo.lock) service, crate, or test suite. Defines Aerial's non-negotiable Rust stack, layout, Docker hygiene, and Completion Gate — load before editing any .rs or Cargo.toml file even if you already explored the workspace.
---

# Writing Rust: Service Architecture & Hermetic Testing

Aerial's Rust service contract and Completion Gate. Defer general Rust idioms, ownership, lifetimes, and style to `rust-best-practices`, `rust-review`, and `rust-port`.

## Service Contract

- **Stack & TLS**: `tokio` + `axum` + `reqwest` (`default-features = false`, rustls: `"rustls"` on `0.13+`, `"rustls-tls"` on `0.12`, plus `"json"` when needed — zero `native-tls`/`openssl-sys`; set `FFI_ALLOW_OPENSSL=1` only if C FFI requires OpenSSL) + `sqlx` (`postgres`, `runtime-tokio`, `tls-rustls`) + `tracing` / `tracing-subscriber`.
- **Errors, Secrets & Observability**: Library modules return typed `thiserror::Error` enums (propagate fallible builders like `reqwest::Client::builder()...build()?` with `?`); reserve `anyhow::Result` for `src/main.rs` and CLI entrypoints. Wrap secrets in `zeroize::Zeroizing`; verify HMAC/webhook signatures with `subtle::ConstantTimeEq`. Init `tracing_subscriber` once at startup with `EnvFilter` + structured fields; use `#[tracing::instrument(skip(state, secret))]` and omit secrets or URLs with credentials from logs.
- **Layout & Graceful Shutdown**: Keep `src/main.rs` ultra-thin (`<= 40` target, `80` max; no tests: only `init_tracing()`, config load, bind, delegate to `lib::run`/`serve`). From `src/lib.rs`, expose `router()`, `serve(listener, state, shutdown)` via `axum::serve(...).with_graceful_shutdown(shutdown)` with a bounded drain deadline, `shutdown_signal()` handling `SIGINT` (`ctrl_c`) + `SIGTERM` (`tokio::signal::unix::SignalKind::terminate()`), and strictly downward modules (`model`/`config` -> `clients`/`store` -> `service` -> `routes`/`mcp`/`webhook`). Put unit tests inline in `#[cfg(test)] mod tests` and integration tests in `tests/*.rs` (no separate test-only `.rs` files under `src/`). Use a Cargo workspace (`crates/*` + `[workspace.dependencies]`) for multi-binary services.
- **Zero Panics in Production**: Zero `.unwrap()` / `.expect()` in non-test code; put `#![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]` at the top of `src/lib.rs` and `src/main.rs`. Recover poisoned `std::sync` locks with `.unwrap_or_else(std::sync::PoisonError::into_inner)` (or use `parking_lot` / `tokio::sync`), and build listen addresses via `SocketAddr::from(([0, 0, 0, 0], port))` instead of `.parse().unwrap()`.
- **Declarative Schema Only**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL in `.rs` files; schema lives in `schema.sql` and Atlas migrations.
- **Hermetic Testing (`>= 95%` Lines)**: Tests are always part of the deliverable. Build and test bottom-up (`model`/`config` -> `store`/`clients` -> `service` -> `routes`/`lib`). Test Axum routes in-process via `tower::ServiceExt::oneshot` (`router(state).oneshot(Request::builder().uri("/healthz").body(Body::empty()).unwrap()).await`) without binding ports; bind `127.0.0.1:0` only for outbound HTTP client tests (timeout/transport/non-2xx) or `serve(listener, state, shutdown_rx)` via `tokio::sync::oneshot` (no signal-sending crates like `libc`). Inject env lookup (`Config::from_env_with(|k| std::env::var(k))`) for parallel, `unsafe`-free config tests; use `tempfile::TempDir`, `tokio::time::pause()` + `advance()` or channels/`Notify` instead of `tokio::time::sleep` / `std::thread::sleep`, and zero live external network calls. Skip untestable dead branches (e.g., `LockPoisoned` error variants, redundant post-parse checks) and cover validation errors, status mappings, client failures, and store conflict/not-found/concurrency paths.
- **Docker & CI Hygiene**: Commit `Cargo.lock`; use multi-stage `cargo-chef` + BuildKit cache mounts (`--mount=type=cache`) and copy the release binary into a non-root runtime image (`debian:bookworm-slim`, distroless, or CUDA runtime).

## Completion Gate (Run Before Reporting Any Rust Work Done)

Run from the crate/workspace root after your final edit on any new or changed Rust service/crate; fix every `GATE FAIL` and rerun until it prints `GATE PASS`:

```bash
bash <<'EOF'
set -u
fail=0
bad() { echo "GATE FAIL: $1"; fail=1; }

cargo fmt --check || bad "cargo fmt --check failed"
cargo clippy --all-targets -- -D warnings || bad "cargo clippy failed"
if ! cargo llvm-cov --version >/dev/null 2>&1; then
  bad "cargo-llvm-cov missing from toolchain"
else
  cargo llvm-cov --all-targets --show-missing-lines --fail-under-lines 95 || bad "coverage < 95% or tests failed"
fi

for m in src/main.rs crates/*/src/main.rs; do
  [ -f "$m" ] || continue
  [ -f "$(dirname "$m")/lib.rs" ] || bad "$m missing sibling lib.rs"
  n=$(wc -l < "$m" | tr -d ' ')
  [ "$n" -le 80 ] || bad "$m has $n lines (max 80)"
done

for r in src/lib.rs src/main.rs crates/*/src/lib.rs crates/*/src/main.rs; do
  [ -f "$r" ] || continue
  grep -q 'clippy::unwrap_used' "$r" && grep -q 'clippy::expect_used' "$r" \
    || bad "$r missing #![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]"
done

for c in native-tls openssl-sys; do
  [ "$c" = openssl-sys ] && [ "${FFI_ALLOW_OPENSSL:-0}" = 1 ] && continue
  out=$(cargo tree --workspace -e normal,build,dev -i "$c" 2>/dev/null || true)
  [ -z "$out" ] || { echo "$out"; bad "$c in dep graph (use reqwest rustls)"; }
done

sleep_hits=$(find . -maxdepth 5 -path './target' -prune -o -type f -name '*.rs' -print | awk '{
  integ = ($0 ~ /(^|\/)tests\//); t = 0; b = 0; imp = 0; p = 0; n = 0
  while ((getline l < $0) > 0) {
    n++; if (l ~ /^[[:space:]]*\/\//) continue
    if (l ~ /use[[:space:]]+(tokio::time|std::thread)::(\{[^}]*sleep|sleep)/) imp = 1
    if (!integ) {
      if (l ~ /#\[cfg\(test\)\]/) p = 1
      if (p && l ~ /\{/) { t = 1; p = 0; b = 0 }
      else if (p && l ~ /;/) p = 0
    }
    if ((integ || t) && (l ~ /(tokio::time|std::thread|thread)::sleep/ || (imp && l ~ /(^|[^[:alnum:]_])sleep[[:space:]]*\(/)))
      print $0 ":" n ":" l
    if (t) { s = l; b += gsub(/\{/, "{", s) - gsub(/\}/, "}", s); if (b <= 0) t = 0 }
  }
  close($0)
}')
[ -z "$sleep_hits" ] || { echo "$sleep_hits"; bad "sleep in tests (use tokio::time::pause/advance or channels)"; }

ddl=$(grep -rniE '(create|alter|drop) +(unique +)?(table|index)' --include='*.rs' --exclude-dir=target src/ crates/*/src/ 2>/dev/null || true)
[ -z "$ddl" ] || { echo "$ddl"; bad "DDL in Rust source"; }

[ "$fail" = 0 ] && echo "GATE PASS"
exit "$fail"
EOF
```
