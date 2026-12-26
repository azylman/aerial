"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");

const {
  parseSimpleYaml,
  parseConfig,
  buildArgs,
  run,
} = require("./entrypoint.js");

test("parseSimpleYaml parses flat keys, strips quotes, and ignores comments", () => {
  const yaml = [
    "# Kernel MCP config",
    'cdp_host: "browser.aerial"',
    "cdp_port: '9222'",
    "  port: 8080  ",
    "caps: vision",
    "",
  ].join("\n");

  assert.deepEqual(parseSimpleYaml(yaml), {
    cdp_host: "browser.aerial",
    cdp_port: "9222",
    port: "8080",
    caps: "vision",
  });
});

test("parseConfig reads /config/config.yaml before /local/config.yaml", () => {
  const seen = [];
  const readFileSync = (p) => {
    seen.push(p);
    if (p === "/config/config.yaml") {
      return 'cdp_host: "browser.aerial"\ncdp_port: "9222"\n';
    }
    return 'cdp_host: "fallback.aerial"\ncdp_port: "9333"\n';
  };

  const cfg = parseConfig({}, { readFileSync });
  assert.deepEqual(seen, ["/config/config.yaml"]);
  assert.deepEqual(cfg, {
    cdpEndpoint: "http://browser.aerial:9222",
    port: "8080",
    caps: "",
  });
});

test("parseConfig falls back to /local/config.yaml when primary is missing or empty", () => {
  const readFileSync = (p) => {
    if (p === "/config/config.yaml") {
      throw new Error("ENOENT");
    }
    if (p === "/local/config.yaml") {
      return 'cdp_host: "local-browser.aerial"\ncdp_port: "9444"\nport: "9090"\n';
    }
    throw new Error("unexpected path");
  };

  const cfg = parseConfig({}, { readFileSync });
  assert.deepEqual(cfg, {
    cdpEndpoint: "http://local-browser.aerial:9444",
    port: "9090",
    caps: "",
  });
});

test("parseConfig applies env override precedence over YAML values", () => {
  const readFileSync = () =>
    'cdp_host: "yaml-browser.aerial"\ncdp_port: "9222"\nport: "8080"\ncaps: "pdf"\n';

  const hostOverride = parseConfig(
    {
      CDP_HOST: "env-browser.aerial",
      CDP_PORT: "9555",
      PORT: "7070",
      PATCHRIGHT_CAPS: "vision",
    },
    { readFileSync }
  );
  assert.deepEqual(hostOverride, {
    cdpEndpoint: "http://env-browser.aerial:9555",
    port: "7070",
    caps: "vision",
  });

  const endpointOverride = parseConfig(
    {
      CDP_ENDPOINT: "ws://custom-cdp.aerial:9222/devtools/browser/123",
      CDP_HOST: "ignored.aerial",
    },
    { readFileSync }
  );
  assert.equal(
    endpointOverride.cdpEndpoint,
    "ws://custom-cdp.aerial:9222/devtools/browser/123"
  );
});

test("parseConfig throws when no CDP host or endpoint is configured", () => {
  const readFileSync = () => {
    throw new Error("ENOENT");
  };
  assert.throws(
    () => parseConfig({}, { readFileSync }),
    /cdp_host \(or CDP_HOST \/ CDP_ENDPOINT\) is required/
  );
});

test("buildArgs sets required host, port, allowed-hosts, and shared context flags", () => {
  assert.deepEqual(
    buildArgs({
      cdpEndpoint: "http://browser.aerial:9222",
      port: "8080",
      caps: "",
    }),
    [
      "--cdp-endpoint",
      "http://browser.aerial:9222",
      "--host",
      "0.0.0.0",
      "--port",
      "8080",
      "--allowed-hosts",
      "*",
      "--shared-browser-context",
    ]
  );

  assert.deepEqual(
    buildArgs({
      cdpEndpoint: "http://browser.aerial:9222",
      port: "8081",
      caps: "vision,pdf",
    }),
    [
      "--cdp-endpoint",
      "http://browser.aerial:9222",
      "--host",
      "0.0.0.0",
      "--port",
      "8081",
      "--allowed-hosts",
      "*",
      "--shared-browser-context",
      "--caps",
      "vision,pdf",
    ]
  );
});

test("run decorates the MCP command and invokes parseAsync with built argv", async () => {
  const calls = [];
  const command = { kind: "decorated-command" };
  const program = {
    version(v) {
      calls.push(["version", v]);
      return this;
    },
    name(n) {
      calls.push(["name", n]);
      return command;
    },
    async parseAsync(argv) {
      calls.push(["parseAsync", argv]);
    },
  };
  const tools = {
    decorateMCPCommand(cmd, ver) {
      calls.push(["decorateMCPCommand", cmd, ver]);
    },
  };

  const result = await run(
    { PATCHRIGHT_CAPS: "vision" },
    {
      readFileSync: () => 'cdp_host: "browser.aerial"\ncdp_port: "9222"\n',
      loadDeps: () => ({ program, tools, version: "1.66.1" }),
    }
  );

  assert.deepEqual(calls, [
    ["version", "Version 1.66.1"],
    ["name", "Patchright MCP"],
    ["decorateMCPCommand", command, "1.66.1"],
    [
      "parseAsync",
      [
        "node",
        "patchright-mcp",
        "--cdp-endpoint",
        "http://browser.aerial:9222",
        "--host",
        "0.0.0.0",
        "--port",
        "8080",
        "--allowed-hosts",
        "*",
        "--shared-browser-context",
        "--caps",
        "vision",
      ],
    ],
  ]);
  assert.equal(result.config.cdpEndpoint, "http://browser.aerial:9222");
  assert.equal(result.config.port, "8080");
  assert.equal(result.config.caps, "vision");
});
