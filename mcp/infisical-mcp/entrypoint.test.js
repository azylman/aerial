"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const {
  resolveConfigPath,
  parseSimpleYaml,
  sanitizeEnv,
  resolveAuth,
  buildProxyConfig,
} = require("./entrypoint.js");

test("resolveConfigPath prefers non-empty CONFIG_PATH", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "inf-cfg-"));
  const cfg = path.join(dir, "config.yaml");
  fs.writeFileSync(cfg, "port: 4007\n");
  try {
    const resolved = resolveConfigPath({ CONFIG_PATH: cfg });
    assert.equal(resolved, cfg);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("resolveConfigPath falls back to /config/config.yaml when primary is empty or missing", () => {
  const fakeStat = (p) => {
    if (p === "/config/config.yaml") {
      return { isFile: () => true, size: 42 };
    }
    throw new Error("ENOENT");
  };
  assert.equal(resolveConfigPath({ CONFIG_PATH: "/missing.yaml" }, fakeStat), "/config/config.yaml");
});

test("resolveConfigPath throws when neither primary nor fallback exists", () => {
  const fakeStat = () => {
    throw new Error("ENOENT");
  };
  assert.throws(
    () => resolveConfigPath({ CONFIG_PATH: "/missing.yaml" }, fakeStat),
    /config file is missing or empty/
  );
});

test("parseSimpleYaml parses flat keys, strips quotes, and ignores comments", () => {
  const yaml = [
    "# Infisical MCP config",
    "port: '4007'",
    'infisical_host_url: "http://infisical.aerial:8080"',
    "auth_method: universal-auth",
    "  mask_secret_values: true  ",
    "",
  ].join("\n");

  const parsed = parseSimpleYaml(yaml);
  assert.deepEqual(parsed, {
    port: "4007",
    infisical_host_url: "http://infisical.aerial:8080",
    auth_method: "universal-auth",
    mask_secret_values: "true",
  });
});

test("sanitizeEnv sets config vars and strips whitespace-only credential vars", () => {
  const env = {
    INFISICAL_TOKEN: "   ",
    INFISICAL_UNIVERSAL_AUTH_CLIENT_ID: "client-id",
    INFISICAL_UNIVERSAL_AUTH_CLIENT_SECRET: "\t\n",
    INFISICAL_PROJECT_ID: "",
    INFISICAL_ENABLED_TOOLS: "get-secret",
  };

  sanitizeEnv(env, {
    infisical_host_url: "http://infisical.aerial:8080",
    auth_method: "universal-auth",
    mask_secret_values: "true",
  });

  assert.equal(env.INFISICAL_HOST_URL, "http://infisical.aerial:8080");
  assert.equal(env.INFISICAL_AUTH_METHOD, "universal-auth");
  assert.equal(env.INFISICAL_MASK_SECRET_VALUES, "true");
  assert.equal("INFISICAL_TOKEN" in env, false);
  assert.equal(env.INFISICAL_UNIVERSAL_AUTH_CLIENT_ID, "client-id");
  assert.equal("INFISICAL_UNIVERSAL_AUTH_CLIENT_SECRET" in env, false);
  assert.equal("INFISICAL_PROJECT_ID" in env, false);
  assert.equal(env.INFISICAL_ENABLED_TOOLS, "get-secret");
});

test("resolveAuth selects universal-auth when client ID and secret are present", async () => {
  const env = {
    INFISICAL_UNIVERSAL_AUTH_CLIENT_ID: "cid",
    INFISICAL_UNIVERSAL_AUTH_CLIENT_SECRET: "csec",
  };
  const res = await resolveAuth(env, { infisical_host_url: "http://infisical.aerial:8080" });
  assert.deepEqual(res, { configured: true, mode: "universal-auth" });
  assert.equal(env.INFISICAL_AUTH_METHOD, "universal-auth");
});

test("resolveAuth selects access-token when INFISICAL_TOKEN is present", async () => {
  const env = { INFISICAL_TOKEN: "tok-123" };
  const res = await resolveAuth(env, { infisical_host_url: "http://infisical.aerial:8080" });
  assert.deepEqual(res, { configured: true, mode: "access-token" });
  assert.equal(env.INFISICAL_AUTH_METHOD, "access-token");
});

test("resolveAuth fetches fallback token from host when no env credentials exist", async () => {
  const env = {};
  let calledUrl = null;
  let calledMethod = null;
  const mockFetch = async (url, opts) => {
    calledUrl = url;
    calledMethod = opts.method;
    return {
      ok: true,
      json: async () => ({ accessToken: "  fallback-tok  " }),
    };
  };

  const res = await resolveAuth(
    env,
    { infisical_host_url: "http://infisical.aerial:8080/" },
    mockFetch
  );
  assert.equal(calledUrl, "http://infisical.aerial:8080/api/v1/auth/token");
  assert.equal(calledMethod, "POST");
  assert.deepEqual(res, { configured: true, mode: "fallback-token" });
  assert.equal(env.INFISICAL_TOKEN, "fallback-tok");
  assert.equal(env.INFISICAL_AUTH_METHOD, "access-token");
});

test("resolveAuth enters standby when fallback fetch fails", async () => {
  const env = {};
  const mockFetch = async () => {
    throw new Error("connection refused");
  };
  const res = await resolveAuth(
    env,
    { infisical_host_url: "http://infisical.aerial:8080" },
    mockFetch
  );
  assert.deepEqual(res, { configured: false, mode: "standby" });
});

test("buildProxyConfig generates expected mcp-proxy configuration", () => {
  const cfg = buildProxyConfig("4007");
  assert.deepEqual(cfg, {
    mcpProxy: {
      baseURL: "http://127.0.0.1:4007",
      addr: ":4007",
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
  });
});
