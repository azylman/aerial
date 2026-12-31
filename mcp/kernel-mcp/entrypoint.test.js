"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");

const {
  MAX_UPLOAD_TOTAL_BYTES,
  parseSimpleYaml,
  parseConfig,
  buildArgs,
  sanitizeCardNumbers,
  sanitizeSensitiveSnapshotLines,
  resetSensitiveState,
  decodeUploadFiles,
  hardenTools,
  isTransientCdpError,
  installCdpRetry,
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
    "- 'textbox \"Enter PIN: \" [ref=e10]': \"5678\"",
    '- textbox "CVV" [ref=e11]: 12]3',
    '- textbox "Security code" [ref=e12]: "98]76"',
    '- textbox "CVV" [ref=e13]:',
    "  - /placeholder: 3 digits",
    '  - text: "321"',
    "- 'textbox \"PIN: \" [ref=e14]':",
    "  - /placeholder: 4 digits",
    "  - text: 4321",
    '- textbox "input field" [ref=e7]:',
    "  - /placeholder: Code",
    '  - text: "987"',
    '- textbox "Empty CVV" [ref=e15]:',
    "  - /placeholder: 3 digits",
    '  - text: ""',
    '- textbox "Order [ref=e7]" [ref=e16]: "987"',
    '- textbox "Quantity" [ref=e8]:',
    "  - /placeholder: Enter quantity",
    '  - text: "123"',
    '- text: "Order #123 total $123.00"',
  ].join("\n");

  assert.equal(
    sanitizeSensitiveSnapshotLines(snapshot, new Set(["e7"])),
    [
      '- textbox "CVV" [ref=e5]: [REDACTED_SECRET]',
      '- textbox "Enter PIN: " [ref=e6]: [REDACTED_SECRET]',
      "- 'textbox \"Enter PIN: \" [ref=e10]': [REDACTED_SECRET]",
      '- textbox "CVV" [ref=e11]: [REDACTED_SECRET]',
      '- textbox "Security code" [ref=e12]: [REDACTED_SECRET]',
      '- textbox "CVV" [ref=e13]:',
      "  - /placeholder: 3 digits",
      "  - text: [REDACTED_SECRET]",
      "- 'textbox \"PIN: \" [ref=e14]':",
      "  - /placeholder: 4 digits",
      "  - text: [REDACTED_SECRET]",
      '- textbox "input field" [ref=e7]:',
      "  - /placeholder: Code",
      "  - text: [REDACTED_SECRET]",
      '- textbox "Empty CVV" [ref=e15]:',
      "  - /placeholder: 3 digits",
      '  - text: ""',
      '- textbox "Order [ref=e7]" [ref=e16]: "987"',
      '- textbox "Quantity" [ref=e8]:',
      "  - /placeholder: Enter quantity",
      '  - text: "123"',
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
      "browser_file_upload",
    ]
  );

  const sessionA = {
    redactSecrets: (s) => s.replaceAll("STATIC_TOK", "<secret>TOK</secret>"),
    currentTab: () => ({
      targetLocator: async (params) => ({
        locator: {
          getAttribute: async (attr) => {
            if (params.target === "e1" && attr === "type") return "password";
            if (params.target === "e4" && attr === "autocomplete")
              return "cc-csc";
            return "";
          },
        },
      }),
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

test("hardenTools skips page probes while a dialog or file chooser is open and resumes after dismissal", async () => {
  resetSensitiveState();
  const modalStates = [];
  let locatorCalls = 0;
  let targetLocatorCalls = 0;

  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        modalStates.push({ type: "dialog", description: '"confirm" dialog' });
        return "dialog-opened";
      },
    },
    {
      schema: { name: "browser_type" },
      async handle() {
        return "blocked-by-modal";
      },
    },
    {
      schema: { name: "browser_handle_dialog" },
      async handle() {
        modalStates.length = 0;
        return "dialog-dismissed";
      },
    },
  ];
  hardenTools({ browserTools }, { domScanTimeoutMs: 50 });

  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => modalStates,
      targetLocator: async () => {
        targetLocatorCalls += 1;
        return { locator: { getAttribute: async () => "password" } };
      },
      page: {
        locator: () => {
          locatorCalls += 1;
          return {
            // Would hang forever if invoked while dialog is open.
            count: () =>
              modalStates.length > 0 ? new Promise(() => {}) : Promise.resolve(1),
            nth: () => ({
              inputValue: async () => "AfterDialogPass!1",
              getAttribute: async (attr) => (attr === "type" ? "password" : ""),
            }),
          };
        },
      },
    }),
  };

  const clickTool = browserTools.find((t) => t.schema.name === "browser_click");
  const clickResult = await clickTool.handle(context, { target: "e1" }, {}, null);
  assert.equal(clickResult, "dialog-opened");
  assert.equal(locatorCalls, 0);
  targetLocatorCalls = 0;

  // While dialog is pending, pre-action target probing is skipped too.
  const typeTool = browserTools.find((t) => t.schema.name === "browser_type");
  await typeTool.handle(
    context,
    { target: "e2", text: "BlockedSecret!99" },
    {},
    null
  );
  assert.equal(targetLocatorCalls, 0);
  assert.equal(locatorCalls, 0);

  // File chooser modal state also skips DOM probing.
  modalStates.length = 0;
  modalStates.push({ type: "fileChooser", description: "File chooser" });
  await typeTool.handle(context, { target: "e2", text: "FileSecret!99" }, {}, null);
  assert.equal(targetLocatorCalls, 0);
  assert.equal(locatorCalls, 0);

  // Dismissing the dialog allows DOM scanning to resume.
  const dialogTool = browserTools.find(
    (t) => t.schema.name === "browser_handle_dialog"
  );
  assert.equal(
    await dialogTool.handle(context, { accept: true }, {}, null),
    "dialog-dismissed"
  );
  assert.equal(locatorCalls, 1);
  assert.equal(
    context.redactSecrets("pw=AfterDialogPass!1 blocked=BlockedSecret!99"),
    "pw=[REDACTED_SECRET] blocked=BlockedSecret!99"
  );
});

test("hardenTools bounds hung DOM scans with a hard timeout", async () => {
  resetSensitiveState();
  const browserTools = [
    {
      schema: { name: "browser_snapshot" },
      async handle() {
        return "snapshot-ok";
      },
    },
  ];
  hardenTools({ browserTools }, { domScanTimeoutMs: 40 });

  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      page: {
        locator: () => ({
          count: () => new Promise(() => {}),
        }),
      },
    }),
  };

  const started = Date.now();
  const res = await browserTools[0].handle(context, {}, {}, null);
  const elapsed = Date.now() - started;
  assert.equal(res, "snapshot-ok");
  assert.ok(elapsed < 500, `expected timeout < 500ms, got ${elapsed}ms`);
});

test("decodeUploadFiles decodes valid payloads, sanitizes filenames, and infers MIME types", () => {
  const pngBytes = Buffer.from([0x89, 0x50, 0x4e, 0x47]);
  const txtBytes = Buffer.from("hello world", "utf8");
  const payloads = decodeUploadFiles([
    {
      name: "../../tmp/photo.PNG",
      contentBase64: pngBytes.toString("base64"),
    },
    {
      name: "C:\\Users\\alice\\notes.unknownext",
      contentBase64: txtBytes.toString("base64"),
    },
    {
      name: "data.csv",
      mimeType: "text/csv; charset=utf-8",
      contentBase64: Buffer.from("a,b\n1,2\n").toString("base64"),
    },
  ]);

  assert.equal(payloads.length, 3);
  assert.equal(payloads[0].name, "photo.PNG");
  assert.equal(payloads[0].mimeType, "image/png");
  assert.deepEqual(payloads[0].buffer, pngBytes);
  assert.equal(payloads[1].name, "notes.unknownext");
  assert.equal(payloads[1].mimeType, "application/octet-stream");
  assert.deepEqual(payloads[1].buffer, txtBytes);
  assert.equal(payloads[2].name, "data.csv");
  assert.equal(payloads[2].mimeType, "text/csv; charset=utf-8");
});

test("decodeUploadFiles rejects invalid arrays, filenames, base64, and oversized totals", () => {
  assert.throws(() => decodeUploadFiles("nope"), /files must be an array/);
  assert.throws(() => decodeUploadFiles([null]), /expected object/);
  assert.throws(() => decodeUploadFiles([{ name: 42, contentBase64: "" }]), /name must be a string/);
  for (const badName of ["", "   ", ".", "..", "/", "dir/.", "dir/..", "a\0b.png"]) {
    assert.throws(
      () => decodeUploadFiles([{ name: badName, contentBase64: "YQ==" }]),
      /invalid filename/
    );
  }
  assert.throws(
    () => decodeUploadFiles([{ name: "a.txt", contentBase64: 123 }]),
    /contentBase64 must be a string/
  );
  for (const badB64 of ["!!!", "YQ=", "YQ==\n", "YQ ==", "AB=="]) {
    assert.throws(
      () => decodeUploadFiles([{ name: "a.txt", contentBase64: badB64 }]),
      /not valid base64/
    );
  }
  const over = Buffer.alloc(MAX_UPLOAD_TOTAL_BYTES + 1, 0x41).toString("base64");
  assert.throws(
    () => decodeUploadFiles([{ name: "big.bin", contentBase64: over }]),
    /exceeds maximum of 2621440 bytes/
  );
  const half = Buffer.alloc(Math.floor(MAX_UPLOAD_TOTAL_BYTES / 2) + 1, 0x42).toString("base64");
  assert.throws(
    () =>
      decodeUploadFiles([
        { name: "part1.bin", contentBase64: half },
        { name: "part2.bin", contentBase64: half },
      ]),
    /exceeds maximum of 2621440 bytes/
  );
  assert.throws(
    () => decodeUploadFiles([{ name: "a.txt", mimeType: 99, contentBase64: "YQ==" }]),
    /mimeType must be a string/
  );
});

function makeFakeZod() {
  const mk = (kind, extra = {}) => ({
    kind,
    ...extra,
    min(n) {
      return { ...this, minLength: n };
    },
    optional() {
      return { ...this, isOptional: true };
    },
    describe(d) {
      return { ...this, description: d };
    },
  });
  return {
    string: () => mk("string"),
    boolean: () => mk("boolean"),
    array: (item) => mk("array", { item }),
    object: (shape) => ({
      kind: "object",
      shape,
      extend(more) {
        return { kind: "object", shape: { ...shape, ...more } };
      },
    }),
  };
}

function makeUploadHarness({ initialModalStates = [], onSetFiles } = {}) {
  const modalStates = [...initialModalStates];
  const calls = {
    errors: [],
    includeSnapshot: 0,
    cleared: [],
    restored: [],
    setFilesArgs: [],
  };
  const tab = {
    modalStates: () => modalStates,
    clearModalState: (state) => {
      calls.cleared.push(state);
      const idx = modalStates.indexOf(state);
      if (idx !== -1) modalStates.splice(idx, 1);
    },
    setModalState: (state) => {
      calls.restored.push(state);
      modalStates.push(state);
    },
    waitForCompletion: async (fn) => fn(),
  };
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => tab,
    ensureTab: async () => tab,
  };
  const response = {
    addError: (msg) => calls.errors.push(msg),
    setIncludeSnapshot: () => {
      calls.includeSnapshot += 1;
    },
  };
  const zod = makeFakeZod();
  const browserTools = [
    {
      schema: {
        name: "browser_file_upload",
        inputSchema: zod.object({
          paths: zod.array(zod.string()).optional(),
        }),
      },
      async handle() {
        throw new Error("upstream handler must not be called");
      },
    },
  ];
  hardenTools({ browserTools }, { zod });
  const uploadTool = browserTools[0];
  const fileChooser = {
    async setFiles(payloads) {
      calls.setFilesArgs.push(payloads);
      if (onSetFiles) {
        await onSetFiles(payloads);
      }
    },
  };
  return { uploadTool, context, response, modalStates, calls, fileChooser };
}

test("browser_file_upload delivers single and multiple in-band files over CDP and extends inputSchema", async () => {
  const h = makeUploadHarness();
  const modalState = { type: "fileChooser", fileChooser: h.fileChooser };
  h.modalStates.push(modalState);

  assert.ok(h.uploadTool.schema.inputSchema.shape.paths);
  assert.ok(h.uploadTool.schema.inputSchema.shape.files);

  const img = Buffer.from([1, 2, 3, 4]);
  const doc = Buffer.from("%PDF-1.4");
  await h.uploadTool.handle(
    h.context,
    {
      files: [
        { name: "/secret/dir/avatar.png", contentBase64: img.toString("base64") },
        {
          name: "../docs/report.pdf",
          mimeType: "application/pdf",
          contentBase64: doc.toString("base64"),
        },
      ],
    },
    h.response,
    null
  );

  assert.deepEqual(h.calls.errors, []);
  assert.equal(h.calls.includeSnapshot, 1);
  assert.deepEqual(h.calls.cleared, [modalState]);
  assert.equal(h.modalStates.length, 0);
  assert.equal(h.calls.setFilesArgs.length, 1);
  assert.deepEqual(h.calls.setFilesArgs[0], [
    { name: "avatar.png", mimeType: "image/png", buffer: img },
    { name: "report.pdf", mimeType: "application/pdf", buffer: doc },
  ]);
});

test("browser_file_upload rejects raw paths without files and preserves modalState", async () => {
  const h = makeUploadHarness();
  const modalState = { type: "fileChooser", fileChooser: h.fileChooser };
  h.modalStates.push(modalState);

  await h.uploadTool.handle(
    h.context,
    { paths: ["/etc/passwd"] },
    h.response,
    null
  );

  assert.equal(h.calls.errors.length, 1);
  assert.match(h.calls.errors[0], /in-band "files" payloads/);
  assert.equal(h.calls.setFilesArgs.length, 0);
  assert.equal(h.calls.cleared.length, 0);
  assert.equal(h.modalStates.length, 1);
});

test("browser_file_upload rejects invalid or oversized files without clearing modalState", async () => {
  const h = makeUploadHarness();
  const modalState = { type: "fileChooser", fileChooser: h.fileChooser };
  h.modalStates.push(modalState);

  await h.uploadTool.handle(
    h.context,
    { files: [{ name: "bad.png", contentBase64: "not*base64" }] },
    h.response,
    null
  );
  assert.equal(h.calls.errors.length, 1);
  assert.match(h.calls.errors[0], /not valid base64/);
  assert.equal(h.calls.cleared.length, 0);
  assert.equal(h.modalStates.length, 1);

  const over = Buffer.alloc(MAX_UPLOAD_TOTAL_BYTES + 1, 0x78).toString("base64");
  await h.uploadTool.handle(
    h.context,
    { files: [{ name: "huge.bin", contentBase64: over }] },
    h.response,
    null
  );
  assert.equal(h.calls.errors.length, 2);
  assert.match(h.calls.errors[1], /exceeds maximum of 2621440 bytes/);
  assert.equal(h.calls.cleared.length, 0);
  assert.equal(h.modalStates.length, 1);
});

test("browser_file_upload cancels file chooser when files and paths are omitted or empty", async () => {
  for (const params of [{}, { paths: [] }, { files: [] }]) {
    const h = makeUploadHarness();
    const modalState = { type: "fileChooser", fileChooser: h.fileChooser };
    h.modalStates.push(modalState);

    await h.uploadTool.handle(h.context, params, h.response, null);

    assert.deepEqual(h.calls.errors, []);
    assert.equal(h.calls.includeSnapshot, 1);
    assert.deepEqual(h.calls.cleared, [modalState]);
    assert.equal(h.calls.setFilesArgs.length, 0);
    assert.equal(h.modalStates.length, 0);
  }
});

test("browser_file_upload errors when no fileChooser modal state is active or dialog blocks it", async () => {
  const missing = makeUploadHarness();
  await missing.uploadTool.handle(missing.context, {}, missing.response, null);
  assert.equal(missing.calls.errors.length, 1);
  assert.match(missing.calls.errors[0], /related modal state present/);

  const blocked = makeUploadHarness({
    initialModalStates: [{ type: "dialog", description: '"alert" dialog' }],
  });
  await blocked.uploadTool.handle(blocked.context, {}, blocked.response, null);
  assert.equal(blocked.calls.errors.length, 1);
  assert.match(blocked.calls.errors[0], /related modal state present/);

  const mixed = makeUploadHarness();
  mixed.modalStates.push(
    { type: "fileChooser", fileChooser: mixed.fileChooser },
    { type: "dialog", description: '"confirm" dialog' }
  );
  await mixed.uploadTool.handle(mixed.context, {}, mixed.response, null);
  assert.equal(mixed.calls.errors.length, 1);
  assert.match(mixed.calls.errors[0], /does not handle the modal state/);
  assert.equal(mixed.calls.cleared.length, 0);
});

test("browser_file_upload restores modalState when setFiles throws", async () => {
  const h = makeUploadHarness({
    onSetFiles: async () => {
      throw new Error("CDP file chooser detached");
    },
  });
  const modalState = { type: "fileChooser", fileChooser: h.fileChooser };
  h.modalStates.push(modalState);

  await h.uploadTool.handle(
    h.context,
    { files: [{ name: "a.txt", contentBase64: Buffer.from("hi").toString("base64") }] },
    h.response,
    null
  );

  assert.equal(h.calls.errors.length, 1);
  assert.match(h.calls.errors[0], /CDP file chooser detached/);
  assert.deepEqual(h.calls.cleared, [modalState]);
  assert.deepEqual(h.calls.restored, [modalState]);
  assert.deepEqual(h.modalStates, [modalState]);
});

test("isTransientCdpError classifies transient CDP restart errors and rejects non-transient errors", () => {
  const transientCases = [
    new Error(
      "browserType.connectOverCDP: Unexpected status 502 when connecting to http://browser.aerial:9222/json/version/"
    ),
    new Error("HTTP 503 Service Unavailable"),
    new Error("Unexpected server response: 502"),
    new Error("502 Bad Gateway"),
    new Error("503"),
    Object.assign(new Error("connect failed"), { status: 502 }),
    Object.assign(new Error("connect failed"), { statusCode: 503 }),
    Object.assign(new Error("connect failed"), { code: "ECONNREFUSED" }),
    new TypeError("fetch failed", { cause: { code: "ECONNRESET" } }),
    new Error("connect ETIMEDOUT browser.aerial:9222"),
    new Error("socket hang up"),
    new Error("Error during WebSocket handshake: Unexpected response code: 502"),
    new Error("WebSocket was closed before the connection was established"),
    new Error(
      "browserType.connectOverCDP: Target page, context or browser has been closed"
    ),
    new Error("Browser has been closed"),
  ];
  for (const err of transientCases) {
    assert.equal(isTransientCdpError(err), true, `expected transient: ${err}`);
  }

  const nonTransientCases = [
    null,
    undefined,
    new Error("Unexpected status 401"),
    new Error("HTTP 403 Forbidden"),
    new Error("404 Not Found"),
    new Error("WebSocket error: Unexpected server response: 401"),
    new Error("Error during WebSocket handshake: Unexpected response code: 403"),
    Object.assign(new Error("socket hang up"), { status: 401 }),
    Object.assign(new Error("socket hang up"), { statusCode: 403 }),
    Object.assign(new Error("socket hang up"), { status: 404 }),
    Object.assign(new Error("socket hang up"), { code: "ERR_INVALID_URL" }),
    new Error("WebSocket error: Invalid URL: http://[::1"),
    Object.assign(new Error("socket hang up"), {
      name: "AbortError",
    }),
    Object.assign(new Error("socket hang up"), { code: "ABORT_ERR" }),
    new TypeError("socket hang up", { cause: { code: "ABORT_ERR" } }),
    new Error("WebSocket error: request cancelled"),
    new Error("connectOverCDP failed for http://host:5020/json/version"),
    new Error("some 502 unrelated text"),
  ];
  for (const err of nonTransientCases) {
    assert.equal(
      isTransientCdpError(err),
      false,
      `expected non-transient: ${err}`
    );
  }
});

test("installCdpRetry recovers after transient 502, ECONNREFUSED, and closed-browser errors with capped exponential backoff", async () => {
  const failures = [
    new Error("Unexpected status 502 when connecting to browser"),
    Object.assign(new Error("connect ECONNREFUSED browser.aerial:9222"), {
      code: "ECONNREFUSED",
    }),
    new Error("Target page, context or browser has been closed"),
  ];
  let attempts = 0;
  const delays = [];
  const warnings = [];
  const receivedArgs = [];
  let receivedThis = null;
  const fakeBrowser = { kind: "browser" };
  const proto = {
    async connectOverCDP(...args) {
      receivedThis = this;
      receivedArgs.push(args);
      attempts += 1;
      if (attempts <= failures.length) {
        throw failures[attempts - 1];
      }
      return fakeBrowser;
    },
  };

  const returned = installCdpRetry(proto, {
    maxAttempts: 4,
    baseDelayMs: 500,
    maxDelayMs: 1200,
    sleep: async (ms) => delays.push(ms),
    warn: (msg) => warnings.push(msg),
  });
  assert.equal(returned, proto);

  const instance = Object.create(proto);
  const browser = await instance.connectOverCDP("http://browser.aerial:9222", {
    timeout: 5000,
  });

  assert.equal(browser, fakeBrowser);
  assert.equal(receivedThis, instance);
  assert.equal(attempts, 4);
  assert.deepEqual(receivedArgs[0], [
    "http://browser.aerial:9222",
    { timeout: 5000 },
  ]);
  assert.deepEqual(delays, [500, 1000, 1200]);
  assert.equal(warnings.length, 3);
  assert.match(warnings[0], /attempt 1\/4.*500ms.*502/);
  assert.match(warnings[1], /attempt 2\/4.*1000ms.*ECONNREFUSED/);
  assert.match(warnings[2], /attempt 3\/4.*1200ms.*browser has been closed/);
});

test("installCdpRetry rethrows the final error after exhausting maxAttempts", async () => {
  const errors = [
    new Error("HTTP 502 Bad Gateway"),
    new Error("HTTP 503 Service Unavailable"),
    new Error("socket hang up"),
  ];
  let idx = 0;
  const delays = [];
  const warnings = [];
  const proto = {
    async connectOverCDP() {
      const err = errors[idx];
      idx += 1;
      throw err;
    },
  };

  installCdpRetry(proto, {
    maxAttempts: 3,
    baseDelayMs: 250,
    maxDelayMs: 4000,
    sleep: async (ms) => delays.push(ms),
    warn: (msg) => warnings.push(msg),
  });

  await assert.rejects(
    () => proto.connectOverCDP("http://browser.aerial:9222"),
    (err) => err === errors[2]
  );
  assert.equal(idx, 3);
  assert.deepEqual(delays, [250, 500]);
  assert.equal(warnings.length, 2);
});

test("installCdpRetry fails immediately on non-transient errors without sleeping or warning", async () => {
  const err = new Error("Unexpected status 401");
  let attempts = 0;
  const delays = [];
  const warnings = [];
  const proto = {
    async connectOverCDP() {
      attempts += 1;
      throw err;
    },
  };
  installCdpRetry(proto, {
    sleep: async (ms) => delays.push(ms),
    warn: (msg) => warnings.push(msg),
  });

  await assert.rejects(
    () => proto.connectOverCDP("http://browser.aerial:9222"),
    (thrown) => thrown === err
  );
  assert.equal(attempts, 1);
  assert.deepEqual(delays, []);
  assert.deepEqual(warnings, []);
});

test("installCdpRetry is idempotent and does not double-wrap the same prototype", () => {
  const proto = {
    async connectOverCDP() {
      return "ok";
    },
  };

  installCdpRetry(proto);
  const wrappedFn = proto.connectOverCDP;
  installCdpRetry(proto);
  assert.equal(proto.connectOverCDP, wrappedFn);
});

test("installCdpRetry rejects invalid browserTypeProto without connectOverCDP", () => {
  assert.throws(
    () => installCdpRetry(null),
    /browserTypeProto\.connectOverCDP function is required/
  );
  assert.throws(
    () => installCdpRetry({}),
    /browserTypeProto\.connectOverCDP function is required/
  );
});

test("run installs CDP retry wrapper, hardens tools, decorates the MCP command, and invokes parseAsync with built argv", async () => {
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
  const origConnect = async () => "connected";
  const browserTypeProto = { connectOverCDP: origConnect };

  await run(
    { PATCHRIGHT_CAPS: "vision" },
    {
      readFileSync: () => 'cdp_host: "browser.aerial"\ncdp_port: "9222"\n',
      loadDeps: () => ({
        program,
        tools,
        version: "1.66.1",
        browserTypeProto,
      }),
    }
  );

  assert.notEqual(browserTypeProto.connectOverCDP, origConnect);
  assert.equal(
    browserTypeProto.connectOverCDP.name,
    "connectOverCDPWithRetry"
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

function makeTypeHarness(zod) {
  const seen = [];
  const browserTools = [
    {
      schema: { name: "browser_type", inputSchema: zod ? zod.object({}) : undefined },
      async handle(_c, params) {
        seen.push(params);
        return "ok";
      },
    },
    {
      schema: { name: "browser_click", inputSchema: zod ? zod.object({}) : undefined },
      async handle(_c, params) {
        seen.push(params);
        return "ok";
      },
    },
  ];
  hardenTools({ browserTools }, zod ? { zod } : {});
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({ modalStates: () => [{ type: "dialog" }] }),
  };
  return { browserTools, seen, context };
}

test("browser_type defaults slowly to true without mutating params and honors explicit values", async () => {
  resetSensitiveState();
  const { browserTools, seen, context } = makeTypeHarness(makeFakeZod());
  const tool = browserTools[0];
  const input = { target: "e1", text: "hi" };
  await tool.handle(context, input, {}, null);
  assert.equal(seen[0].slowly, true);
  assert.equal("slowly" in input, false);
  await tool.handle(context, { target: "e1", text: "x", slowly: false }, {}, null);
  assert.equal(seen[1].slowly, false);
  await tool.handle(context, { target: "e1", text: "x", slowly: true }, {}, null);
  assert.equal(seen[2].slowly, true);
});

test("browser_type schema gains slowly description; other tools do not", async () => {
  resetSensitiveState();
  const { browserTools, seen, context } = makeTypeHarness(makeFakeZod());
  const slowly = browserTools[0].schema.inputSchema.shape.slowly;
  assert.equal(slowly.kind, "boolean");
  assert.match(slowly.description, /default: true/);
  assert.equal(browserTools[1].schema.inputSchema.shape.slowly, undefined);
  await browserTools[1].handle(context, { target: "e1" }, {}, null);
  assert.equal("slowly" in seen[0], false);
});

test("browser_type defaults to fill for multi-line, long or value-typed input and clears before slow typing", async () => {
  resetSensitiveState();
  const { browserTools, seen, context } = makeTypeHarness(makeFakeZod());
  const events = [];
  let inputType = "text";
  const tool = browserTools[0];
  const orig = tool.handle;
  context.currentTab = () => ({
    modalStates: () => [],
    targetLocator: async () => ({
      locator: {
        getAttribute: async () => inputType,
        fill: async (v) => events.push("fill:" + v),
      },
    }),
    page: { locator: () => ({ count: async () => 0 }) },
  });
  await tool.handle(context, { target: "e1", text: "a\nb" }, {}, null);
  assert.equal(seen[0].slowly, false);
  await tool.handle(context, { target: "e1", text: "x".repeat(501) }, {}, null);
  assert.equal(seen[1].slowly, false);
  assert.deepEqual(events, []);
  await tool.handle(context, { target: "e1", text: "short" }, {}, null);
  assert.equal(seen[2].slowly, true);
  assert.deepEqual(events, ["fill:"]);
  await tool.handle(context, { target: "e1", text: "short", slowly: true }, {}, null);
  assert.deepEqual(events, ["fill:"]);
  inputType = "date";
  await tool.handle(context, { target: "e1", text: "2027-01-05" }, {}, null);
  assert.equal(seen[4].slowly, false);
  assert.deepEqual(events, ["fill:"]);
  void orig;
});

test("browser_type clears the field before the upstream handler runs", async () => {
  resetSensitiveState();
  const events = [];
  const browserTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        events.push("handler");
        return "ok";
      },
    },
  ];
  hardenTools({ browserTools }, {});
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      targetLocator: async () => ({
        locator: { fill: async (v) => events.push("fill:" + v) },
      }),
      page: { locator: () => ({ count: async () => 0 }) },
    }),
  };
  await browserTools[0].handle(context, { target: "e1", text: "hi" }, {}, null);
  assert.deepEqual(events, ["fill:", "handler"]);
});

function makeRandomSeq(values) {
  let idx = 0;
  return () => {
    const val = values[idx % values.length];
    idx += 1;
    return val;
  };
}

test("browser_click dwells within bounds and moves mouse to a jittered point inside boundingBox before bare click", async () => {
  resetSensitiveState();
  const events = [];
  const sleeps = [];
  const moves = [];
  const boxCalls = [];
  const trialCalls = [];
  let baseHandleCalls = 0;
  const box = { x: 100, y: 200, width: 200, height: 50 };
  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        baseHandleCalls += 1;
        events.push("handle");
        return "clicked";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => {
        sleeps.push(ms);
        events.push(`sleep:${ms}`);
      },
      random: makeRandomSeq([0.25, 0, 0.75, 0.5, 0.5]),
    }
  );
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      targetLocator: async (params) => {
        assert.deepEqual(params, { target: "e7" });
        return {
          selector: "#btn",
          locator: {
            boundingBox: async (opts) => {
              boxCalls.push(opts);
              return box;
            },
            evaluate: async () => ({ left: 6, top: 4 }),
            click: async (opts) => {
              trialCalls.push(opts);
              events.push("trial");
            },
          },
        };
      },
      waitForCompletion: async (fn) => fn(),
      page: {
        locator: () => ({ count: async () => 0 }),
        mouse: {
          move: async (x, y, opts) => {
            moves.push({ x, y, opts });
            events.push("move");
          },
          down: async (opts) => events.push(`down:${opts.button}:${opts.clickCount}`),
          up: async (opts) => events.push(`up:${opts.button}:${opts.clickCount}`),
        },
      },
    }),
  };

  const result = await browserTools[0].handle(context, { target: "e7" }, {}, null);
  assert.equal(result, undefined);
  assert.equal(baseHandleCalls, 0);
  assert.equal(sleeps[0], 350);
  assert.ok(
    sleeps[sleeps.length - 1] >= 40 && sleeps[sleeps.length - 1] <= 100,
    `expected hold within [40, 100], got ${sleeps[sleeps.length - 1]}`
  );
  assert.equal(sleeps.length, 11); // dwell + 9 inter-step pauses + hold
  assert.ok(
    sleeps.slice(1, -1).every((ms) => ms >= 4 && ms <= 18),
    `expected inter-step delays within [4, 18], got ${sleeps.slice(1, -1)}`
  );
  assert.deepEqual(boxCalls, [{ timeout: 1000 }, { timeout: 1000 }]);
  assert.deepEqual(trialCalls, [
    { trial: true, position: { x: 54, y: 26 }, timeout: 1000 },
  ]);
  assert.equal(moves.length, 10);
  assert.deepEqual(
    { x: moves[moves.length - 1].x, y: moves[moves.length - 1].y },
    { x: 160, y: 230 }
  );
  assert.equal(events[0], "sleep:350");
  assert.deepEqual(events.slice(-5), [
    "move",
    "trial",
    "down:left:1",
    `sleep:${sleeps[sleeps.length - 1]}`,
    "up:left:1",
  ]);

  // Verify custom bounds with in-range Math.random() values.
  const customSleeps = [];
  const customMoves = [];
  let customBaseCalls = 0;
  const customTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        customBaseCalls += 1;
        return "clicked-custom";
      },
    },
  ];
  hardenTools(
    { browserTools: customTools },
    {
      clickDwellMinMs: 100,
      clickDwellMaxMs: 200,
      clickHoldMinMs: 50,
      clickHoldMaxMs: 90,
      clickMoveStepsMin: 4,
      clickMoveStepsMax: 8,
      clickMoveStepDelayMinMs: 5,
      clickMoveStepDelayMaxMs: 5,
      clickMoveJitterPx: 0,
      clickProbeTimeoutMs: 500,
      sleep: async (ms) => customSleeps.push(ms),
      random: makeRandomSeq([0.75, 0.75, 0.25, 0.75, 0.5]),
    }
  );
  const customRes = await customTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => [],
        targetLocator: async () => ({
          selector: "#custom-btn",
          locator: {
            boundingBox: async () => ({ x: 50, y: 80, width: 100, height: 40 }),
            evaluate: async () => ({ left: 0, top: 0 }),
            click: async () => {},
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page: {
          locator: () => ({ count: async () => 0 }),
          mouse: {
            move: async (x, y) => customMoves.push({ x, y }),
            down: async () => {},
            up: async () => {},
          },
        },
      }),
    },
    { target: "e8" },
    {},
    null
  );
  assert.equal(customRes, undefined);
  assert.equal(customBaseCalls, 0);
  // dwell=175, 6 inter-step sleeps of 5ms, hold=60 (within [50, 90])
  assert.deepEqual(customSleeps, [175, 5, 5, 5, 5, 5, 5, 60]);
  assert.equal(customMoves.length, 7);
  assert.deepEqual(customMoves[customMoves.length - 1], { x: 110, y: 96 });
});

test("browser_click scrolls target into view before reading boundingBox and moves to post-scroll coordinates", async () => {
  resetSensitiveState();
  const events = [];
  const scrollCalls = [];
  const moves = [];
  const trialCalls = [];
  let scrolled = false;
  let baseHandleCalls = 0;
  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        baseHandleCalls += 1;
        events.push("handle");
        return "clicked";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => events.push(`sleep:${ms}`),
      random: () => 0.5,
    }
  );
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      targetLocator: async () => ({
        selector: "#scrolled-btn",
        locator: {
          scrollIntoViewIfNeeded: async (opts) => {
            scrollCalls.push(opts);
            events.push("scroll");
            scrolled = true;
          },
          boundingBox: async () => {
            events.push("bbox");
            return scrolled
              ? { x: 100, y: 300, width: 200, height: 40 }
              : { x: 100, y: 1200, width: 200, height: 40 };
          },
          evaluate: async () => ({ left: 0, top: 0 }),
          click: async (opts) => {
            trialCalls.push(opts);
            events.push("trial");
          },
        },
      }),
      waitForCompletion: async (fn) => fn(),
      page: {
        locator: () => ({ count: async () => 0 }),
        mouse: {
          move: async (x, y, opts) => {
            events.push("move");
            moves.push({ x, y, opts });
          },
          down: async (opts) => events.push(`down:${opts.button}:${opts.clickCount}`),
          up: async (opts) => events.push(`up:${opts.button}:${opts.clickCount}`),
        },
      },
    }),
  };

  assert.equal(await browserTools[0].handle(context, { target: "e9" }, {}, null), undefined);
  assert.equal(baseHandleCalls, 0);
  assert.deepEqual(scrollCalls, [{ timeout: 1000 }]);
  assert.deepEqual(trialCalls, [
    { trial: true, position: { x: 100, y: 20 }, timeout: 1000 },
  ]);
  assert.deepEqual(moves.length, 10);
  assert.deepEqual(
    { x: moves[moves.length - 1].x, y: moves[moves.length - 1].y },
    { x: 200, y: 320 }
  );
  assert.deepEqual(events.slice(0, 4), ["sleep:450", "scroll", "bbox", "move"]);
  assert.deepEqual(events.slice(-6), [
    "move",
    "trial",
    "bbox",
    "down:left:1",
    "sleep:70",
    "up:left:1",
  ]);
});

test("browser_click skips dwell and pointer move when a modal state is pending or tab is absent", async () => {
  resetSensitiveState();
  const calls = { sleep: 0, targetLocator: 0, move: 0, handle: 0 };
  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        calls.handle += 1;
        return "ok";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async () => {
        calls.sleep += 1;
      },
      random: () => 0.5,
    }
  );

  const modalContext = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [{ type: "dialog" }],
      targetLocator: async () => {
        calls.targetLocator += 1;
        return { locator: { boundingBox: async () => ({ x: 0, y: 0, width: 20, height: 20 }) } };
      },
      page: {
        mouse: {
          move: async () => {
            calls.move += 1;
          },
        },
      },
    }),
  };
  assert.equal(await browserTools[0].handle(modalContext, { target: "e1" }, {}, null), "ok");
  assert.equal(
    await browserTools[0].handle(
      { redactSecrets: (s) => s, currentTab: () => null },
      { target: "e1" },
      {},
      null
    ),
    "ok"
  );
  assert.deepEqual(calls, { sleep: 0, targetLocator: 0, move: 0, handle: 2 });
});

test("browser_click fails open to baseHandle on null/invalid/throwing/timed-out probe or failed move", async () => {
  resetSensitiveState();
  const validBox = { x: 10, y: 20, width: 40, height: 20 };
  const cases = [
    {
      name: "null boundingBox",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => ({ locator: { boundingBox: async () => null } }),
        page: {
          mouse: { move: async () => record("move") },
        },
      }),
      expectMove: false,
    },
    {
      name: "zero-width boundingBox",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => ({
          locator: { boundingBox: async () => ({ x: 10, y: 20, width: 0, height: 20 }) },
        }),
        page: {
          mouse: { move: async () => record("move") },
        },
      }),
      expectMove: false,
    },
    {
      name: "throwing boundingBox",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => ({
          locator: {
            boundingBox: () => {
              throw new Error("detached");
            },
          },
        }),
        page: {
          mouse: { move: async () => record("move") },
        },
      }),
      expectMove: false,
    },
    {
      name: "timed-out boundingBox",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => ({
          locator: { boundingBox: () => new Promise(() => {}) },
        }),
        page: {
          mouse: { move: async () => record("move") },
        },
      }),
      expectMove: false,
      checkFast: true,
    },
    {
      name: "throwing scrollIntoViewIfNeeded",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => ({
          locator: {
            scrollIntoViewIfNeeded: async () => {
              throw new Error("scroll failed");
            },
            boundingBox: async () => {
              record("bbox");
              return validBox;
            },
          },
        }),
        page: {
          mouse: { move: async () => record("move") },
        },
      }),
      expectMove: false,
    },
    {
      name: "timed-out scrollIntoViewIfNeeded",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => ({
          locator: {
            scrollIntoViewIfNeeded: () => new Promise(() => {}),
            boundingBox: async () => validBox,
          },
        }),
        page: {
          mouse: { move: async () => record("move") },
        },
      }),
      expectMove: false,
      checkFast: true,
    },
    {
      name: "throwing targetLocator",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => {
          throw new Error("ref not found");
        },
        page: {
          mouse: { move: async () => record("move") },
        },
      }),
      expectMove: false,
    },
    {
      name: "sync-throwing mouse.move",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => ({ locator: { boundingBox: async () => validBox } }),
        page: {
          mouse: {
            move: () => {
              record("move");
              throw new Error("mouse boom");
            },
          },
        },
      }),
      expectMove: true,
    },
    {
      name: "timed-out mouse.move",
      tab: (record) => ({
        modalStates: () => [],
        targetLocator: async () => ({ locator: { boundingBox: async () => validBox } }),
        page: {
          mouse: {
            move: () => {
              record("move");
              return new Promise(() => {});
            },
          },
        },
      }),
      expectMove: true,
      checkFast: true,
    },
  ];

  for (const tc of cases) {
    const events = [];
    const browserTools = [
      {
        schema: { name: "browser_click" },
        async handle() {
          events.push("handle");
          return "ok";
        },
      },
    ];
    hardenTools(
      { browserTools },
      {
        clickProbeTimeoutMs: 25,
        sleep: async () => events.push("sleep"),
        random: () => 0.5,
      }
    );
    const context = {
      redactSecrets: (s) => s,
      currentTab: () => tc.tab((ev) => events.push(ev)),
    };
    const started = Date.now();
    const res = await browserTools[0].handle(context, { target: "e1" }, {}, null);
    const elapsed = Date.now() - started;

    assert.equal(res, "ok", tc.name);
    assert.ok(events.includes("handle"), tc.name);
    assert.equal(events.includes("move"), tc.expectMove, tc.name);
    if (tc.checkFast) {
      assert.ok(elapsed < 400, `${tc.name}: expected < 400ms, got ${elapsed}ms`);
    }
  }
});

test("non-click tools do not trigger click humanization", async () => {
  resetSensitiveState();
  const sleeps = [];
  let moveCalls = 0;
  const browserTools = [
    { schema: { name: "browser_navigate" }, async handle() { return "nav"; } },
    { schema: { name: "browser_snapshot" }, async handle() { return "snap"; } },
    { schema: { name: "browser_type" }, async handle() { return "type"; } },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => {
        sleeps.push(ms);
      },
      random: () => 0.5,
    }
  );
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      targetLocator: async () => ({
        locator: {
          boundingBox: async () => ({ x: 0, y: 0, width: 50, height: 20 }),
          getAttribute: async () => "text",
          fill: async () => {},
        },
      }),
      page: {
        locator: () => ({ count: async () => 0 }),
        mouse: {
          move: async () => {
            moveCalls += 1;
          },
        },
      },
    }),
  };

  assert.equal(await browserTools[0].handle(context, { url: "https://example.com" }, {}, null), "nav");
  assert.deepEqual(sleeps, [1500]);
  sleeps.length = 0;
  assert.equal(await browserTools[1].handle(context, {}, {}, null), "snap");
  assert.equal(await browserTools[2].handle(context, { target: "e1", text: "hi" }, {}, null), "type");
  assert.deepEqual(sleeps, []);
  assert.equal(moveCalls, 0);
});

test("browser_navigate settles 1500ms after navigation before DOM scan and honors custom navigateSettleMs", async () => {
  resetSensitiveState();
  const events = [];
  const browserTools = [
    {
      schema: { name: "browser_navigate" },
      async handle() {
        events.push("navigate");
        return "nav-ok";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => events.push(`sleep:${ms}`),
    }
  );
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      page: {
        locator: () => {
          events.push("dom-scan");
          return { count: async () => 0 };
        },
      },
    }),
  };

  assert.equal(
    await browserTools[0].handle(context, { url: "https://example.com" }, {}, null),
    "nav-ok"
  );
  assert.deepEqual(events, ["navigate", "sleep:1500", "dom-scan"]);

  const customEvents = [];
  const customTools = [
    {
      schema: { name: "browser_navigate" },
      async handle() {
        customEvents.push("navigate");
        return "nav-custom";
      },
    },
  ];
  hardenTools(
    { browserTools: customTools },
    {
      navigateSettleMs: 0,
      sleep: async (ms) => customEvents.push(`sleep:${ms}`),
    }
  );
  assert.equal(
    await customTools[0].handle(context, { url: "https://example.com" }, {}, null),
    "nav-custom"
  );
  assert.deepEqual(customEvents, ["navigate"]);
});

test("browser_navigate skips settle delay on modal, absent tab, error, or abort signal", async () => {
  resetSensitiveState();
  const sleeps = [];
  const browserTools = [
    {
      schema: { name: "browser_navigate" },
      async handle() {
        return "ok";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => sleeps.push(ms),
    }
  );

  // Pending modal state skips settle delay.
  await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => [{ type: "dialog" }],
        page: { locator: () => ({ count: async () => 0 }) },
      }),
    },
    { url: "https://example.com" },
    {},
    null
  );
  // Absent tab skips settle delay.
  await browserTools[0].handle(
    { redactSecrets: (s) => s, currentTab: () => null },
    { url: "https://example.com" },
    {},
    null
  );
  // Already-aborted signal skips settle delay.
  const preAborted = new AbortController();
  preAborted.abort();
  await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => [],
        page: { locator: () => ({ count: async () => 0 }) },
      }),
    },
    { url: "https://example.com" },
    {},
    preAborted.signal
  );
  assert.deepEqual(sleeps, []);

  // Navigation error skips settle delay.
  const errTools = [
    {
      schema: { name: "browser_navigate" },
      async handle() {
        throw new Error("net::ERR_NAME_NOT_RESOLVED");
      },
    },
  ];
  hardenTools(
    { browserTools: errTools },
    {
      sleep: async (ms) => sleeps.push(ms),
    }
  );
  await assert.rejects(
    () =>
      errTools[0].handle(
        {
          redactSecrets: (s) => s,
          currentTab: () => ({
            modalStates: () => [],
            page: { locator: () => ({ count: async () => 0 }) },
          }),
        },
        { url: "https://bad.invalid" },
        {},
        null
      ),
    /ERR_NAME_NOT_RESOLVED/
  );
  assert.deepEqual(sleeps, []);

  // Default timer resolves promptly when signal aborts mid-settle.
  const timerTools = [
    {
      schema: { name: "browser_navigate" },
      async handle() {
        return "aborted-mid-wait";
      },
    },
  ];
  hardenTools({ browserTools: timerTools }, { navigateSettleMs: 5000 });
  const controller = new AbortController();
  setTimeout(() => controller.abort(), 20);
  const started = Date.now();
  const res = await timerTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => [],
        page: { locator: () => ({ count: async () => 0 }) },
      }),
    },
    { url: "https://example.com" },
    {},
    controller.signal
  );
  const elapsed = Date.now() - started;
  assert.equal(res, "aborted-mid-wait");
  assert.ok(elapsed < 500, `expected abort to stop settle quickly, got ${elapsed}ms`);
});

test("browser_click fires bare mouse.down/hold/mouse.up at jittered cursor without baseHandle and runs snapshot/wait/modal wrappers", async () => {
  resetSensitiveState();
  const events = [];
  const actions = [];
  const trialCalls = [];
  let includeSnapshotCalls = 0;
  let baseHandleCalls = 0;
  let domScanCalls = 0;
  const box = { x: 100, y: 200, width: 200, height: 50 };
  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        baseHandleCalls += 1;
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => events.push(`sleep:${ms}`),
      // dwell=0.25 -> 350, jitterX=0 -> 160, jitterY=0.75 -> 230, steps=0.5 -> 10, hold=0.5 -> 70
      random: makeRandomSeq([0.25, 0, 0.75, 0.5, 0.5]),
    }
  );
  const tab = {
    modalStates: () => [],
    targetLocator: async () => ({
      selector: "#submit-btn",
      locator: {
        boundingBox: async () => box,
        evaluate: async () => ({ left: 0, top: 0 }),
        click: async (opts) => {
          trialCalls.push(opts);
          events.push("trial");
        },
      },
    }),
    raceAgainstNewModalState: async (fn) => {
      events.push("race:start");
      const out = await fn();
      events.push("race:end");
      return out;
    },
    waitForCompletion: async (fn) => {
      events.push("wait:start");
      const out = await fn();
      events.push("wait:end");
      return out;
    },
    page: {
      locator: () => {
        domScanCalls += 1;
        return { count: async () => 0 };
      },
      mouse: {
        move: async (x, y) => events.push(`move:${x},${y}`),
        down: async (opts) => events.push(`down:${opts.button}:${opts.clickCount}`),
        up: async (opts) => events.push(`up:${opts.button}:${opts.clickCount}`),
      },
    },
  };
  const response = {
    setIncludeSnapshot: () => {
      includeSnapshotCalls += 1;
      events.push("snapshot");
    },
    addAction: (action) => {
      actions.push(action);
      events.push("action");
    },
  };
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => tab,
  };

  const result = await browserTools[0].handle(
    context,
    { target: "e7" },
    response,
    null
  );
  assert.equal(result, undefined);
  assert.equal(baseHandleCalls, 0);
  assert.equal(includeSnapshotCalls, 1);
  assert.equal(domScanCalls, 1);
  assert.deepEqual(actions, [
    {
      name: "click",
      selector: "#submit-btn",
      button: "left",
      modifiers: [],
      clickCount: 1,
    },
  ]);
  assert.deepEqual(trialCalls, [
    { trial: true, position: { x: 60, y: 30 }, timeout: 1000 },
  ]);
  const moveEvents = events.filter((ev) => ev.startsWith("move:"));
  assert.equal(moveEvents.length, 10);
  assert.equal(moveEvents[moveEvents.length - 1], "move:160,230");
  assert.equal(events[0], "sleep:350");
  const holdEvent = events[events.length - 4];
  assert.match(holdEvent, /^sleep:(?:[4-9]\d|100)$/);
  assert.deepEqual(events.slice(-11), [
    "move:160,230",
    "trial",
    "race:start",
    "snapshot",
    "action",
    "wait:start",
    "down:left:1",
    holdEvent,
    "up:left:1",
    "wait:end",
    "race:end",
  ]);
});

test("browser_click doubleClick fires clickCount 1 then 2 with hold and inter-click delays and custom hold bounds", async () => {
  resetSensitiveState();
  const events = [];
  const actions = [];
  let baseHandleCalls = 0;
  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        baseHandleCalls += 1;
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      clickHoldMinMs: 50,
      clickHoldMaxMs: 90,
      clickMoveStepsMin: 3,
      clickMoveStepsMax: 3,
      clickMoveStepDelayMinMs: 0,
      clickMoveStepDelayMaxMs: 0,
      clickMoveJitterPx: 0,
      sleep: async (ms) => events.push(`sleep:${ms}`),
      // dwell=0 -> 250, jitterX=0.5, jitterY=0.5, steps=0.5,
      // seedX=0.5, seedY=0.5, tCtrl=0.5, arcSign=0.5, arcMag=0.5,
      // 2 intermediate points * (jitterX, jitterY) = 4 x 0.5,
      // 2 inter-step delays = 2 x 0.5,
      // hold1=0 -> 50, gap=0.5 -> 70, hold2=1 -> 90
      random: makeRandomSeq([
        0, 0.5, 0.5, 0.5,
        0.5, 0.5, 0.5, 0.5, 0.5,
        0.5, 0.5, 0.5, 0.5,
        0.5, 0.5,
        0, 0.5, 1,
      ]),
    }
  );
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      targetLocator: async () => ({
        selector: ".row-item",
        locator: {
          boundingBox: async () => ({ x: 10, y: 20, width: 100, height: 40 }),
          evaluate: async () => ({ left: 0, top: 0 }),
          click: async () => {},
        },
      }),
      waitForCompletion: async (fn) => fn(),
      page: {
        locator: () => ({ count: async () => 0 }),
        mouse: {
          move: async (x, y) => events.push(`move:${x},${y}`),
          down: async (opts) => events.push(`down:${opts.button}:${opts.clickCount}`),
          up: async (opts) => events.push(`up:${opts.button}:${opts.clickCount}`),
        },
      },
    }),
  };
  const response = {
    setIncludeSnapshot: () => events.push("snapshot"),
    addAction: (action) => actions.push(action),
  };

  await browserTools[0].handle(
    context,
    { target: "e2", doubleClick: true, button: "right" },
    response,
    null
  );
  assert.equal(baseHandleCalls, 0);
  assert.deepEqual(actions, [
    {
      name: "click",
      selector: ".row-item",
      button: "right",
      modifiers: [],
      clickCount: 2,
    },
  ]);
  assert.equal(events[0], "sleep:250");
  assert.equal(events.filter((ev) => ev.startsWith("move:")).length, 3);
  assert.deepEqual(events.slice(-9), [
    "move:60,40",
    "snapshot",
    "down:right:1",
    "sleep:50",
    "up:right:1",
    "sleep:70",
    "down:right:2",
    "sleep:90",
    "up:right:2",
  ]);
});

test("browser_click falls back to baseHandle when modifiers, pending modal, or actionability check fails", async () => {
  resetSensitiveState();
  const validBox = { x: 10, y: 20, width: 40, height: 20 };
  const makeFullTab = (overrides = {}) => {
    const base = {
      modalStates: () => [],
      targetLocator: async () => ({
        selector: "#ok",
        locator: {
          boundingBox: async () => validBox,
          evaluate: async () => ({ left: 0, top: 0 }),
          click: async () => {},
        },
      }),
      waitForCompletion: async (fn) => fn(),
      page: {
        locator: () => ({ count: async () => 0 }),
        mouse: {
          move: async () => {},
          down: async () => {
            throw new Error("mouse.down should not run");
          },
          up: async () => {
            throw new Error("mouse.up should not run");
          },
        },
      },
    };
    return { ...base, ...overrides };
  };

  const cases = [
    {
      name: "modifiers present",
      params: { target: "e1", modifiers: ["Shift"] },
      tab: () => makeFullTab(),
    },
    {
      name: "modal opens during mouse.move",
      params: { target: "e1" },
      tab: () => {
        const states = [];
        return makeFullTab({
          modalStates: () => states,
          page: {
            locator: () => ({ count: async () => 0 }),
            mouse: {
              move: async () => {
                states.push({ type: "dialog" });
              },
              down: async () => {
                throw new Error("mouse.down should not run");
              },
              up: async () => {
                throw new Error("mouse.up should not run");
              },
            },
          },
        });
      },
    },
    {
      name: "covered target intercepts pointer events",
      params: { target: "e1" },
      tab: () =>
        makeFullTab({
          targetLocator: async () => ({
            selector: "#covered-btn",
            locator: {
              boundingBox: async () => validBox,
              evaluate: async () => ({ left: 0, top: 0 }),
              click: async () => {
                throw new Error("<div class='cookie-banner'> intercepts pointer events");
              },
            },
          }),
        }),
    },
    {
      name: "target shifts on hover after initial boundingBox",
      params: { target: "e1" },
      tab: () => {
        let calls = 0;
        return makeFullTab({
          targetLocator: async () => ({
            selector: "#shifting-btn",
            locator: {
              boundingBox: async () => {
                calls += 1;
                // Shift 8px right (18..58) so parked cursor (x=30) stays inside
                // postBox and only the >1px drift check triggers fallback.
                return calls === 1
                  ? validBox
                  : { x: validBox.x + 8, y: validBox.y, width: validBox.width, height: validBox.height };
              },
              evaluate: async () => ({ left: 0, top: 0 }),
              click: async () => {},
            },
          }),
        });
      },
    },
  ];

  for (const tc of cases) {
    let baseHandleCalls = 0;
    const browserTools = [
      {
        schema: { name: "browser_click" },
        async handle() {
          baseHandleCalls += 1;
          return `fallback:${tc.name}`;
        },
      },
    ];
    hardenTools(
      { browserTools },
      {
        clickProbeTimeoutMs: 25,
        sleep: async () => {},
        random: () => 0.5,
      }
    );
    const res = await browserTools[0].handle(
      { redactSecrets: (s) => s, currentTab: tc.tab },
      tc.params,
      {},
      null
    );
    assert.equal(res, `fallback:${tc.name}`, tc.name);
    assert.equal(baseHandleCalls, 1, tc.name);
  }
});

test("browser_click always executes mouse.up in finally when sleep fails after mouse.down", async () => {
  resetSensitiveState();
  const events = [];
  let sleepCount = 0;
  let baseHandleCalls = 0;
  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        baseHandleCalls += 1;
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      clickMoveStepDelayMinMs: 0,
      clickMoveStepDelayMaxMs: 0,
      sleep: async (ms) => {
        sleepCount += 1;
        if (sleepCount === 2) {
          events.push(`sleep-fail:${ms}`);
          throw new Error("interrupted during hold");
        }
        events.push(`sleep:${ms}`);
      },
      random: () => 0.5,
    }
  );
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      targetLocator: async () => ({
        selector: "#danger",
        locator: {
          boundingBox: async () => ({ x: 0, y: 0, width: 100, height: 50 }),
          evaluate: async () => ({ left: 0, top: 0 }),
          click: async () => {},
        },
      }),
      waitForCompletion: async (fn) => fn(),
      page: {
        locator: () => ({ count: async () => 0 }),
        mouse: {
          move: async () => events.push("move"),
          down: async (opts) => events.push(`down:${opts.button}:${opts.clickCount}`),
          up: async (opts) => events.push(`up:${opts.button}:${opts.clickCount}`),
        },
      },
    }),
  };

  await assert.rejects(
    () => browserTools[0].handle(context, { target: "e3" }, {}, null),
    /interrupted during hold/
  );
  assert.equal(baseHandleCalls, 0);
  assert.equal(events[0], "sleep:450");
  assert.equal(events.filter((ev) => ev === "move").length, 10);
  assert.deepEqual(events.slice(-4), [
    "move",
    "down:left:1",
    "sleep-fail:70",
    "up:left:1",
  ]);
});

test("browser_type with slowly defaulted or true focuses input, clears on default, and types Unicode-safe chars with jittered sleep without baseHandle", async () => {
  resetSensitiveState();
  const events = [];
  const sleeps = [];
  let includeSnapshotCalls = 0;
  let baseHandleCalls = 0;
  let domScanCalls = 0;
  const actionTimeoutOptions = { timeout: 5000 };
  const browserTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        baseHandleCalls += 1;
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => {
        sleeps.push(ms);
        events.push(`sleep:${ms}`);
      },
      // 'a' -> '🚀' (r=0 -> 35ms), '🚀' -> 'b' (r=1 -> 125ms)
      random: makeRandomSeq([0, 1]),
    }
  );
  const tab = {
    actionTimeoutOptions,
    modalStates: () => [],
    targetLocator: async () => ({
      selector: "#search",
      locator: {
        getAttribute: async () => "text",
        fill: async (v) => events.push(`fill:${v}`),
        focus: async (opts) => {
          assert.equal(opts, actionTimeoutOptions);
          events.push("focus");
        },
      },
    }),
    raceAgainstNewModalState: async (fn) => {
      events.push("race:start");
      const out = await fn();
      events.push("race:end");
      return out;
    },
    waitForCompletion: async (fn) => {
      events.push("wait:start");
      const out = await fn();
      events.push("wait:end");
      return out;
    },
    page: {
      locator: () => {
        domScanCalls += 1;
        return { count: async () => 0 };
      },
      keyboard: {
        type: async (ch) => events.push(`type:${ch}`),
      },
    },
  };
  const response = {
    setIncludeSnapshot: () => {
      includeSnapshotCalls += 1;
      events.push("snapshot");
    },
  };
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => tab,
  };

  const result = await browserTools[0].handle(
    context,
    { target: "e1", text: "a🚀b" },
    response,
    null
  );
  assert.equal(result, undefined);
  assert.equal(baseHandleCalls, 0);
  assert.equal(includeSnapshotCalls, 1);
  assert.equal(domScanCalls, 1);
  assert.deepEqual(sleeps, [35, 125]);
  assert.deepEqual(events, [
    "race:start",
    "snapshot",
    "wait:start",
    "focus",
    "fill:",
    "type:a",
    "sleep:35",
    "type:🚀",
    "sleep:125",
    "type:b",
    "wait:end",
    "race:end",
  ]);

  // Explicit slowly: true does not clear the field and honors custom char delay bounds.
  const explicitEvents = [];
  const customTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        baseHandleCalls += 1;
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools: customTools },
    {
      typeCharDelayMinMs: 20,
      typeCharDelayMaxMs: 60,
      sleep: async (ms) => explicitEvents.push(`sleep:${ms}`),
      random: () => 0.5,
    }
  );
  await customTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        actionTimeoutOptions,
        modalStates: () => [],
        targetLocator: async () => ({
          selector: "#note",
          locator: {
            fill: async (v) => explicitEvents.push(`fill:${v}`),
            focus: async (opts) => {
              assert.equal(opts, actionTimeoutOptions);
              explicitEvents.push("focus");
            },
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page: {
          locator: () => ({ count: async () => 0 }),
          keyboard: {
            type: async (ch) => explicitEvents.push(`type:${ch}`),
          },
        },
      }),
    },
    { target: "e2", text: "hi", slowly: true },
    response,
    null
  );
  assert.equal(baseHandleCalls, 0);
  assert.equal(includeSnapshotCalls, 2);
  assert.deepEqual(explicitEvents, [
    "focus",
    "type:h",
    "sleep:40",
    "type:i",
  ]);
});

test("browser_type with submit: true adds randomized pre-submit pause before recording and pressing Enter", async () => {
  resetSensitiveState();
  const events = [];
  const actions = [];
  const actionTimeoutOptions = { timeout: 3000 };
  let baseHandleCalls = 0;
  const browserTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        baseHandleCalls += 1;
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => events.push(`sleep:${ms}`),
      // char delay r=0.5 -> 80ms, submit delay r=0.25 -> 200ms
      random: makeRandomSeq([0.5, 0.25]),
    }
  );
  const response = {
    setIncludeSnapshot: () => events.push("snapshot"),
    addAction: (action) => {
      actions.push(action);
      events.push(`action:${action.name}:${action.key}`);
    },
  };
  await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        actionTimeoutOptions,
        modalStates: () => [],
        targetLocator: async () => ({
          selector: "#query",
          locator: {
            focus: async () => events.push("focus"),
            press: async (key, opts) => {
              assert.equal(opts, actionTimeoutOptions);
              events.push(`locator.press:${key}`);
            },
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page: {
          locator: () => ({ count: async () => 0 }),
          keyboard: {
            type: async (ch) => events.push(`type:${ch}`),
            press: async (key) => events.push(`keyboard.press:${key}`),
          },
        },
      }),
    },
    { target: "e3", text: "go", slowly: true, submit: true },
    response,
    null
  );
  assert.equal(baseHandleCalls, 0);
  assert.deepEqual(actions, [
    { name: "press", selector: "#query", key: "Enter", modifiers: 0 },
  ]);
  assert.deepEqual(events, [
    "snapshot",
    "focus",
    "type:g",
    "sleep:80",
    "type:o",
    "sleep:200",
    "action:press:Enter",
    "locator.press:Enter",
  ]);

  // Honors custom submit delay bounds.
  const customSubmitEvents = [];
  const customTimeoutOptions = { timeout: 2500 };
  const customTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        baseHandleCalls += 1;
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools: customTools },
    {
      typeSubmitDelayMinMs: 200,
      typeSubmitDelayMaxMs: 400,
      sleep: async (ms) => customSubmitEvents.push(`sleep:${ms}`),
      random: () => 0.75,
    }
  );
  await customTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        actionTimeoutOptions: customTimeoutOptions,
        modalStates: () => [],
        targetLocator: async () => ({
          selector: "#query2",
          locator: {
            focus: async () => customSubmitEvents.push("focus"),
            press: async (key, opts) => {
              assert.equal(opts, customTimeoutOptions);
              customSubmitEvents.push(`locator.press:${key}`);
            },
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page: {
          locator: () => ({ count: async () => 0 }),
          keyboard: {
            type: async (ch) => customSubmitEvents.push(`type:${ch}`),
          },
        },
      }),
    },
    { target: "e4", text: "x", slowly: true, submit: true },
    {
      setIncludeSnapshot: () => customSubmitEvents.push("snapshot"),
      addAction: (a) => customSubmitEvents.push(`action:${a.key}`),
    },
    null
  );
  assert.equal(baseHandleCalls, 0);
  assert.deepEqual(customSubmitEvents, [
    "snapshot",
    "focus",
    "type:x",
    "sleep:350",
    "action:Enter",
    "locator.press:Enter",
  ]);
});

test("browser_type respects signal abort during humanized typing and pre-submit pause", async () => {
  resetSensitiveState();

  // Mid-typing abort.
  const midController = new AbortController();
  const midEvents = [];
  const midTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        midEvents.push("base-handle");
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools: midTools },
    {
      sleep: async (ms) => {
        midEvents.push(`sleep:${ms}`);
        midController.abort(new Error("cancelled-mid"));
      },
      random: () => 0,
    }
  );
  const makeAbortContext = (events) => ({
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      targetLocator: async () => ({
        selector: "#q",
        locator: {
          focus: async () => events.push("focus"),
          press: async (k) => events.push(`press:${k}`),
        },
      }),
      waitForCompletion: async (fn) => fn(),
      page: {
        locator: () => ({ count: async () => 0 }),
        keyboard: {
          type: async (ch) => events.push(`type:${ch}`),
        },
      },
    }),
  });

  await assert.rejects(
    () =>
      midTools[0].handle(
        makeAbortContext(midEvents),
        { target: "e1", text: "ab", slowly: true, submit: true },
        { addAction: () => midEvents.push("action") },
        midController.signal
      ),
    /cancelled-mid/
  );
  assert.deepEqual(midEvents, ["focus", "type:a", "sleep:35"]);

  // Pre-submit abort: single character means the only sleep is the 150ms submit pause.
  const submitController = new AbortController();
  const submitEvents = [];
  const submitTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        submitEvents.push("base-handle");
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools: submitTools },
    {
      sleep: async (ms) => {
        submitEvents.push(`sleep:${ms}`);
        submitController.abort(new Error("cancelled-submit"));
      },
      random: () => 0,
    }
  );
  await assert.rejects(
    () =>
      submitTools[0].handle(
        makeAbortContext(submitEvents),
        { target: "e1", text: "a", slowly: true, submit: true },
        { addAction: () => submitEvents.push("action") },
        submitController.signal
      ),
    /cancelled-submit/
  );
  assert.deepEqual(submitEvents, ["focus", "type:a", "sleep:150"]);
});

test("browser_type stops typing and submitting once a modal opens mid-typing and stays latched even after dismissal", async () => {
  resetSensitiveState();
  const modalStates = [];
  const events = [];
  const browserTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        events.push("base-handle");
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => events.push(`sleep:${ms}`),
      random: () => 0,
    }
  );
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => modalStates,
      targetLocator: async () => ({
        selector: "#modal-trigger",
        locator: {
          focus: async () => events.push("focus"),
          press: async (k) => events.push(`press:${k}`),
        },
      }),
      waitForCompletion: async (fn) => fn(),
      page: {
        locator: () => ({ count: async () => 0 }),
        keyboard: {
          type: async (ch) => {
            events.push(`type:${ch}`);
            if (ch === "a") {
              modalStates.push({ type: "dialog" });
            }
          },
        },
      },
    }),
  };

  await browserTools[0].handle(
    context,
    { target: "e1", text: "abc", slowly: true, submit: true },
    {
      setIncludeSnapshot: () => events.push("snapshot"),
      addAction: () => events.push("action"),
    },
    null
  );
  assert.deepEqual(events, ["snapshot", "focus", "type:a"]);

  // Modal opening during pre-submit sleep prevents submit.
  const submitEvents = [];
  const submitModalStates = [];
  const submitTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        submitEvents.push("base-handle");
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools: submitTools },
    {
      sleep: async (ms) => {
        submitEvents.push(`sleep:${ms}`);
        submitModalStates.push({ type: "dialog" });
      },
      random: () => 0,
    }
  );
  await submitTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => submitModalStates,
        targetLocator: async () => ({
          selector: "#q",
          locator: {
            focus: async () => submitEvents.push("focus"),
            press: async (k) => submitEvents.push(`press:${k}`),
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page: {
          locator: () => ({ count: async () => 0 }),
          keyboard: {
            type: async (ch) => submitEvents.push(`type:${ch}`),
          },
        },
      }),
    },
    { target: "e1", text: "a", slowly: true, submit: true },
    {
      setIncludeSnapshot: () => submitEvents.push("snapshot"),
      addAction: () => submitEvents.push("action"),
    },
    null
  );
  assert.deepEqual(submitEvents, ["snapshot", "focus", "type:a", "sleep:150"]);

  // Latch when raceAgainstNewModalState returns even if browser_handle_dialog
  // clears modal state before the blocked keyboard.type promise resolves.
  const latchEvents = [];
  const latchModalStates = [];
  let resolveRace;
  let resolveType;
  let inFlightRunType;
  const latchTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        latchEvents.push("base-handle");
        return "base-handle";
      },
    },
  ];
  hardenTools(
    { browserTools: latchTools },
    {
      sleep: async (ms) => latchEvents.push(`sleep:${ms}`),
      random: () => 0,
    }
  );
  await latchTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => latchModalStates,
        targetLocator: async () => ({
          selector: "#alert-input",
          locator: {
            focus: async () => latchEvents.push("focus"),
            press: async (k) => latchEvents.push(`press:${k}`),
          },
        }),
        raceAgainstNewModalState: (fn) =>
          new Promise((resolve) => {
            resolveRace = resolve;
            inFlightRunType = fn();
          }),
        waitForCompletion: async (fn) => fn(),
        page: {
          locator: () => ({ count: async () => 0 }),
          keyboard: {
            type: (ch) => {
              latchEvents.push(`type:${ch}`);
              if (ch === "a") {
                latchModalStates.push({ type: "dialog" });
                resolveRace();
                return new Promise((resolve) => {
                  resolveType = resolve;
                });
              }
              return Promise.resolve();
            },
          },
        },
      }),
    },
    { target: "e1", text: "abc", slowly: true, submit: true },
    {
      setIncludeSnapshot: () => latchEvents.push("snapshot"),
      addAction: () => latchEvents.push("action"),
    },
    null
  );
  latchEvents.push("race:returned");
  latchModalStates.length = 0;
  latchEvents.push("modal:cleared");
  resolveType();
  await inFlightRunType;
  latchEvents.push("type:a:resolved");
  assert.deepEqual(latchEvents, [
    "snapshot",
    "focus",
    "type:a",
    "race:returned",
    "modal:cleared",
    "type:a:resolved",
  ]);
});

test("browser_type scales per-character delays to stay within the total typing delay budget", async () => {
  resetSensitiveState();
  const sleeps = [];
  const typed = [];
  const browserTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        throw new Error("baseHandle should not run");
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      sleep: async (ms) => sleeps.push(ms),
      random: () => 1,
    }
  );
  await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => [],
        targetLocator: async () => ({
          selector: "#long",
          locator: {
            getAttribute: async () => "text",
            fill: async () => {},
            focus: async () => {},
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page: {
          locator: () => ({ count: async () => 0 }),
          keyboard: {
            type: async (ch) => typed.push(ch),
          },
        },
      }),
    },
    { target: "e1", text: "x".repeat(500) },
    { setIncludeSnapshot: () => {} },
    null
  );
  assert.equal(typed.length, 500);
  assert.deepEqual(sleeps, Array(499).fill(20));

  // Custom budget scales per-character delay evenly across all gaps.
  const customSleeps = [];
  const customTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        throw new Error("baseHandle should not run");
      },
    },
  ];
  hardenTools(
    { browserTools: customTools },
    {
      typeMaxTotalDelayMs: 100,
      sleep: async (ms) => customSleeps.push(ms),
      random: () => 1,
    }
  );
  await customTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => [],
        targetLocator: async () => ({
          selector: "#short-cap",
          locator: { focus: async () => {} },
        }),
        waitForCompletion: async (fn) => fn(),
        page: {
          locator: () => ({ count: async () => 0 }),
          keyboard: { type: async () => {} },
        },
      }),
    },
    { target: "e1", text: "abcdefghij", slowly: true },
    { setIncludeSnapshot: () => {} },
    null
  );
  assert.deepEqual(customSleeps, Array(9).fill(11));
});

test("browser_type falls back cleanly to baseHandle for slowly false, VALUE_INPUT_TYPES, modal, missing keyboard.type, missing waitForCompletion, or null locator", async () => {
  resetSensitiveState();
  const makeBaseTab = (overrides = {}) => ({
    modalStates: () => [],
    targetLocator: async () => ({
      selector: "#field",
      locator: {
        getAttribute: async () => "text",
        fill: async () => {},
        focus: async () => {
          throw new Error("focus should not run");
        },
      },
    }),
    waitForCompletion: async (fn) => fn(),
    page: {
      locator: () => ({ count: async () => 0 }),
      keyboard: {
        type: async () => {
          throw new Error("keyboard.type should not run");
        },
      },
    },
    ...overrides,
  });

  const cases = [
    {
      name: "explicit slowly: false",
      params: { target: "e1", text: "hello", slowly: false },
      tab: () => makeBaseTab(),
    },
    {
      name: "VALUE_INPUT_TYPES date input",
      params: { target: "e1", text: "2027-01-05" },
      tab: () =>
        makeBaseTab({
          targetLocator: async () => ({
            selector: "#date",
            locator: {
              getAttribute: async () => "date",
              fill: async () => {
                throw new Error("date input should not be cleared");
              },
            },
          }),
        }),
    },
    {
      name: "pending modal state",
      params: { target: "e1", text: "hi" },
      tab: () => makeBaseTab({ modalStates: () => [{ type: "dialog" }] }),
    },
    {
      name: "modal opens during targetLocator",
      params: { target: "e1", text: "hi", slowly: true },
      tab: () => {
        const states = [];
        return makeBaseTab({
          modalStates: () => states,
          targetLocator: async () => {
            states.push({ type: "dialog" });
            return {
              selector: "#field",
              locator: {
                focus: async () => {
                  throw new Error("focus should not run");
                },
              },
            };
          },
        });
      },
    },
    {
      name: "missing keyboard.type",
      params: { target: "e1", text: "hi" },
      tab: () =>
        makeBaseTab({
          page: { locator: () => ({ count: async () => 0 }), keyboard: {} },
        }),
    },
    {
      name: "missing waitForCompletion",
      params: { target: "e1", text: "hi" },
      tab: () => makeBaseTab({ waitForCompletion: undefined }),
    },
    {
      name: "null locator",
      params: { target: "e1", text: "hi", slowly: true },
      tab: () => makeBaseTab({ targetLocator: async () => ({ locator: null }) }),
    },
  ];

  for (const tc of cases) {
    let baseHandleCalls = 0;
    const browserTools = [
      {
        schema: { name: "browser_type" },
        async handle() {
          baseHandleCalls += 1;
          return `fallback:${tc.name}`;
        },
      },
    ];
    hardenTools(
      { browserTools },
      { sleep: async () => {}, random: () => 0.5 }
    );
    const res = await browserTools[0].handle(
      { redactSecrets: (s) => s, currentTab: tc.tab },
      tc.params,
      {},
      null
    );
    assert.equal(res, `fallback:${tc.name}`, tc.name);
    assert.equal(baseHandleCalls, 1, tc.name);
  }
});

test("browser_type humanized path preserves lookupSecret resolution, secret redaction, and DOM scan", async () => {
  resetSensitiveState();
  const typed = [];
  const cleared = [];
  const codeLines = [];
  let lookupCalls = 0;
  let domScanCalls = 0;
  const browserTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        throw new Error("baseHandle should not run");
      },
    },
  ];
  hardenTools(
    { browserTools },
    { sleep: async () => {}, random: () => 0 }
  );
  const context = {
    redactSecrets: (s) => s,
    currentTab: () => ({
      modalStates: () => [],
      context: {
        lookupSecret: (text) => {
          lookupCalls += 1;
          assert.equal(text, "<secret>PW</secret>");
          return {
            value: "S3cr3t!",
            isSecret: true,
            code: "process.env['PW']",
          };
        },
      },
      targetLocator: async () => ({
        selector: "#pw",
        resolved: "locator('#pw')",
        locator: {
          getAttribute: async (attr) => (attr === "type" ? "password" : ""),
          fill: async (v) => cleared.push(v),
          focus: async () => {},
        },
      }),
      waitForCompletion: async (fn) => fn(),
      page: {
        locator: () => {
          domScanCalls += 1;
          return {
            count: async () => 1,
            nth: () => ({
              inputValue: async () => "Autofilled#123",
              getAttribute: async (attr) => (attr === "type" ? "password" : ""),
            }),
          };
        },
        keyboard: {
          type: async (ch) => typed.push(ch),
        },
      },
    }),
  };

  await browserTools[0].handle(
    context,
    { target: "e9", text: "<secret>PW</secret>" },
    {
      setIncludeSnapshot: () => {},
      addCode: (line) => codeLines.push(line),
    },
    null
  );
  assert.equal(lookupCalls, 1);
  assert.equal(domScanCalls, 1);
  assert.deepEqual(cleared, [""]);
  assert.equal(typed.join(""), "S3cr3t!");
  assert.deepEqual(codeLines, [
    "await page.locator('#pw').pressSequentially(process.env['PW']);",
  ]);
  assert.equal(
    context.redactSecrets(
      '- textbox "field" [ref=e9]: "raw"\nval=<secret>PW</secret> dom=Autofilled#123'
    ),
    '- textbox "field" [ref=e9]: [REDACTED_SECRET]\nval=[REDACTED_SECRET] dom=[REDACTED_SECRET]'
  );
});

function perpendicularDistance(pt, a, b) {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const len = Math.hypot(dx, dy);
  if (len === 0) {
    return Math.hypot(pt.x - a.x, pt.y - a.y);
  }
  return Math.abs(dx * (a.y - pt.y) - (a.x - pt.x) * dy) / len;
}

test("browser_click seeds fresh-page cursor inside viewport 20%-80% band using viewportSize or 1280x720 fallback", async () => {
  resetSensitiveState();
  for (const tc of [
    {
      name: "custom viewportSize 1920x1080",
      viewportSize: () => ({ width: 1920, height: 1080 }),
      // r=0.5 -> (960, 540), check within inner 20%-80%
      expectedMinX: 1920 * 0.2,
      expectedMaxX: 1920 * 0.8,
      expectedMinY: 1080 * 0.2,
      expectedMaxY: 1080 * 0.8,
    },
    {
      name: "missing viewportSize falls back to 1280x720",
      viewportSize: undefined,
      expectedMinX: 1280 * 0.2,
      expectedMaxX: 1280 * 0.8,
      expectedMinY: 720 * 0.2,
      expectedMaxY: 720 * 0.8,
    },
  ]) {
    const moves = [];
    const browserTools = [
      {
        schema: { name: "browser_click" },
        async handle() {
          throw new Error("baseHandle should not run");
        },
      },
    ];
    hardenTools(
      { browserTools },
      {
        clickDwellMinMs: 0,
        clickDwellMaxMs: 0,
        clickHoldMinMs: 0,
        clickHoldMaxMs: 0,
        clickMoveStepsMin: 10,
        clickMoveStepsMax: 10,
        clickMoveStepDelayMinMs: 0,
        clickMoveStepDelayMaxMs: 0,
        clickMoveJitterPx: 0,
        sleep: async () => {},
        // jitterX=0.5, jitterY=0.5, steps=0.5, seedX=0, seedY=1, tCtrl=0.5, arcSign=0.5, arcMag=0.5
        random: makeRandomSeq([0.5, 0.5, 0.5, 0, 1, 0.5, 0.5, 0.5]),
      }
    );
    const page = {
      viewportSize: tc.viewportSize,
      locator: () => ({ count: async () => 0 }),
      mouse: {
        move: async (x, y) => moves.push({ x, y }),
        down: async () => {},
        up: async () => {},
      },
    };
    await browserTools[0].handle(
      {
        redactSecrets: (s) => s,
        currentTab: () => ({
          modalStates: () => [],
          targetLocator: async () => ({
            selector: "#target",
            locator: {
              boundingBox: async () => ({ x: 50, y: 50, width: 40, height: 20 }),
              evaluate: async () => ({ left: 0, top: 0 }),
              click: async () => {},
            },
          }),
          waitForCompletion: async (fn) => fn(),
          page,
        }),
      },
      { target: "e1" },
      {},
      null
    );
    assert.equal(moves.length, 10, tc.name);
    // First move is barely past the seed (easeInOutCubic(0.1) = 0.004), so it
    // must land right at the expected inner viewport band corner.
    assert.ok(
      moves[0].x >= tc.expectedMinX - 10 && moves[0].x <= tc.expectedMaxX + 10,
      `${tc.name}: x=${moves[0].x} outside band`
    );
    assert.ok(
      moves[0].y >= tc.expectedMinY - 10 && moves[0].y <= tc.expectedMaxY + 10,
      `${tc.name}: y=${moves[0].y} outside band`
    );
    assert.deepEqual(moves[moves.length - 1], { x: 70, y: 60 }, tc.name);
  }
});

test("moveCursorAlongCurve produces a non-collinear curved path with ease-in-out spacing, micro-jitter, and exact final landing", async () => {
  resetSensitiveState();
  const runCurve = async (jitterPx) => {
    const moves = [];
    const stepSleeps = [];
    const browserTools = [
      {
        schema: { name: "browser_click" },
        async handle() {
          throw new Error("baseHandle should not run");
        },
      },
    ];
    hardenTools(
      { browserTools },
      {
        clickDwellMinMs: 0,
        clickDwellMaxMs: 0,
        clickHoldMinMs: 0,
        clickHoldMaxMs: 0,
        clickMoveStepsMin: 10,
        clickMoveStepsMax: 10,
        clickMoveStepDelayMinMs: 6,
        clickMoveStepDelayMaxMs: 14,
        clickMoveJitterPx: jitterPx,
        sleep: async (ms) => stepSleeps.push(ms),
        // dwell=0.5, jitterX=0.5, jitterY=0.5, steps=0.5, seedX=0.5, seedY=0.5,
        // tCtrl=0.5, arcSign=0.5, arcMag=0.5, then alternating 0/1 for
        // intermediate micro-jitter so jittered points deviate non-trivially.
        random: makeRandomSeq([
          0.5,
          0.5, 0.5, 0.5,
          0.5, 0.5, 0.5, 0.5, 0.5,
          0, 1, 1, 0, 0, 1, 1, 0, 0, 1,
          1, 0, 0, 1, 1, 0, 0, 1,
          0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5,
        ]),
      }
    );
    const page = {
      viewportSize: () => ({ width: 1200, height: 800 }),
      locator: () => ({ count: async () => 0 }),
      mouse: {
        move: async (x, y) => moves.push({ x, y }),
        down: async () => {},
        up: async () => {},
      },
    };
    await browserTools[0].handle(
      {
        redactSecrets: (s) => s,
        currentTab: () => ({
          modalStates: () => [],
          targetLocator: async () => ({
            selector: "#curve",
            locator: {
              boundingBox: async () => ({ x: 80, y: 80, width: 40, height: 40 }),
              evaluate: async () => ({ left: 0, top: 0 }),
              click: async () => {},
            },
          }),
          waitForCompletion: async (fn) => fn(),
          page,
        }),
      },
      { target: "e1" },
      {},
      null
    );
    return { moves, stepSleeps };
  };

  // Seed with random()=0.5 on 1200x800 is (600, 400).
  const start = { x: 600, y: 400 };
  const target = { x: 100, y: 100 };
  const baseline = await runCurve(0);
  const jittered = await runCurve(2);

  assert.equal(baseline.moves.length, 10);
  assert.equal(jittered.moves.length, 10);
  assert.deepEqual(baseline.moves[baseline.moves.length - 1], target);
  assert.deepEqual(jittered.moves[jittered.moves.length - 1], target);
  assert.deepEqual(baseline.stepSleeps, Array(9).fill(10));
  assert.deepEqual(jittered.stepSleeps, Array(9).fill(10));

  const maxDeviation = Math.max(
    ...baseline.moves
      .slice(0, -1)
      .map((pt) => perpendicularDistance(pt, start, target))
  );
  assert.ok(
    maxDeviation > 15,
    `expected significant perpendicular curve deviation, got ${maxDeviation}`
  );

  // Every intermediate point must differ from the unjittered baseline within the 2px bound.
  for (let i = 0; i < 9; i += 1) {
    const dx = Math.abs(jittered.moves[i].x - baseline.moves[i].x);
    const dy = Math.abs(jittered.moves[i].y - baseline.moves[i].y);
    assert.ok(
      dx > 0.5 && dx <= 2.01,
      `step ${i}: expected |dx| in (0.5, 2.01], got ${dx}`
    );
    assert.ok(
      dy > 0.5 && dy <= 2.01,
      `step ${i}: expected |dy| in (0.5, 2.01], got ${dy}`
    );
  }

  // Ease-in-out moves faster in the middle than at the start/end.
  const firstStepLen = Math.hypot(
    baseline.moves[0].x - start.x,
    baseline.moves[0].y - start.y
  );
  const midStepLen = Math.hypot(
    baseline.moves[4].x - baseline.moves[3].x,
    baseline.moves[4].y - baseline.moves[3].y
  );
  const lastStepLen = Math.hypot(
    baseline.moves[9].x - baseline.moves[8].x,
    baseline.moves[9].y - baseline.moves[8].y
  );
  assert.ok(
    midStepLen > firstStepLen * 3 && midStepLen > lastStepLen * 3,
    `expected ease-in-out velocity profile: first=${firstStepLen}, mid=${midStepLen}, last=${lastStepLen}`
  );
});

test("cursor position persists per page across consecutive click and type actions and stays isolated across pages", async () => {
  resetSensitiveState();
  const pageAMoves = [];
  const pageBMoves = [];
  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        throw new Error("click baseHandle should not run");
      },
    },
    {
      schema: { name: "browser_type" },
      async handle() {
        throw new Error("type baseHandle should not run");
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      clickDwellMinMs: 0,
      clickDwellMaxMs: 0,
      clickHoldMinMs: 0,
      clickHoldMaxMs: 0,
      clickMoveStepsMin: 8,
      clickMoveStepsMax: 8,
      clickMoveStepDelayMinMs: 0,
      clickMoveStepDelayMaxMs: 0,
      clickMoveJitterPx: 0,
      typeCharDelayMinMs: 0,
      typeCharDelayMaxMs: 0,
      sleep: async () => {},
      random: () => 0.5,
    }
  );
  const makePage = (moves) => ({
    viewportSize: () => ({ width: 1000, height: 1000 }),
    locator: () => ({ count: async () => 0 }),
    mouse: {
      move: async (x, y) => moves.push({ x, y }),
      down: async () => {},
      up: async () => {},
    },
    keyboard: {
      type: async () => {},
    },
  });
  const makeTab = (page, box) => ({
    modalStates: () => [],
    targetLocator: async () => ({
      selector: "#el",
      locator: {
        getAttribute: async () => "text",
        inputValue: async () => "",
        boundingBox: async () => box,
        evaluate: async () => ({ left: 0, top: 0 }),
        click: async () => {},
      },
    }),
    waitForCompletion: async (fn) => fn(),
    page,
  });

  const pageA = makePage(pageAMoves);
  const pageB = makePage(pageBMoves);

  // Action 1 on pageA: click target at center (120, 120).
  await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => makeTab(pageA, { x: 100, y: 100, width: 40, height: 40 }),
    },
    { target: "e1" },
    {},
    null
  );
  assert.deepEqual(pageAMoves[pageAMoves.length - 1], { x: 120, y: 120 });

  // Action 2 on pageA: type into target at center (130, 130). Since cursor was
  // tracked at (120, 120), the first step must start near (120, 120), NOT near
  // the viewport center (500, 500).
  const beforeTypeCount = pageAMoves.length;
  await browserTools[1].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => makeTab(pageA, { x: 110, y: 110, width: 40, height: 40 }),
    },
    { target: "e2", text: "a" },
    {},
    null
  );
  const typeFirstMove = pageAMoves[beforeTypeCount];
  assert.ok(
    Math.hypot(typeFirstMove.x - 120, typeFirstMove.y - 120) < 10,
    `expected type curve to continue from (120,120), got (${typeFirstMove.x},${typeFirstMove.y})`
  );
  assert.deepEqual(pageAMoves[pageAMoves.length - 1], { x: 130, y: 130 });

  // Separate pageB seeds independently near its viewport center (500, 500).
  await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => makeTab(pageB, { x: 100, y: 100, width: 40, height: 40 }),
    },
    { target: "e3" },
    {},
    null
  );
  assert.ok(
    Math.hypot(pageBMoves[0].x - 500, pageBMoves[0].y - 500) < 15,
    `expected fresh pageB to seed near (500,500), got (${pageBMoves[0].x},${pageBMoves[0].y})`
  );
});

test("curve movement aborts immediately when a modal opens mid-curve without firing remaining moves or updating cursor position", async () => {
  resetSensitiveState();
  const modalStates = [];
  const moves = [];
  let downCalls = 0;
  let baseHandleCalls = 0;
  const browserTools = [
    {
      schema: { name: "browser_click" },
      async handle() {
        baseHandleCalls += 1;
        return "fallback";
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      clickDwellMinMs: 0,
      clickDwellMaxMs: 0,
      clickHoldMinMs: 0,
      clickHoldMaxMs: 0,
      clickMoveStepsMin: 8,
      clickMoveStepsMax: 8,
      clickMoveStepDelayMinMs: 5,
      clickMoveStepDelayMaxMs: 5,
      clickMoveJitterPx: 0,
      sleep: async () => {
        if (moves.length === 2) {
          modalStates.push({ type: "dialog" });
        }
      },
      random: () => 0.5,
    }
  );
  const page = {
    viewportSize: () => ({ width: 1000, height: 1000 }),
    locator: () => ({ count: async () => 0 }),
    mouse: {
      move: async (x, y) => moves.push({ x, y }),
      down: async () => {
        downCalls += 1;
      },
      up: async () => {},
    },
  };
  const res = await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => modalStates,
        targetLocator: async () => ({
          selector: "#btn",
          locator: {
            boundingBox: async () => ({ x: 100, y: 100, width: 40, height: 40 }),
            evaluate: async () => ({ left: 0, top: 0 }),
            click: async () => {},
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page,
      }),
    },
    { target: "e1" },
    {},
    null
  );

  assert.equal(res, "fallback");
  assert.equal(baseHandleCalls, 1);
  assert.equal(downCalls, 0);
  assert.equal(moves.length, 2);

  // After modal dismissal, next click must re-seed from viewport center (500,500)
  // because the aborted move did not update the tracked cursor position.
  modalStates.length = 0;
  moves.length = 0;
  await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => modalStates,
        targetLocator: async () => ({
          selector: "#btn",
          locator: {
            boundingBox: async () => ({ x: 100, y: 100, width: 40, height: 40 }),
            evaluate: async () => ({ left: 0, top: 0 }),
            click: async () => {},
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page,
      }),
    },
    { target: "e1" },
    {},
    null
  );
  assert.ok(
    Math.hypot(moves[0].x - 500, moves[0].y - 500) < 15,
    `expected aborted move not to commit cursor position; got (${moves[0].x},${moves[0].y})`
  );
});

test("browser_type performs curved pointer move and mouse.down/hold/mouse.up before typing on empty input without fill('')", async () => {
  resetSensitiveState();
  const events = [];
  const moves = [];
  const browserTools = [
    {
      schema: { name: "browser_type" },
      async handle() {
        throw new Error("baseHandle should not run");
      },
    },
  ];
  hardenTools(
    { browserTools },
    {
      clickDwellMinMs: 50,
      clickDwellMaxMs: 50,
      clickHoldMinMs: 40,
      clickHoldMaxMs: 40,
      clickMoveStepsMin: 5,
      clickMoveStepsMax: 5,
      clickMoveStepDelayMinMs: 5,
      clickMoveStepDelayMaxMs: 5,
      clickMoveJitterPx: 0,
      typeCharDelayMinMs: 30,
      typeCharDelayMaxMs: 30,
      sleep: async (ms) => events.push(`sleep:${ms}`),
      random: () => 0.5,
    }
  );
  const page = {
    viewportSize: () => ({ width: 1200, height: 800 }),
    locator: () => ({ count: async () => 0 }),
    mouse: {
      move: async (x, y) => {
        moves.push({ x, y });
        events.push("move");
      },
      down: async (opts) => events.push(`down:${opts.button}:${opts.clickCount}`),
      up: async (opts) => events.push(`up:${opts.button}:${opts.clickCount}`),
    },
    keyboard: {
      press: async (k) => events.push(`press:${k}`),
      type: async (ch) => events.push(`type:${ch}`),
    },
  };
  await browserTools[0].handle(
    {
      redactSecrets: (s) => s,
      currentTab: () => ({
        modalStates: () => [],
        targetLocator: async () => ({
          selector: "#search",
          locator: {
            getAttribute: async () => "text",
            inputValue: async () => "",
            fill: async (v) => events.push(`fill:${v}`),
            focus: async () => events.push("focus"),
            boundingBox: async () => ({ x: 100, y: 100, width: 200, height: 40 }),
            evaluate: async () => ({ left: 0, top: 0 }),
            click: async () => events.push("trial"),
          },
        }),
        waitForCompletion: async (fn) => fn(),
        page,
      }),
    },
    { target: "e1", text: "ok" },
    { setIncludeSnapshot: () => events.push("snapshot") },
    null
  );

  assert.equal(moves.length, 5);
  assert.deepEqual(moves[moves.length - 1], { x: 200, y: 120 });
  assert.deepEqual(events, [
    "snapshot",
    "sleep:50",
    "move",
    "sleep:5",
    "move",
    "sleep:5",
    "move",
    "sleep:5",
    "move",
    "sleep:5",
    "move",
    "trial",
    "down:left:1",
    "sleep:40",
    "up:left:1",
    "type:o",
    "sleep:30",
    "type:k",
  ]);
});

test("browser_type falls back to locator.focus when click probe fails or mouse.down/up is unavailable", async () => {
  resetSensitiveState();
  for (const tc of [
    {
      name: "click probe returns null boundingBox",
      boundingBox: async () => null,
      mouse: {
        move: async () => {},
        down: async () => {
          throw new Error("mouse.down should not run");
        },
        up: async () => {
          throw new Error("mouse.up should not run");
        },
      },
    },
    {
      name: "mouse.down/up unavailable",
      boundingBox: async () => ({ x: 10, y: 10, width: 100, height: 30 }),
      makeMouse: (events) => ({
        move: async () => events.push("move"),
      }),
    },
  ]) {
    const events = [];
    const browserTools = [
      {
        schema: { name: "browser_type" },
        async handle() {
          throw new Error("baseHandle should not run");
        },
      },
    ];
    hardenTools(
      { browserTools },
      {
        clickDwellMinMs: 0,
        clickDwellMaxMs: 0,
        typeCharDelayMinMs: 0,
        typeCharDelayMaxMs: 0,
        sleep: async () => {},
        random: () => 0.5,
      }
    );
    const mouse = tc.makeMouse ? tc.makeMouse(events) : tc.mouse;
    await browserTools[0].handle(
      {
        redactSecrets: (s) => s,
        currentTab: () => ({
          modalStates: () => [],
          targetLocator: async () => ({
            selector: "#q",
            locator: {
              getAttribute: async () => "text",
              inputValue: async () => "",
              boundingBox: tc.boundingBox,
              evaluate: async () => ({ left: 0, top: 0 }),
              click: async () => events.push("trial"),
              focus: async () => events.push("focus"),
            },
          }),
          waitForCompletion: async (fn) => fn(),
          page: {
            locator: () => ({ count: async () => 0 }),
            mouse,
            keyboard: {
              type: async (ch) => events.push(`type:${ch}`),
            },
          },
        }),
      },
      { target: "e1", text: "hi" },
      {},
      null
    );
    assert.deepEqual(events, ["focus", "type:h", "type:i"], tc.name);
  }
});

test("browser_type clears pre-filled inputs after pointer focus when slowly is omitted and skips clearing on explicit slowly: true", async () => {
  resetSensitiveState();
  const makeHarness = ({
    initialValue,
    clearOnBackspace,
    throwSetSelectionRange = false,
    isContentEditable = false,
    tagName = "INPUT",
  }) => {
    let value = initialValue;
    let caret = 0;
    const events = [];
    const selectionCalls = [];
    const fakeEl = {
      tagName,
      isContentEditable,
      get value() {
        return isContentEditable ? undefined : value;
      },
      setSelectionRange: isContentEditable
        ? undefined
        : (start, end) => {
            if (throwSetSelectionRange) {
              throw new Error("InvalidStateError");
            }
            caret = end;
            selectionCalls.push([start, end]);
          },
      ownerDocument: {
        createRange: () => ({
          selectNodeContents: (node) => selectionCalls.push(["selectNodeContents", node === fakeEl]),
          collapse: (toStart) => selectionCalls.push(["collapse", toStart]),
        }),
        defaultView: {
          getSelection: () => ({
            removeAllRanges: () => selectionCalls.push(["removeAllRanges"]),
            addRange: () => {
              caret = value.length;
              selectionCalls.push(["addRange"]);
            },
          }),
        },
      },
    };
    const browserTools = [
      {
        schema: { name: "browser_type" },
        async handle() {
          throw new Error("baseHandle should not run");
        },
      },
    ];
    hardenTools(
      { browserTools },
      {
        clickDwellMinMs: 0,
        clickDwellMaxMs: 0,
        clickHoldMinMs: 0,
        clickHoldMaxMs: 0,
        clickMoveStepsMin: 2,
        clickMoveStepsMax: 2,
        clickMoveStepDelayMinMs: 0,
        clickMoveStepDelayMaxMs: 0,
        clickMoveJitterPx: 0,
        typeCharDelayMinMs: 0,
        typeCharDelayMaxMs: 0,
        sleep: async () => {},
        random: () => 0.5,
      }
    );
    let evalCalls = 0;
    const runType = (params) =>
      browserTools[0].handle(
        {
          redactSecrets: (s) => s,
          currentTab: () => ({
            modalStates: () => [],
            targetLocator: async () => ({
              selector: "#q",
              locator: {
                getAttribute: async () => "text",
                inputValue: async () => value,
                fill: async (v) => {
                  events.push(`fill:${v}`);
                  value = v;
                  caret = v.length;
                },
                boundingBox: async () => ({ x: 10, y: 10, width: 100, height: 30 }),
                evaluate: async (fn) => {
                  evalCalls += 1;
                  // Call 1 in humanizeClick reads borders; later calls run moveCaretToEnd.
                  if (evalCalls === 1) {
                    return { left: 0, top: 0 };
                  }
                  events.push("moveCaretToEnd");
                  return fn(fakeEl);
                },
                click: async () => {},
              },
            }),
            waitForCompletion: async (fn) => fn(),
            page: {
              locator: () => ({ count: async () => 0 }),
              mouse: {
                move: async () => events.push("move"),
                down: async () => events.push("down"),
                up: async () => {
                  // Simulate browser placing caret in the middle of existing text on click.
                  caret = Math.floor(value.length / 2);
                  events.push("up");
                },
              },
              keyboard: {
                press: async (k) => {
                  events.push(`press:${k}`);
                  if (k === "End") {
                    caret = value.length;
                  }
                  if (clearOnBackspace && k === "Backspace") {
                    value = "";
                    caret = 0;
                  }
                },
                type: async (ch) => {
                  events.push(`type:${ch}`);
                  value = value.slice(0, caret) + ch + value.slice(caret);
                  caret += ch.length;
                },
              },
            },
          }),
        },
        params,
        {},
        null
      );
    return { runType, events, selectionCalls, getValue: () => value };
  };

  // Pre-filled input cleared via select-all + Backspace after pointer focus (no synthetic fill).
  const kbClear = makeHarness({ initialValue: "old", clearOnBackspace: true });
  await kbClear.runType({ target: "e1", text: "new" });
  assert.equal(kbClear.getValue(), "new");
  assert.deepEqual(kbClear.events, [
    "move",
    "move",
    "down",
    "up",
    "press:ControlOrMeta+a",
    "press:Backspace",
    "type:n",
    "type:e",
    "type:w",
  ]);

  // Pre-filled input falls back to fill("") after focus when Backspace did not clear value.
  const fallbackClear = makeHarness({ initialValue: "old", clearOnBackspace: false });
  await fallbackClear.runType({ target: "e1", text: "new" });
  assert.equal(fallbackClear.getValue(), "new");
  assert.deepEqual(fallbackClear.events, [
    "move",
    "move",
    "down",
    "up",
    "press:ControlOrMeta+a",
    "press:Backspace",
    "fill:",
    "type:n",
    "type:e",
    "type:w",
  ]);

  // Explicit slowly: true appends at the end instead of splicing at the click caret.
  const explicit = makeHarness({ initialValue: "hello world", clearOnBackspace: true });
  await explicit.runType({ target: "e1", text: "NEW", slowly: true });
  assert.equal(explicit.getValue(), "hello worldNEW");
  assert.deepEqual(explicit.selectionCalls, [[11, 11]]);
  assert.deepEqual(explicit.events, [
    "move",
    "move",
    "down",
    "up",
    "moveCaretToEnd",
    "type:N",
    "type:E",
    "type:W",
  ]);

  // Non-text INPUT (e.g. email/number) where setSelectionRange throws falls back to End key.
  const emailAppend = makeHarness({
    initialValue: "a@b.com",
    clearOnBackspace: true,
    throwSetSelectionRange: true,
    tagName: "INPUT",
  });
  await emailAppend.runType({ target: "e1", text: "!", slowly: true });
  assert.equal(emailAppend.getValue(), "a@b.com!");
  assert.deepEqual(emailAppend.events, [
    "move",
    "move",
    "down",
    "up",
    "moveCaretToEnd",
    "press:End",
    "type:!",
  ]);

  // contentEditable element collapses selection range to the end before typing.
  const editableAppend = makeHarness({
    initialValue: "line1\nline2",
    clearOnBackspace: true,
    isContentEditable: true,
    tagName: "DIV",
  });
  await editableAppend.runType({ target: "e1", text: "!", slowly: true });
  assert.equal(editableAppend.getValue(), "line1\nline2!");
  assert.deepEqual(editableAppend.selectionCalls, [
    ["selectNodeContents", true],
    ["collapse", false],
    ["removeAllRanges"],
    ["addRange"],
  ]);
});
