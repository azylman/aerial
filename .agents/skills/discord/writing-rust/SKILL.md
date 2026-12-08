---
name: writing-rust
description: MANDATORY — read FIRST before writing, refactoring, hardening, fixing, reviewing, or testing any Rust (.rs, Cargo.toml, Cargo.lock) service, crate, or test suite. Defines Aerial's non-negotiable Rust stack, layout, Docker hygiene, and Completion Gate — load before editing any .rs or Cargo.toml file even if you already explored the workspace.
---

# Writing Rust

Aerial's Rust service contract and Completion Gate. Defer general idioms, ownership, lifetimes, and style to `rust-best-practices`, `rust-review`, and `rust-port`.

## Service Contract

- **Stack & TLS**: `tokio` + `axum` + `reqwest` (`default-features = false`, `"rustls"` on `0.13+` / `"rustls-tls"` on `0.12`, plus `"json"` if needed — zero `native-tls`/`openssl-sys`; `FFI_ALLOW_OPENSSL=1` only for C FFI) + `sqlx` (`postgres`, `runtime-tokio`, `tls-rustls`) + `tracing` / `tracing-subscriber`.
- **Errors, Secrets & Observability**: Lib modules return `thiserror::Error` enums (propagate fallible builders like `reqwest::Client::builder()...build()?` with `?`); reserve `anyhow::Result` for `src/main.rs`/CLIs. Wrap secrets in `zeroize::Zeroizing`; check HMAC/webhooks with `subtle::ConstantTimeEq`. Init `tracing_subscriber` once with `EnvFilter` + structured fields; `#[tracing::instrument(skip(state, secret))]`, redacting secrets/URLs from logs and `Debug`.
- **Layout & Shutdown**: Keep `src/main.rs` ultra-thin (`<= 40` target, `80` max; no tests: tracing init, config load, bind, delegate to `lib::run`/`serve`). `src/lib.rs` exposes `router()`, `serve(listener, state, shutdown)` (`axum::serve(...).with_graceful_shutdown(shutdown)` with bounded drain), `shutdown_signal()` (`SIGINT` `ctrl_c` + `SIGTERM` `SignalKind::terminate()`), and downward modules (`model`/`config` -> `clients`/`store` -> `service` -> `routes`/`mcp`/`webhook`). Keep unit tests inline in `#[cfg(test)] mod tests`, integration tests in `tests/*.rs` (no separate test-only `.rs` under `src/`). Multi-binary: Cargo workspace (`crates/*`, `[workspace.dependencies]`).
- **Zero Production Panics**: Zero `.unwrap()`/`.expect()` outside tests; add `#![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]` to `src/lib.rs` and `src/main.rs`. Recover `std::sync` locks via `.unwrap_or_else(std::sync::PoisonError::into_inner)` (or `parking_lot`/`tokio::sync`); build listen addrs via `SocketAddr::from(([0, 0, 0, 0], port))`, never `.parse().unwrap()`.
- **Declarative Schema Only**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL in any `.rs` file (including `tests/`); schema lives in `schema.sql` / Atlas migrations. Apply `include_str!("../schema.sql")` and isolate DB tests via per-test schemas (`CREATE`/`DROP SCHEMA`) or `TRUNCATE`.
- **Hermetic Testing (`>= 95%` Lines)**: Tests ship with every change; build/test bottom-up (`model`/`config` -> `store`/`clients` -> `service` -> `routes`/`lib`). Test Axum routes via `tower::ServiceExt::oneshot` without binding ports; bind `127.0.0.1:0` only for outbound HTTP client tests (timeout/transport/non-2xx) or `serve(listener, state, shutdown_rx)` via `tokio::sync::oneshot` (no `libc`/signal crates). Inject env lookup (`Config::from_env_with(|k| std::env::var(k))`) for parallel, `unsafe`-free config tests; use `tempfile::TempDir`, `tokio::time::pause()` + `advance()` or channels/`Notify` (never `tokio::time::sleep` / `std::thread::sleep`), and zero live network calls. Avoid untestable dead branches (`LockPoisoned` variants, redundant checks); cover validation, status mappings, client errors, and store conflict/not-found/concurrency paths.
- **Docker & CI**: Commit `Cargo.lock`; build with multi-stage `cargo-chef` + `--mount=type=cache` and copy the release binary into a non-root image (`debian:bookworm-slim`, distroless, or CUDA).

## Completion Gate

Run from the crate/workspace root after your final edit; fix every `GATE FAIL` and rerun until `GATE PASS`:

```bash
bash <<'EOF'
set -u
fail=0
bad() { echo "GATE FAIL: $1"; fail=1; }

cargo fmt --check || bad "cargo fmt --check failed"
cargo clippy --all-targets -- -D warnings || bad "cargo clippy failed"
if ! cargo llvm-cov --version >/dev/null 2>&1; then
  bad "cargo-llvm-cov missing"
else
  cargo llvm-cov --all-targets --show-missing-lines --fail-under-lines 95 || bad "coverage < 95% or tests failed"
fi

for m in src/main.rs crates/*/src/main.rs; do
  [ -f "$m" ] || continue
  [ -f "${m%main.rs}lib.rs" ] || bad "$m missing sibling lib.rs"
  n=$(wc -l < "$m")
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

sleep_hits=$(find . -maxdepth 5 -path ./target -prune -o -type f -name '*.rs' -print | awk '{
  i=($0~/(^|\/)tests\//); t=b=imp=p=n=0
  while((getline l<$0)>0){
    n++; if(l~/^[ \t]*\/\//) continue
    if(l~/use[ \t]+(tokio::time|std::thread)::(\{[^}]*sleep|sleep)/) imp=1
    if(!i && !t){ if(l~/#\[(cfg\(test\)|test|tokio::test)/) p=1; if(p&&l~/\{/){t=1;p=b=0} else if(p&&l~/;/) p=0 }
    if((i||t)&&(l~/(time|thread)::sleep/||(imp&&l~/(^|[^[:alnum:]_])sleep[ \t]*\(/))) print $0":"n":"l
    if(t){ s=l; b+=gsub(/\{/,"{",s)-gsub(/\}/,"}",s); if(b<=0) t=0 }
  }
  close($0)
}')
[ -z "$sleep_hits" ] || { echo "$sleep_hits"; bad "sleep in tests (use tokio::time::pause/advance or channels)"; }

ddl=$(grep -rniE '(create|alter|drop) +(unique +|temp(orary)? +)?(table|index)' --include='*.rs' --exclude-dir=target . 2>/dev/null || true)
[ -z "$ddl" ] || { echo "$ddl"; bad "inline DDL in .rs (use schema.sql)"; }

[ "$fail" = 0 ] && echo "GATE PASS"
exit "$fail"
EOF
```
