"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");

const {
  parseSimpleYaml,
  parseConfig,
  buildArgs,
  sanitizeCardNumbers,
  sanitizeSensitiveSnapshotLines,
  resetSensitiveState,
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
  for (const primary of [
    () => {
      throw new Error("ENOENT");
    },
    () => "   \n\t\n",
  ]) {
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

test("sanitizeSensitiveSnapshotLines blanks short CVV/PIN and tracked targets without touching other numbers", () => {
  const snapshot = [
    '- textbox "CVV" [ref=e5]: "123"',
    '- textbox "Enter PIN: " [ref=e6]: 4321',
    '- textbox "input field" [ref=e7]: "987"',
    '- textbox "Quantity" [ref=e8]: "123"',
    '- text: "Order #123 total $123.00"',
  ].join("\n");

  assert.equal(
    sanitizeSensitiveSnapshotLines(snapshot, new Set(["e7"])),
    [
      '- textbox "CVV" [ref=e5]: [REDACTED_SECRET]',
      '- textbox "Enter PIN: " [ref=e6]: [REDACTED_SECRET]',
      '- textbox "input field" [ref=e7]: [REDACTED_SECRET]',
      '- textbox "Quantity" [ref=e8]: "123"',
      '- text: "Order #123 total $123.00"',
    ].join("\n")
  );
});

test("hardenTools uses target schema, shares secrets across sessions, scans DOM autofill, and removes unsafe tools", async () => {
  resetSensitiveState();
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

  const locatorCalls = [];
  const sessionA = {
    redactSecrets: (s) => s.replaceAll("STATIC_TOK", "<secret>TOK</secret>"),
    currentTab: () => ({
      targetLocator: async (params) => {
        locatorCalls.push(params);
        return {
          locator: {
            getAttribute: async (attr) => {
              if (params.target === "e1" && attr === "type") return "password";
              if (params.target === "e4" && attr === "autocomplete")
                return "cc-csc";
              return "";
            },
          },
        };
      },
      page: {
        locator: () => ({
          count: async () => 1,
          nth: () => ({
            inputValue: async () => "AutofillPass#99",
            getAttribute: async (attr) => (attr === "type" ? "password" : ""),
          }),
        }),
      },
    }),
  };

  // Unlabeled browser_type targeting password input (patchright-core elementSchema uses `target`, not `ref`).
  const typeTool = browserTools.find((t) => t.schema.name === "browser_type");
  await typeTool.handle(
    sessionA,
    { target: "e1", text: "SuperSecret!42" },
    {},
    null
  );
  // Short 3-digit CVV identified strictly by autocomplete="cc-csc".
  await typeTool.handle(
    sessionA,
    { element: "input field", target: "e4", text: "456" },
    {},
    null
  );

  assert.deepEqual(locatorCalls, [
    { target: "e1", element: undefined },
    { target: "e4", element: "input field" },
  ]);

  const fillTool = browserTools.find((t) => t.schema.name === "browser_fill_form");
  await fillTool.handle(
    sessionA,
    {
      fields: [
        { name: "Verification OTP", target: "e2", type: "textbox", value: "987654" },
        { name: "First name", target: "e3", type: "textbox", value: "Jordan" },
      ],
    },
    {},
    null
  );

  // Separate session sees secrets typed in sessionA and autofilled DOM values.
  const sessionB = {
    redactSecrets: (s) => s,
    currentTab: () => ({ page: null }),
  };
  const snapshotTool = browserTools.find(
    (t) => t.schema.name === "browser_snapshot"
  );
  await snapshotTool.handle(sessionB, {}, {}, null);

  assert.equal(
    sessionA.redactSecrets(
      [
        '- textbox "input field" [ref=e4]: "456"',
        '- textbox "Quantity" [ref=e9]: "456"',
        "pw=SuperSecret!42 otp=987654 auto=AutofillPass#99 name=Jordan tok=STATIC_TOK card=4111 1111 1111 1111 qty=456",
      ].join("\n")
    ),
    [
      '- textbox "input field" [ref=e4]: [REDACTED_SECRET]',
      '- textbox "Quantity" [ref=e9]: "456"',
      "pw=[REDACTED_SECRET] otp=[REDACTED_SECRET] auto=[REDACTED_SECRET] name=Jordan tok=<secret>TOK</secret> card=[REDACTED_CARD] qty=456",
    ].join("\n")
  );
  assert.equal(
    sessionB.redactSecrets("pw=SuperSecret!42 auto=AutofillPass#99"),
    "pw=[REDACTED_SECRET] auto=[REDACTED_SECRET]"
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
