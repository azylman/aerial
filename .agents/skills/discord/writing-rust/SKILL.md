---
name: writing-rust
description: MANDATORY — read FIRST before writing, refactoring, hardening, fixing, reviewing, or testing any Rust (.rs, Cargo.toml, Cargo.lock) service, crate, or test suite. Defines Aerial's non-negotiable Rust stack, layout, Docker hygiene, and Completion Gate — load before editing any .rs or Cargo.toml file even if you already explored the workspace.
---

# Writing Rust: Service Architecture & Hermetic Testing

Aerial's Rust service contract and Completion Gate. Defer general Rust idioms, ownership, lifetimes, and style to `rust-best-practices`, `rust-review`, and `rust-port`.

## Service Contract

- **Stack & TLS**: `tokio` + `axum` + `reqwest` (`default-features = false`, rustls: `"rustls"` on `0.13+`, `"rustls-tls"` on `0.12`, plus `"json"` when needed; zero `native-tls`/`openssl-sys` — set `FFI_ALLOW_OPENSSL=1` only for C FFI) + `sqlx` (`postgres`, `runtime-tokio`, `tls-rustls`) + `tracing`/`tracing-subscriber`.
- **Errors, Secrets & Logs**: Library modules return typed `thiserror::Error` enums and propagate fallible builders (`Client::builder()...build()?`) with `?`; reserve `anyhow::Result` for `src/main.rs` and CLI entrypoints. Wrap secrets in `zeroize::Zeroizing`; verify HMAC/signatures with `subtle::ConstantTimeEq`. Init `tracing_subscriber` once with `EnvFilter` + structured fields; use `#[tracing::instrument(skip(state, secret))]` and never log secrets or credentialed URLs.
- **Layout & Shutdown**: Keep `src/main.rs` ultra-thin (`<= 40` target, `80` max; no tests: only `init_tracing()`, config load, bind, delegate to `lib::run`/`serve`). From `src/lib.rs`, expose `router()`, `serve(listener, state, shutdown)` (`axum::serve(...).with_graceful_shutdown(shutdown)` + bounded drain deadline), `shutdown_signal()` (`SIGINT` `ctrl_c` + `SIGTERM` `tokio::signal::unix::SignalKind::terminate()`), and downward modules (`model`/`config` -> `clients`/`store` -> `service` -> `routes`/`mcp`/`webhook`). Keep unit tests inline in `#[cfg(test)] mod tests` and integration tests in `tests/*.rs` (no separate test-only `.rs` files under `src/`). Use Cargo workspaces (`crates/*` + `[workspace.dependencies]`) for multi-binary services.
- **Zero Panics in Production**: Zero `.unwrap()`/`.expect()` in non-test code; put `#![cfg_attr(not(test), deny(clippy::unwrap_used, clippy::expect_used))]` at top of `src/lib.rs` and `src/main.rs`. Recover poisoned `std::sync` locks with `.unwrap_or_else(std::sync::PoisonError::into_inner)` (or `parking_lot`/`tokio::sync`), and build bind addresses with `SocketAddr::from(([0, 0, 0, 0], port))`.
- **Declarative Schema Only**: Zero `CREATE`/`ALTER`/`DROP TABLE|INDEX` DDL in any `.rs` file (including `tests/*.rs`); keep schema in `schema.sql` (`include_str!`) and Atlas migrations, and isolate DB tests via per-test `SCHEMA` or transactions.
- **Hermetic Tests (`>= 95%` Lines)**: Always ship tests; build bottom-up (`model`/`config` -> `store`/`clients` -> `service` -> `routes`/`lib`). Test Axum routes via `tower::ServiceExt::oneshot` without binding ports; bind `127.0.0.1:0` only for outbound HTTP client tests (timeout/transport/non-2xx) or `serve(listener, state, shutdown_rx)` via `tokio::sync::oneshot` (no signal-sending crates like `libc`). Inject env lookup (`Config::from_env_with(|k| std::env::var(k))`) for parallel, `unsafe`-free config tests; use `tempfile::TempDir`, `tokio::time::pause()`+`advance()` or channels/`Notify` (never `sleep`), and zero live external network calls. Omit untestable dead branches (`LockPoisoned`, redundant post-parse checks); cover validation, status mappings, client errors, and store conflict/not-found/concurrency paths.
- **Docker & CI**: Commit `Cargo.lock`; use multi-stage `cargo-chef` + BuildKit `--mount=type=cache` into a non-root runtime image (`debian:bookworm-slim`, distroless, or CUDA runtime).

## Completion Gate (Run Before Reporting Rust Work Done)

Run from the crate/workspace root after your final edit; fix every `GATE FAIL` and rerun until `GATE PASS`:

```bash
bash <<'EOF'
set -u
fail=0
bad() { echo "GATE FAIL: $1"; fail=1; }

cargo fmt --check || bad "cargo fmt --check failed"
cargo clippy --all-targets -- -D warnings || bad "cargo clippy failed"
if cargo llvm-cov --version >/dev/null 2>&1; then
  cargo llvm-cov --all-targets --show-missing-lines --fail-under-lines 95 || bad "coverage < 95% or tests failed"
else bad "cargo-llvm-cov missing"; fi

for f in src/main.rs src/lib.rs crates/*/src/main.rs crates/*/src/lib.rs; do
  [ -f "$f" ] || continue
  grep -q 'clippy::unwrap_used' "$f" && grep -q 'clippy::expect_used' "$f" || bad "$f missing unwrap/expect deny"
  case "$f" in */main.rs)
    [ -f "${f%main.rs}lib.rs" ] || bad "$f missing sibling lib.rs"
    n=$(($(wc -l < "$f"))); [ "$n" -le 80 ] || bad "$f has $n lines (max 80)" ;;
  esac
done

for c in native-tls openssl-sys; do
  [ "$c" = openssl-sys ] && [ "${FFI_ALLOW_OPENSSL:-0}" = 1 ] && continue
  out=$(cargo tree --workspace -e normal,build,dev -i "$c" 2>/dev/null || true)
  [ -z "$out" ] || { echo "$out"; bad "$c in dep graph (use rustls)"; }
done

sleep_hits=$(find . -maxdepth 5 -path './target' -prune -o -type f -name '*.rs' -print | awk '{
  integ = ($0 ~ /(^|\/)tests\//); t = 0; b = 0; imp = 0; p = 0; n = 0
  while ((getline l < $0) > 0) {
    n++; if (l ~ /^[ \t]*\/\//) continue
    if (l ~ /use[ \t]+(tokio::time|std::thread)::(\{[^}]*sleep|sleep)/) imp = 1
    if (!integ) {
      if (l ~ /#\[cfg\(test\)\]/) p = 1
      if (p && l ~ /\{/) { t = 1; p = 0; b = 0 } else if (p && l ~ /;/) p = 0
    }
    if ((integ || t) && (l ~ /(tokio::time|std::thread|thread|time)::sleep/ || (imp && l ~ /(^|[^[:alnum:]_])sleep[ \t]*\(/)))
      print $0 ":" n ":" l
    if (t) { s = l; b += gsub(/\{/, "{", s) - gsub(/\}/, "}", s); if (b <= 0) t = 0 }
  }
  close($0)
}')
[ -z "$sleep_hits" ] || { echo "$sleep_hits"; bad "sleep in tests (use tokio::time::pause/advance or channels)"; }

ddl=$(grep -rniE '(create|alter|drop) +(unique +)?(table|index)' --include='*.rs' --exclude-dir=target --exclude-dir=.git . 2>/dev/null || true)
[ -z "$ddl" ] || { echo "$ddl"; bad "DDL in .rs (use schema.sql)"; }

[ "$fail" = 0 ] && echo "GATE PASS"
exit "$fail"
EOF
```
