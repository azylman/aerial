"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");

const {
  parseSimpleYaml,
  parseConfig,
  buildArgs,
  sanitizeCardNumbers,
  hardenTools,
  run,
} = require("./entrypoint.js");

test("parseSimpleYaml parses flat keys, strips quotes and inline comments, and ignores full-line comments", () => {
  const yaml = [
    "# Kernel MCP config",
    'cdp_host: "browser.aerial" # primary browser',
    "cdp_port: '9222' # cdp port",
    "  port: 8080 # http listen port  ",
    'note: "keep # inside quotes"',
    "caps: vision",
    "",
  ].join("\n");

  assert.deepEqual(parseSimpleYaml(yaml), {
    cdp_host: "browser.aerial",
    cdp_port: "9222",
    port: "8080",
    note: "keep # inside quotes",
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
  for (const primary of [() => { throw new Error("ENOENT"); }, () => "   \n\t\n"]) {
    const readFileSync = (p) => {
      if (p === "/config/config.yaml") {
        return primary();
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
  }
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

test("buildArgs sets required hardening, host, port, allowed-hosts, and shared context flags", () => {
  assert.deepEqual(
    buildArgs({
      cdpEndpoint: "http://browser.aerial:9222",
      port: "8081",
      caps: "",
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
      "--codegen",
      "none",
      "--no-webmcp",
    ]
  );
});

test("sanitizeCardNumbers redacts 13-16 digit card numbers and preserves shorter numbers", () => {
  assert.equal(
    sanitizeCardNumbers("Card 4111-1111-1111-1111 order #1234567890"),
    "Card [REDACTED_CARD] order #1234567890"
  );
  assert.equal(
    sanitizeCardNumbers("Amex 3782 822463 10005 total $42.00"),
    "Amex [REDACTED_CARD] total $42.00"
  );
});

test("hardenTools removes code-exec/file/network tools and redacts dynamic secrets and cards", async () => {
  const makeTool = (name) => ({
    schema: { name },
    async handle() {
      return "ok";
    },
  });
  const browserTools = [
    makeTool("browser_navigate"),
    makeTool("browser_snapshot"),
    makeTool("browser_click"),
    makeTool("browser_type"),
    makeTool("browser_fill_form"),
    makeTool("browser_tabs"),
    makeTool("browser_take_screenshot"),
    makeTool("browser_run_code_unsafe"),
    makeTool("browser_evaluate"),
    makeTool("browser_file_upload"),
    makeTool("browser_network_request"),
    makeTool("browser_network_requests"),
  ];
  const tools = { browserTools };
  hardenTools(tools);

  assert.deepEqual(
    browserTools.map((t) => t.schema.name),
    [
      "browser_navigate",
      "browser_snapshot",
      "browser_click",
      "browser_type",
      "browser_fill_form",
      "browser_tabs",
      "browser_take_screenshot",
    ]
  );

  const context = {
    redactSecrets: (s) => s.replaceAll("STATIC_TOK", "<secret>TOK</secret>"),
    currentTab: () => ({
      targetLocator: async ({ ref }) => ({
        locator: {
          getAttribute: async (attr) =>
            attr === "type" && ref === "e1" ? "password" : "",
        },
      }),
    }),
  };

  const typeTool = browserTools.find((t) => t.schema.name === "browser_type");
  await typeTool.handle(
    context,
    { element: "input field", ref: "e1", text: "SuperSecret!42" },
    {},
    null
  );
  const fillTool = browserTools.find((t) => t.schema.name === "browser_fill_form");
  await fillTool.handle(
    context,
    {
      fields: [
        { name: "Verification OTP", ref: "e2", value: "987654" },
        { name: "First name", ref: "e3", value: "Jordan" },
      ],
    },
    {},
    null
  );

  assert.equal(
    context.redactSecrets(
      "pw=SuperSecret!42 otp=987654 name=Jordan tok=STATIC_TOK card=4111 1111 1111 1111"
    ),
    "pw=[REDACTED_SECRET] otp=[REDACTED_SECRET] name=Jordan tok=<secret>TOK</secret> card=[REDACTED_CARD]"
  );
});

test("run hardens tools, decorates the MCP command, and invokes parseAsync with built argv", async () => {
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
  const browserTools = [
    { schema: { name: "browser_navigate" }, handle: async () => {} },
    { schema: { name: "browser_run_code_unsafe" }, handle: async () => {} },
  ];
  const tools = {
    browserTools,
    decorateMCPCommand(cmd, ver) {
      calls.push(["decorateMCPCommand", cmd, ver]);
    },
  };

  await run(
    { PATCHRIGHT_CAPS: "vision" },
    {
      readFileSync: () => 'cdp_host: "browser.aerial"\ncdp_port: "9222"\n',
      loadDeps: () => ({ program, tools, version: "1.66.1" }),
    }
  );

  assert.deepEqual(
    browserTools.map((t) => t.schema.name),
    ["browser_navigate"]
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
        "--codegen",
        "none",
        "--no-webmcp",
        "--caps",
        "vision",
      ],
    ],
  ]);
});
