#!/usr/bin/env node
"use strict";

const { spawn } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");

const SANITIZED_ENV_KEYS = [
  "INFISICAL_TOKEN",
  "INFISICAL_UNIVERSAL_AUTH_CLIENT_ID",
  "INFISICAL_UNIVERSAL_AUTH_CLIENT_SECRET",
  "INFISICAL_PROJECT_ID",
  "INFISICAL_ENABLED_TOOLS",
];

function isNonEmptyFile(filePath, statSync = fs.statSync) {
  try {
    const st = statSync(filePath);
    return st.isFile() && st.size > 0;
  } catch (_) {
    return false;
  }
}

function resolveConfigPath(env = process.env, statSync = fs.statSync) {
  const primary = env.CONFIG_PATH || "/local/config.yaml";
  if (isNonEmptyFile(primary, statSync)) {
    return primary;
  }
  const fallback = "/config/config.yaml";
  if (isNonEmptyFile(fallback, statSync)) {
    return fallback;
  }
  throw new Error(
    `config file is missing or empty (checked ${primary} and ${fallback})`
  );
}

function stripQuotes(value) {
  let v = value.trim();
  if (
    (v.startsWith('"') && v.endsWith('"')) ||
    (v.startsWith("'") && v.endsWith("'"))
  ) {
    v = v.slice(1, -1);
  }
  return v.trim();
}

function parseSimpleYaml(content) {
  const result = {};
  for (const rawLine of String(content).split(/\r?\n/)) {
    const trimmed = rawLine.trim();
    if (!trimmed || trimmed.startsWith("#")) {
      continue;
    }
    const colonIdx = trimmed.indexOf(":");
    if (colonIdx === -1) {
      continue;
    }
    const key = trimmed.slice(0, colonIdx).trim();
    if (!key) {
      continue;
    }
    const val = stripQuotes(trimmed.slice(colonIdx + 1));
    result[key] = val;
  }
  return result;
}

function sanitizeEnv(env, config = {}) {
  if (config.infisical_host_url) {
    env.INFISICAL_HOST_URL = config.infisical_host_url;
  }
  if (config.auth_method) {
    env.INFISICAL_AUTH_METHOD = config.auth_method;
  }
  if (config.mask_secret_values) {
    env.INFISICAL_MASK_SECRET_VALUES = config.mask_secret_values;
  }
  for (const key of SANITIZED_ENV_KEYS) {
    const val = env[key];
    if (val === undefined || String(val).trim() === "") {
      delete env[key];
    }
  }
  return env;
}

async function resolveAuth(env, config, fetchImpl = fetch) {
  if (
    env.INFISICAL_UNIVERSAL_AUTH_CLIENT_ID &&
    env.INFISICAL_UNIVERSAL_AUTH_CLIENT_SECRET
  ) {
    env.INFISICAL_AUTH_METHOD = config.auth_method || "universal-auth";
    return { configured: true, mode: "universal-auth" };
  }

  if (env.INFISICAL_TOKEN) {
    env.INFISICAL_AUTH_METHOD = "access-token";
    return { configured: true, mode: "access-token" };
  }

  if (typeof fetchImpl === "function" && config.infisical_host_url) {
    const baseUrl = config.infisical_host_url.replace(/\/+$/, "");
    try {
      const res = await fetchImpl(`${baseUrl}/api/v1/auth/token`, {
        method: "POST",
        signal: AbortSignal.timeout(5000),
      });
      if (res && res.ok) {
        const data = await res.json();
        const token =
          data && typeof data === "object"
            ? String(data.token || data.accessToken || "").trim()
            : "";
        if (token) {
          env.INFISICAL_TOKEN = token;
          env.INFISICAL_AUTH_METHOD = "access-token";
          return { configured: true, mode: "fallback-token" };
        }
      }
    } catch (_) {
      // Ignore fallback auth errors and fall through to standby mode.
    }
  }

  return { configured: false, mode: "standby" };
}

function buildProxyConfig(port) {
  const portStr = String(port);
  return {
    mcpProxy: {
      baseURL: `http://127.0.0.1:${portStr}`,
      addr: `:${portStr}`,
      name: "infisical-mcp",
      version: "1.0.0",
      type: "streamable-http",
      options: {
        panicIfInvalid: true,
        logEnabled: false,
      },
    },
    mcpServers: {
      mcp: {
        command: "infisical-mcp",
        args: [],
      },
    },
  };
}

function spawnWithSignals(cmd, args, env, onCleanup) {
  const child = spawn(cmd, args, { stdio: "inherit", env });
  const forward = (sig) => {
    if (!child.killed) {
      child.kill(sig);
    }
  };
  process.on("SIGTERM", () => forward("SIGTERM"));
  process.on("SIGINT", () => forward("SIGINT"));

  child.on("error", (err) => {
    if (onCleanup) onCleanup();
    console.error(`[infisical-mcp] Failed to start ${cmd}: ${err.message}`);
    process.exit(1);
  });

  child.on("exit", (code, signal) => {
    if (onCleanup) onCleanup();
    if (signal) {
      process.kill(process.pid, signal);
      return;
    }
    process.exit(code === null ? 0 : code);
  });
}

async function main() {
  let configPath;
  try {
    configPath = resolveConfigPath(process.env);
  } catch (err) {
    console.error(`FATAL: ${err.message}`);
    process.exit(1);
  }

  const raw = fs.readFileSync(configPath, "utf8");
  const config = parseSimpleYaml(raw);

  const port = config.port;
  const infHost = config.infisical_host_url;
  if (!port || !infHost) {
    console.error(
      `FATAL: port and infisical_host_url are required in ${configPath}`
    );
    process.exit(1);
  }

  sanitizeEnv(process.env, config);
  const auth = await resolveAuth(process.env, config);

  if (auth.configured) {
    console.log(
      `[infisical-mcp] Credentials detected. Starting mcp-proxy with @infisical/mcp on port ${port}...`
    );
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "infisical-mcp-"));
    const proxyConfigPath = path.join(tmpDir, "mcp-proxy.json");
    fs.writeFileSync(proxyConfigPath, JSON.stringify(buildProxyConfig(port)));
    const cleanup = () => {
      try {
        fs.rmSync(tmpDir, { recursive: true, force: true });
      } catch (_) {}
    };
    spawnWithSignals("mcp-proxy", ["--config", proxyConfigPath], process.env, cleanup);
    return;
  }

  console.log(
    "[infisical-mcp] Notice: Credentials not configured (missing INFISICAL_TOKEN or INFISICAL_UNIVERSAL_AUTH_CLIENT_ID/SECRET)."
  );
  console.log(
    `[infisical-mcp] Running in standby healthcheck mode on port ${port} to prevent container restart loops.`
  );
  process.env.TARGET_PORT = String(port);
  spawnWithSignals(process.execPath, ["/usr/local/bin/standby.js"], process.env);
}

if (require.main === module) {
  main().catch((err) => {
    console.error(`FATAL: ${err && err.message ? err.message : err}`);
    process.exit(1);
  });
}

module.exports = {
  resolveConfigPath,
  parseSimpleYaml,
  sanitizeEnv,
  resolveAuth,
  buildProxyConfig,
};
