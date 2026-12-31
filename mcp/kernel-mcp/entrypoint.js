#!/usr/bin/env node
"use strict";

const fs = require("fs");
const path = require("path");

const DEFAULT_CONFIG_PATHS = ["/config/config.yaml", "/local/config.yaml"];

// Default tools removed before MCP registration to prevent arbitrary JS
// execution and network-buffer auth/body disclosure. browser_file_upload is
// enabled strictly for in-band CDP payloads and rejects server-local paths.
const DISABLED_TOOLS = new Set([
  "browser_run_code_unsafe",
  "browser_evaluate",
  "browser_network_request",
  "browser_network_requests",
]);

// Keep decoded payloads safely under patchright-core's 4 MB HTTP message cap
// after base64 expansion (~33%) and JSON-RPC framing overhead.
const MAX_UPLOAD_TOTAL_BYTES = 2621440;
const STRICT_BASE64_RE =
  /^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/;
const EXTENSION_MIME_TYPES = {
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".webp": "image/webp",
  ".gif": "image/gif",
  ".svg": "image/svg+xml",
  ".pdf": "application/pdf",
  ".txt": "text/plain",
  ".csv": "text/csv",
  ".json": "application/json",
  ".md": "text/markdown",
};

const CARD_PATTERN = /\b(?:\d[ -]*?){13,16}\b/g;
const SENSITIVE_FIELD_RE =
  /password|passcode|passphrase|secret|otp|2fa|mfa|totp|cvv|cvc|csc|security.?code|pin\b|card.?num|ssn|routing.?num|account.?num/i;
const SENSITIVE_AUTOCOMPLETE_RE = /password|one-time-code|^cc-(?:number|csc)$/i;
const SENSITIVE_INPUT_SELECTOR =
  'input[type="password"], input[autocomplete*="password" i], input[autocomplete="one-time-code" i], input[autocomplete="cc-number" i], input[autocomplete="cc-csc" i]';
const REF_TOKEN_RE = /\[ref=([^\]]+)\]/;
const NAVIGATION_TOOLS = new Set(["browser_navigate", "browser_navigate_back"]);
const MAX_TRACKED_SECRETS = 128;
const MAX_TRACKED_TARGETS = 64;
const MAX_DOM_SENSITIVE_INPUTS = 16;
const DEFAULT_DOM_SCAN_TIMEOUT_MS = 2000;
const SENSITIVE_PROBE_TIMEOUT_MS = 1500;
const DEFAULT_CLICK_DWELL_MIN_MS = 250;
const DEFAULT_CLICK_DWELL_MAX_MS = 650;
const DEFAULT_CLICK_HOLD_MIN_MS = 40;
const DEFAULT_CLICK_HOLD_MAX_MS = 100;
const DEFAULT_CLICK_MOVE_STEPS_MIN = 6;
const DEFAULT_CLICK_MOVE_STEPS_MAX = 14;
const DEFAULT_CLICK_MOVE_STEP_DELAY_MIN_MS = 4;
const DEFAULT_CLICK_MOVE_STEP_DELAY_MAX_MS = 18;
const DEFAULT_CLICK_MOVE_JITTER_PX = 2.5;
const DEFAULT_VIEWPORT_WIDTH = 1280;
const DEFAULT_VIEWPORT_HEIGHT = 720;
const DEFAULT_CLICK_PROBE_TIMEOUT_MS = 1000;
const DEFAULT_TYPE_CHAR_DELAY_MIN_MS = 35;
const DEFAULT_TYPE_CHAR_DELAY_MAX_MS = 125;
const DEFAULT_TYPE_SUBMIT_DELAY_MIN_MS = 150;
const DEFAULT_TYPE_SUBMIT_DELAY_MAX_MS = 350;
const DEFAULT_TYPE_MAX_TOTAL_DELAY_MS = 10000;
const DEFAULT_NAVIGATE_SETTLE_MS = 1500;
const TIMED_OUT = Symbol("timed_out");
const CDP_RETRY_MAX_ATTEMPTS = 4;
const CDP_RETRY_BASE_DELAY_MS = 500;
const CDP_RETRY_MAX_DELAY_MS = 4000;
const TRANSIENT_CDP_ERROR_CODES = new Set([
  "ECONNREFUSED",
  "ECONNRESET",
  "ETIMEDOUT",
]);
const NON_TRANSIENT_CDP_ERROR_CODES = new Set(["ERR_INVALID_URL", "ABORT_ERR"]);
const NON_TRANSIENT_CDP_STATUSES = new Set([400, 401, 403, 404]);
const TRANSIENT_CDP_STATUSES = new Set([502, 503]);
const NON_TRANSIENT_CDP_HTTP_RE =
  /\b(?:http|status(?:\s+code)?|response(?:\s+code)?|unexpected\s+(?:status|server\s+response))[:\s]*(?:400|401|403|404)\b|\b(?:400\s+bad\s+request|401\s+unauthorized|403\s+forbidden|404\s+not\s+found)\b/i;
const TRANSIENT_CDP_MESSAGE_RE =
  /(?:^\s*(?:502|503)\s*$|\b(?:http|status(?:\s+code)?|response(?:\s+code)?|unexpected\s+(?:status|server\s+response))[:\s]*(?:502|503)\b|\b(?:bad\s+gateway|service\s+unavailable)\b|\b(?:ECONNREFUSED|ECONNRESET|ETIMEDOUT)\b|socket hang up|\bwebsocket\b.*(?:handshake|error|was closed before the connection was established|is not open|connection (?:failed|closed))|\btarget page,\s*context or browser has been closed\b|\bbrowser has been closed\b)/i;

// Shared across all MCP sessions in the process because kernel-mcp connects
// to one shared browser context (--shared-browser-context).
const sharedSecrets = new Set();
const wrappedContexts = new WeakSet();
const contextSensitiveTargets = new WeakMap();
const pageCursorPositions = new WeakMap();
const wrappedBrowserTypes = new WeakSet();

function stripInlineComment(raw) {
  let quote = null;
  let escaped = false;
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (quote) {
      if (escaped) {
        escaped = false;
      } else if (ch === "\\" && quote === '"') {
        escaped = true;
      } else if (ch === quote) {
        quote = null;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (ch === "#" && (i === 0 || /\s/.test(raw[i - 1]))) {
      return raw.slice(0, i);
    }
  }
  return raw;
}

function stripQuotes(value) {
  let v = String(value).trim();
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
    result[key] = stripQuotes(stripInlineComment(trimmed.slice(colonIdx + 1)));
  }
  return result;
}

function readFirstConfig(
  configPaths = DEFAULT_CONFIG_PATHS,
  readFileSync = fs.readFileSync
) {
  for (const candidate of configPaths) {
    if (!candidate) {
      continue;
    }
    try {
      const content = readFileSync(candidate, "utf8");
      if (String(content).trim()) {
        return parseSimpleYaml(content);
      }
    } catch (_) {
      // Try next candidate path.
    }
  }
  return {};
}

function formatEndpoint(host, port) {
  if (/^(https?|wss?):\/\//i.test(host)) {
    return host;
  }
  const formattedHost =
    host.includes(":") && !host.startsWith("[") ? `[${host}]` : host;
  return `http://${formattedHost}:${port}`;
}

function parseConfig(env = process.env, options = {}) {
  const configPaths =
    options.configPaths ||
    (env.CONFIG_PATH
      ? [env.CONFIG_PATH, ...DEFAULT_CONFIG_PATHS]
      : DEFAULT_CONFIG_PATHS);
  const readFileSync = options.readFileSync || fs.readFileSync;
  const yaml = readFirstConfig(configPaths, readFileSync);

  const cdpHost = (env.CDP_HOST || yaml.cdp_host || "").trim();
  const cdpPort = (env.CDP_PORT || yaml.cdp_port || "9222").trim();
  const explicitEndpoint = (env.CDP_ENDPOINT || "").trim();

  let cdpEndpoint = explicitEndpoint;
  if (!cdpEndpoint) {
    if (!cdpHost) {
      throw new Error("cdp_host (or CDP_HOST / CDP_ENDPOINT) is required");
    }
    cdpEndpoint = formatEndpoint(cdpHost, cdpPort);
  }

  const port = (env.PORT || yaml.port || "8080").trim();
  const caps = (env.PATCHRIGHT_CAPS || yaml.caps || "").trim();

  return {
    cdpEndpoint,
    port,
    caps,
  };
}

function buildArgs(config) {
  const args = [
    "--cdp-endpoint",
    String(config.cdpEndpoint),
    "--host",
    "0.0.0.0",
    "--port",
    String(config.port),
    "--allowed-hosts",
    "*",
    "--shared-browser-context",
    "--codegen",
    "none",
    "--no-webmcp",
  ];
  if (config.caps) {
    args.push("--caps", String(config.caps));
  }
  return args;
}

function sanitizeCardNumbers(text) {
  if (!text) {
    return "";
  }
  return String(text).replace(CARD_PATTERN, (match) => {
    let digits = 0;
    for (let i = 0; i < match.length; i += 1) {
      const ch = match.charCodeAt(i);
      if (ch >= 48 && ch <= 57) {
        digits += 1;
      }
    }
    return digits >= 13 && digits <= 16 ? "[REDACTED_CARD]" : match;
  });
}

function addBounded(set, value, maxSize) {
  if (set.has(value)) {
    set.delete(value);
  } else if (set.size >= maxSize) {
    const oldest = set.values().next().value;
    set.delete(oldest);
  }
  set.add(value);
}

function recordSecret(value, minLength) {
  if (typeof value !== "string" || value.length < minLength) {
    return;
  }
  addBounded(sharedSecrets, value, MAX_TRACKED_SECRETS);
}

function getSensitiveTargets(context) {
  let set = contextSensitiveTargets.get(context);
  if (!set) {
    set = new Set();
    contextSensitiveTargets.set(context, set);
  }
  return set;
}

function recordSensitiveTarget(context, target) {
  if (!context || typeof target !== "string" || !target.trim()) {
    return;
  }
  addBounded(getSensitiveTargets(context), target.trim(), MAX_TRACKED_TARGETS);
}

function scanDoubleQuoted(str, start) {
  let i = start + 1;
  while (i < str.length) {
    const ch = str[i];
    if (ch === "\\") {
      i += 2;
      continue;
    }
    if (ch === '"') {
      return i + 1;
    }
    i += 1;
  }
  return -1;
}

function scanSingleQuotedYaml(str, start) {
  let i = start + 1;
  while (i < str.length) {
    if (str[i] === "'") {
      if (str[i + 1] === "'") {
        i += 2;
        continue;
      }
      return i + 1;
    }
    i += 1;
  }
  return -1;
}

function scanFieldKey(str, start) {
  const roleMatch = str
    .slice(start)
    .match(/^(?:textbox|spinbutton|searchbox|combobox)\b/);
  if (!roleMatch) {
    return null;
  }
  let i = start + roleMatch[0].length;
  while (i < str.length && (str[i] === " " || str[i] === "\t")) {
    i += 1;
  }
  if (str[i] === '"') {
    const end = scanDoubleQuoted(str, i);
    if (end === -1) {
      return null;
    }
    i = end;
  }
  const attrsStart = i;
  while (i < str.length) {
    const wsStart = i;
    while (i < str.length && (str[i] === " " || str[i] === "\t")) {
      i += 1;
    }
    if (str[i] !== "[") {
      i = wsStart;
      break;
    }
    const close = str.indexOf("]", i + 1);
    if (close === -1) {
      return null;
    }
    i = close + 1;
  }
  return {
    key: str.slice(start, i),
    attrs: str.slice(attrsStart, i),
    end: i,
  };
}

function splitSnapshotFieldLine(line) {
  const listMatch = line.match(/^(\s*)-\s+/);
  if (!listMatch) {
    return null;
  }
  const indent = listMatch[1].length;
  const keyStart = listMatch[0].length;
  let headerEnd;
  let attrs;

  // patchright-core's yamlEscapeKeyIfNeeded single-quotes keys containing ": ".
  if (line[keyStart] === "'") {
    const quoteEnd = scanSingleQuotedYaml(line, keyStart);
    if (quoteEnd === -1) {
      return null;
    }
    const unescaped = line
      .slice(keyStart + 1, quoteEnd - 1)
      .replaceAll("''", "'");
    const parsed = scanFieldKey(unescaped, 0);
    if (!parsed || parsed.end !== unescaped.length) {
      return null;
    }
    headerEnd = quoteEnd;
    attrs = parsed.attrs;
  } else {
    const parsed = scanFieldKey(line, keyStart);
    if (!parsed) {
      return null;
    }
    headerEnd = parsed.end;
    attrs = parsed.attrs;
  }

  const header = line.slice(0, headerEnd);
  const rest = line.slice(headerEnd);
  const sepMatch = rest.match(/^([ \t]*:[ \t]*)(.*)$/);
  if (!sepMatch) {
    if (rest.trim() !== "") {
      return null;
    }
    return {
      indent,
      header,
      attrs,
      isContainer: false,
      prefix: null,
      value: null,
    };
  }
  const value = sepMatch[2];
  if (!value.trim()) {
    return {
      indent,
      header,
      attrs,
      isContainer: true,
      prefix: null,
      value: null,
    };
  }
  return {
    indent,
    header,
    attrs,
    isContainer: false,
    prefix: header + sepMatch[1],
    value,
  };
}

function sanitizeSensitiveSnapshotLines(text, sensitiveTargets) {
  if (!text) {
    return "";
  }
  let activeSensitiveIndent = null;
  return String(text)
    .split("\n")
    .map((line) => {
      if (!line.trim()) {
        return line;
      }
      const lineIndent = line.match(/^(\s*)/)[1].length;
      if (
        activeSensitiveIndent !== null &&
        lineIndent <= activeSensitiveIndent
      ) {
        activeSensitiveIndent = null;
      }

      const parts = splitSnapshotFieldLine(line);
      if (parts) {
        const refMatch = parts.attrs.match(REF_TOKEN_RE);
        const isTrackedTarget =
          Boolean(refMatch) &&
          Boolean(sensitiveTargets) &&
          sensitiveTargets.has(refMatch[1]);
        if (isTrackedTarget || SENSITIVE_FIELD_RE.test(parts.header)) {
          if (parts.value !== null) {
            return `${parts.prefix}[REDACTED_SECRET]`;
          }
          if (parts.isContainer && activeSensitiveIndent === null) {
            activeSensitiveIndent = parts.indent;
          }
          return line;
        }
      }

      if (activeSensitiveIndent !== null) {
        const textMatch = line.match(/^(\s*-\s+text:\s*)(.+)$/);
        if (textMatch) {
          const val = textMatch[2].trim();
          if (val && val !== '""' && val !== "''") {
            return `${textMatch[1]}[REDACTED_SECRET]`;
          }
        }
      }
      return line;
    })
    .join("\n");
}

function ensureContextRedactor(context) {
  if (!context || wrappedContexts.has(context)) {
    return;
  }
  wrappedContexts.add(context);
  const origRedact =
    typeof context.redactSecrets === "function"
      ? context.redactSecrets.bind(context)
      : (text) => text;

  context.redactSecrets = (text) => {
    let out = origRedact(text);
    if (typeof out !== "string" || !out) {
      return out;
    }
    out = sanitizeSensitiveSnapshotLines(
      out,
      contextSensitiveTargets.get(context)
    );
    if (sharedSecrets.size > 0) {
      const ordered = Array.from(sharedSecrets).sort(
        (a, b) => b.length - a.length
      );
      for (const secret of ordered) {
        out = out.replaceAll(secret, "[REDACTED_SECRET]");
      }
    }
    return sanitizeCardNumbers(out);
  };
}

function hasPendingModalState(tab) {
  if (!tab || typeof tab.modalStates !== "function") {
    return false;
  }
  const states = tab.modalStates();
  return Array.isArray(states) && states.length > 0;
}

function withTimeout(promise, timeoutMs) {
  let timer;
  const timeout = new Promise((resolve) => {
    timer = setTimeout(() => resolve(TIMED_OUT), timeoutMs);
    if (typeof timer.unref === "function") {
      timer.unref();
    }
  });
  return Promise.race([
    Promise.resolve(promise).catch(() => TIMED_OUT),
    timeout,
  ]).finally(() => {
    if (timer) {
      clearTimeout(timer);
    }
  });
}

async function isSensitiveTarget(tab, target, label, timeoutMs = SENSITIVE_PROBE_TIMEOUT_MS) {
  if (
    tab &&
    !hasPendingModalState(tab) &&
    typeof tab.targetLocator === "function" &&
    target
  ) {
    try {
      const probe = async () => {
        const resolved = await tab.targetLocator({ target, element: label });
        const locator = resolved && resolved.locator;
        if (locator && typeof locator.getAttribute === "function") {
          const typeAttr = String(
            (await locator.getAttribute("type", { timeout: 1000 })) || ""
          ).toLowerCase();
          if (typeAttr === "password") {
            return { sensitive: true, minLength: 4 };
          }
          const autoAttr = String(
            (await locator.getAttribute("autocomplete", { timeout: 1000 })) ||
              ""
          ).toLowerCase();
          if (SENSITIVE_AUTOCOMPLETE_RE.test(autoAttr)) {
            return { sensitive: true, minLength: 4 };
          }
        }
        return null;
      };
      const result = await withTimeout(probe(), timeoutMs);
      if (result && result !== TIMED_OUT) {
        return result;
      }
    } catch (_) {
      // Fall back to label heuristic; upstream handler reports locator errors.
    }
  }
  if (label && SENSITIVE_FIELD_RE.test(String(label))) {
    return { sensitive: true, minLength: 6 };
  }
  return { sensitive: false, minLength: 0 };
}

async function captureDynamicSecrets(toolName, context, params, timeoutMs) {
  if (
    !params ||
    (toolName !== "browser_type" && toolName !== "browser_fill_form")
  ) {
    return;
  }
  const tab =
    typeof context.currentTab === "function" ? context.currentTab() : null;
  if (hasPendingModalState(tab)) {
    return;
  }
  if (toolName === "browser_type") {
    const check = await isSensitiveTarget(
      tab,
      params.target,
      params.element,
      timeoutMs
    );
    if (check.sensitive) {
      recordSensitiveTarget(context, params.target);
      recordSecret(params.text, check.minLength);
    }
    return;
  }
  const fields = Array.isArray(params.fields) ? params.fields : [];
  for (const field of fields) {
    if (hasPendingModalState(tab)) {
      return;
    }
    const check = await isSensitiveTarget(
      tab,
      field.target,
      field.name,
      timeoutMs
    );
    if (check.sensitive) {
      recordSensitiveTarget(context, field.target);
      recordSecret(field.value, check.minLength);
    }
  }
}

async function collectPageSensitiveValues(
  context,
  timeoutMs = DEFAULT_DOM_SCAN_TIMEOUT_MS
) {
  const tab =
    typeof context.currentTab === "function" ? context.currentTab() : null;
  if (!tab || hasPendingModalState(tab)) {
    return;
  }
  const page = tab.page;
  if (!page || typeof page.locator !== "function") {
    return;
  }
  let stopped = false;
  const deadline = Date.now() + timeoutMs;
  const scan = async () => {
    try {
      const loc = page.locator(SENSITIVE_INPUT_SELECTOR);
      const rawCount = await loc.count();
      if (stopped || Date.now() >= deadline || hasPendingModalState(tab)) {
        return;
      }
      const count = Math.min(rawCount, MAX_DOM_SENSITIVE_INPUTS);
      for (let i = 0; i < count; i += 1) {
        const remaining = deadline - Date.now();
        if (stopped || remaining <= 0 || hasPendingModalState(tab)) {
          return;
        }
        const item = loc.nth(i);
        const val = await item.inputValue({ timeout: Math.min(500, remaining) });
        if (!val) {
          continue;
        }
        const attrRemaining = deadline - Date.now();
        if (stopped || attrRemaining <= 0 || hasPendingModalState(tab)) {
          return;
        }
        const typeAttr = String(
          (await item.getAttribute("type", {
            timeout: Math.min(500, attrRemaining),
          })) || ""
        ).toLowerCase();
        // Keep short non-password values (e.g. 3-digit CVVs) out of global
        // replacement; snapshot lines blank those at the field level instead.
        const minLength = typeAttr === "password" ? 4 : 6;
        recordSecret(val, minLength);
      }
    } catch (_) {
      // Best-effort DOM scan; never fail a browser action if page is navigating.
    }
  };
  await withTimeout(scan(), timeoutMs);
  stopped = true;
}

function resetSensitiveState() {
  sharedSecrets.clear();
}

function inferMimeType(fileName) {
  const ext = path.extname(fileName).toLowerCase();
  return EXTENSION_MIME_TYPES[ext] || "application/octet-stream";
}

function decodeUploadFiles(files, maxTotalBytes = MAX_UPLOAD_TOTAL_BYTES) {
  if (!Array.isArray(files)) {
    throw new Error("files must be an array");
  }
  const payloads = [];
  let totalBytes = 0;

  for (let i = 0; i < files.length; i += 1) {
    const entry = files[i];
    if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
      throw new Error(`Invalid file entry at index ${i}: expected object`);
    }
    if (typeof entry.name !== "string") {
      throw new Error(
        `Invalid file entry at index ${i}: name must be a string`
      );
    }
    const baseName = path.basename(entry.name.replace(/\\/g, "/"));
    if (
      !baseName ||
      !baseName.trim() ||
      baseName === "." ||
      baseName === ".." ||
      baseName.includes("\0")
    ) {
      throw new Error(`Invalid file entry at index ${i}: invalid filename`);
    }
    if (typeof entry.contentBase64 !== "string") {
      throw new Error(
        `Invalid file entry at index ${i}: contentBase64 must be a string`
      );
    }
    const contentBase64 = entry.contentBase64;
    if (!STRICT_BASE64_RE.test(contentBase64)) {
      throw new Error(
        `Invalid file entry at index ${i}: contentBase64 is not valid base64`
      );
    }
    const padding = contentBase64.endsWith("==")
      ? 2
      : contentBase64.endsWith("=")
        ? 1
        : 0;
    const decodedLength = (contentBase64.length / 4) * 3 - padding;
    if (totalBytes + decodedLength > maxTotalBytes) {
      throw new Error(
        `Total uploaded file size exceeds maximum of ${maxTotalBytes} bytes`
      );
    }
    const buffer = Buffer.from(contentBase64, "base64");
    if (
      buffer.length !== decodedLength ||
      buffer.toString("base64") !== contentBase64
    ) {
      throw new Error(
        `Invalid file entry at index ${i}: contentBase64 is not valid base64`
      );
    }
    totalBytes += buffer.length;

    let mimeType;
    if (
      entry.mimeType === undefined ||
      entry.mimeType === null ||
      entry.mimeType === ""
    ) {
      mimeType = inferMimeType(baseName);
    } else if (typeof entry.mimeType === "string") {
      mimeType = entry.mimeType.trim() || inferMimeType(baseName);
    } else {
      throw new Error(
        `Invalid file entry at index ${i}: mimeType must be a string`
      );
    }

    payloads.push({
      name: baseName,
      mimeType,
      buffer,
    });
  }

  return payloads;
}

function loadZod(options = {}) {
  if (options.zod) {
    return options.zod;
  }
  try {
    return require("patchright-core/lib/utilsBundle").z || null;
  } catch (_) {
    return null;
  }
}

// Keep `paths` in the schema for standard Playwright MCP ergonomics: eri's
// loopback TraceProxy (Vanadis build build-1798270994-72d35b5f, chunk 2)
// intercepts tools/call for browser_file_upload and rewrites agent-local
// `paths` into in-band `files` payloads before forwarding to kernel-mcp.
// kernel-mcp itself never reads server-local disk paths.
function extendFileUploadSchema(schema, z) {
  if (!schema || !z || typeof z.object !== "function") {
    return schema;
  }
  const fileItemSchema = z.object({
    name: z.string().min(1).describe("Filename for the uploaded file."),
    mimeType: z
      .string()
      .optional()
      .describe(
        "Optional MIME type; inferred from filename extension when omitted."
      ),
    contentBase64: z.string().describe("Standard base64-encoded file contents."),
  });
  const filesField = z
    .array(fileItemSchema)
    .optional()
    .describe(
      "In-band file payloads transferred over CDP (max 2.5 MiB total decoded)."
    );
  if (schema.inputSchema && typeof schema.inputSchema.extend === "function") {
    return {
      ...schema,
      inputSchema: schema.inputSchema.extend({ files: filesField }),
    };
  }
  return {
    ...schema,
    inputSchema: z.object({
      paths: z
        .array(z.string())
        .optional()
        .describe(
          "The absolute paths to the files to upload. Can be single file or multiple files. If omitted, file chooser is cancelled."
        ),
      files: filesField,
    }),
  };
}

const SLOW_TYPE_MAX_CHARS = 500;
const VALUE_INPUT_TYPES = new Set([
  "date",
  "time",
  "datetime-local",
  "month",
  "week",
  "color",
  "range",
]);

function extendBrowserTypeSchema(schema, z) {
  if (
    !schema ||
    !z ||
    !schema.inputSchema ||
    typeof schema.inputSchema.extend !== "function"
  ) {
    return schema;
  }
  return {
    ...schema,
    inputSchema: schema.inputSchema.extend({
      slowly: z
        .boolean()
        .optional()
        .describe(
          "Type one character at a time (default: true for single-line text up to 500 characters; the field is cleared first so it ends up containing exactly text). Multi-line or longer text defaults to false. Date, time, datetime-local, month, week, color and range inputs also default to false. Clearing happens only when slowly is omitted; an explicit true types into the field without clearing existing content. Pass false to fill the entire text at once."
        ),
    }),
  };
}

async function handleFileUpload(context, params, response) {
  const tab = await context.ensureTab();
  const modalStates =
    tab && typeof tab.modalStates === "function" ? tab.modalStates() : [];
  const modalState = Array.isArray(modalStates)
    ? modalStates.find((state) => state && state.type === "fileChooser")
    : null;
  const blockingStates = Array.isArray(modalStates)
    ? modalStates.filter((state) => state && state.type !== "fileChooser")
    : [];
  const skillMode = Boolean(
    context && context.config && context.config.skillMode
  );

  if (!modalState) {
    const msg = skillMode
      ? `${(response && response.commandName) || "This command"} requires an open file chooser.`
      : 'Error: The tool "browser_file_upload" can only be used when there is related modal state present.';
    response.addError(msg);
    return;
  }
  if (blockingStates.length > 0) {
    const msg = skillMode
      ? blockingStates
          .map(
            (state) =>
              `${(response && response.commandName) || "This command"} is blocked by an open ${state.description}; run ${state.clearedBy && state.clearedBy.skill} first.`
          )
          .join("\n")
      : 'Error: Tool "browser_file_upload" does not handle the modal state.';
    response.addError(msg);
    return;
  }

  const hasPaths =
    Array.isArray(params && params.paths) && params.paths.length > 0;
  const hasFiles =
    Array.isArray(params && params.files) && params.files.length > 0;

  // Never read server-local disk paths on kernel-mcp.
  if (hasPaths && !hasFiles) {
    response.addError(
      'Error: "browser_file_upload" requires in-band "files" payloads rather than server-local "paths".'
    );
    return;
  }

  // Omitting both files and paths (or passing empty files) cancels the chooser.
  if (!hasFiles) {
    response.setIncludeSnapshot();
    tab.clearModalState(modalState);
    return;
  }

  let payloads;
  try {
    payloads = decodeUploadFiles(params.files, MAX_UPLOAD_TOTAL_BYTES);
  } catch (err) {
    response.addError(err instanceof Error ? err.message : String(err));
    return;
  }

  const runUpload = async () => {
    response.setIncludeSnapshot();
    tab.clearModalState(modalState);
    try {
      await tab.waitForCompletion(async () => {
        await modalState.fileChooser.setFiles(payloads);
      });
    } catch (err) {
      if (typeof tab.setModalState === "function") {
        tab.setModalState(modalState);
      }
      response.addError(err instanceof Error ? err.message : String(err));
    }
  };

  if (typeof tab.raceAgainstNewModalState === "function") {
    await tab.raceAgainstNewModalState(runUpload);
    return;
  }
  await runUpload();
}

function resolveCursorStart(page, random) {
  const cached = page ? pageCursorPositions.get(page) : null;
  if (cached && Number.isFinite(cached.x) && Number.isFinite(cached.y)) {
    return { x: cached.x, y: cached.y };
  }
  let width = DEFAULT_VIEWPORT_WIDTH;
  let height = DEFAULT_VIEWPORT_HEIGHT;
  if (page && typeof page.viewportSize === "function") {
    try {
      const vp = page.viewportSize();
      if (
        vp &&
        Number.isFinite(vp.width) &&
        vp.width > 0 &&
        Number.isFinite(vp.height) &&
        vp.height > 0
      ) {
        width = vp.width;
        height = vp.height;
      }
    } catch {
      // Fall back to default viewport dimensions.
    }
  }
  return {
    x: width * (0.2 + random() * 0.6),
    y: height * (0.2 + random() * 0.6),
  };
}

function easeInOutCubic(t) {
  return t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
}

async function moveCursorAlongCurve(tab, targetX, targetY, steps, options = {}) {
  const page = tab && tab.page;
  const mouse = page && page.mouse;
  if (
    !tab ||
    !page ||
    !mouse ||
    typeof mouse.move !== "function" ||
    hasPendingModalState(tab) ||
    !Number.isFinite(targetX) ||
    !Number.isFinite(targetY)
  ) {
    return false;
  }

  const totalSteps = Math.max(1, Math.floor(steps));
  const probeTimeoutMs =
    typeof options.clickProbeTimeoutMs === "number" &&
    Number.isFinite(options.clickProbeTimeoutMs) &&
    options.clickProbeTimeoutMs > 0
      ? options.clickProbeTimeoutMs
      : DEFAULT_CLICK_PROBE_TIMEOUT_MS;
  const minStepDelay =
    typeof options.clickMoveStepDelayMinMs === "number" &&
    Number.isFinite(options.clickMoveStepDelayMinMs)
      ? Math.max(0, options.clickMoveStepDelayMinMs)
      : DEFAULT_CLICK_MOVE_STEP_DELAY_MIN_MS;
  const maxStepDelay =
    typeof options.clickMoveStepDelayMaxMs === "number" &&
    Number.isFinite(options.clickMoveStepDelayMaxMs)
      ? Math.max(minStepDelay, options.clickMoveStepDelayMaxMs)
      : Math.max(minStepDelay, DEFAULT_CLICK_MOVE_STEP_DELAY_MAX_MS);
  const jitterPx =
    typeof options.clickMoveJitterPx === "number" &&
    Number.isFinite(options.clickMoveJitterPx)
      ? Math.max(0, options.clickMoveJitterPx)
      : DEFAULT_CLICK_MOVE_JITTER_PX;
  const sleep =
    typeof options.sleep === "function" ? options.sleep : defaultSleep;
  const random =
    typeof options.random === "function" ? options.random : Math.random;

  const start = resolveCursorStart(page, random);
  const dx = targetX - start.x;
  const dy = targetY - start.y;
  const dist = Math.hypot(dx, dy);

  // Offset the quadratic Bezier control point perpendicular to start -> target.
  const nx = dist > 0.001 ? -dy / dist : 0;
  const ny = dist > 0.001 ? dx / dist : 0;
  const tCtrl = 0.3 + random() * 0.4;
  const arcSign = random() < 0.5 ? -1 : 1;
  const arcMagnitude = Math.min(dist * (0.1 + random() * 0.15), 160);
  const ctrlX = start.x + dx * tCtrl + nx * arcSign * arcMagnitude;
  const ctrlY = start.y + dy * tCtrl + ny * arcSign * arcMagnitude;

  const points = [];
  for (let i = 1; i <= totalSteps; i += 1) {
    if (i === totalSteps) {
      points.push({ x: targetX, y: targetY });
      continue;
    }
    const t = easeInOutCubic(i / totalSteps);
    const inv = 1 - t;
    const baseX = inv * inv * start.x + 2 * inv * t * ctrlX + t * t * targetX;
    const baseY = inv * inv * start.y + 2 * inv * t * ctrlY + t * t * targetY;
    const stepJitterX = (random() * 2 - 1) * jitterPx;
    const stepJitterY = (random() * 2 - 1) * jitterPx;
    points.push({
      x: Math.round((baseX + stepJitterX) * 100) / 100,
      y: Math.round((baseY + stepJitterY) * 100) / 100,
    });
  }

  let stopped = false;
  const deadline = Date.now() + probeTimeoutMs;
  const result = await withTimeout(
    (async () => {
      for (let i = 0; i < points.length; i += 1) {
        if (stopped || hasPendingModalState(tab) || Date.now() >= deadline) {
          return false;
        }
        const pt = points[i];
        await mouse.move(pt.x, pt.y);
        if (stopped || hasPendingModalState(tab)) {
          return false;
        }
        if (i < points.length - 1) {
          const remainingMs = deadline - Date.now();
          if (remainingMs <= 0) {
            return false;
          }
          const delayMs = Math.min(
            Math.round(minStepDelay + random() * (maxStepDelay - minStepDelay)),
            remainingMs
          );
          if (delayMs > 0) {
            await sleep(delayMs);
            if (stopped || hasPendingModalState(tab)) {
              return false;
            }
          }
        }
      }
      return true;
    })(),
    probeTimeoutMs
  );
  stopped = true;

  if (result !== true || hasPendingModalState(tab)) {
    return false;
  }
  pageCursorPositions.set(page, { x: targetX, y: targetY });
  return true;
}

async function pressMouseOnce(mouse, button, clickCount, nextHoldMs, sleep) {
  await mouse.down({ button, clickCount });
  try {
    const holdMs = nextHoldMs();
    if (holdMs > 0) {
      await sleep(holdMs);
    }
  } finally {
    await mouse.up({ button, clickCount });
  }
}

async function clearFocusedInput(
  tab,
  locator,
  signal,
  stopForModal,
  options = {}
) {
  const probeTimeoutMs =
    typeof options.clickProbeTimeoutMs === "number" &&
    Number.isFinite(options.clickProbeTimeoutMs) &&
    options.clickProbeTimeoutMs > 0
      ? options.clickProbeTimeoutMs
      : DEFAULT_CLICK_PROBE_TIMEOUT_MS;
  const checkAborted = () => {
    if (signal && typeof signal.throwIfAborted === "function") {
      signal.throwIfAborted();
    }
  };

  if (typeof locator.inputValue === "function") {
    const current = await withTimeout(
      locator.inputValue({ timeout: probeTimeoutMs }),
      probeTimeoutMs
    );
    if (stopForModal()) {
      return;
    }
    checkAborted();
    if (current === "") {
      return;
    }
  }

  const keyboard = tab.page && tab.page.keyboard;
  if (keyboard && typeof keyboard.press === "function") {
    await keyboard.press("ControlOrMeta+a");
    if (stopForModal()) {
      return;
    }
    checkAborted();
    await keyboard.press("Backspace");
    if (stopForModal()) {
      return;
    }
    checkAborted();
    if (typeof locator.inputValue === "function") {
      const after = await withTimeout(
        locator.inputValue({ timeout: probeTimeoutMs }),
        probeTimeoutMs
      );
      if (stopForModal()) {
        return;
      }
      checkAborted();
      if (after === "" || after === TIMED_OUT) {
        return;
      }
    } else {
      return;
    }
  }

  if (typeof locator.fill === "function") {
    await locator.fill("", tab.actionTimeoutOptions);
  }
}

async function moveCaretToEnd(
  tab,
  locator,
  signal,
  stopForModal,
  options = {}
) {
  if (!locator || typeof locator.evaluate !== "function" || stopForModal()) {
    return;
  }
  const probeTimeoutMs =
    typeof options.clickProbeTimeoutMs === "number" &&
    Number.isFinite(options.clickProbeTimeoutMs) &&
    options.clickProbeTimeoutMs > 0
      ? options.clickProbeTimeoutMs
      : DEFAULT_CLICK_PROBE_TIMEOUT_MS;
  const result = await withTimeout(
    locator.evaluate(
      (el) => {
        if (!el) {
          return false;
        }
        if (
          typeof el.setSelectionRange === "function" &&
          typeof el.value === "string"
        ) {
          const end = el.value.length;
          try {
            el.setSelectionRange(end, end);
            return true;
          } catch {
            // Non-text inputs (e.g. email, number) throw on setSelectionRange.
            return el.tagName === "INPUT" ? "needs-end" : false;
          }
        }
        if (el.isContentEditable) {
          const doc = el.ownerDocument || document;
          const win = doc && doc.defaultView ? doc.defaultView : window;
          const selection =
            win && typeof win.getSelection === "function"
              ? win.getSelection()
              : null;
          if (selection && doc && typeof doc.createRange === "function") {
            const range = doc.createRange();
            range.selectNodeContents(el);
            range.collapse(false);
            selection.removeAllRanges();
            selection.addRange(range);
            return true;
          }
        }
        return false;
      },
      undefined,
      { timeout: probeTimeoutMs }
    ),
    probeTimeoutMs
  );
  if (stopForModal()) {
    return;
  }
  if (signal && typeof signal.throwIfAborted === "function") {
    signal.throwIfAborted();
  }
  const keyboard = tab.page && tab.page.keyboard;
  if (
    result === "needs-end" &&
    keyboard &&
    typeof keyboard.press === "function"
  ) {
    await keyboard.press("End");
    if (stopForModal()) {
      return;
    }
    if (signal && typeof signal.throwIfAborted === "function") {
      signal.throwIfAborted();
    }
  }
}

async function humanizeClick(tab, params, options = {}) {
  try {
    if (!tab || hasPendingModalState(tab)) {
      return null;
    }
    const minDwell =
      typeof options.clickDwellMinMs === "number" &&
      Number.isFinite(options.clickDwellMinMs)
        ? Math.max(0, options.clickDwellMinMs)
        : DEFAULT_CLICK_DWELL_MIN_MS;
    const maxDwell =
      typeof options.clickDwellMaxMs === "number" &&
      Number.isFinite(options.clickDwellMaxMs)
        ? Math.max(minDwell, options.clickDwellMaxMs)
        : Math.max(minDwell, DEFAULT_CLICK_DWELL_MAX_MS);
    const minSteps =
      typeof options.clickMoveStepsMin === "number" &&
      Number.isFinite(options.clickMoveStepsMin)
        ? Math.max(1, Math.floor(options.clickMoveStepsMin))
        : DEFAULT_CLICK_MOVE_STEPS_MIN;
    const maxSteps =
      typeof options.clickMoveStepsMax === "number" &&
      Number.isFinite(options.clickMoveStepsMax)
        ? Math.max(minSteps, Math.floor(options.clickMoveStepsMax))
        : Math.max(minSteps, DEFAULT_CLICK_MOVE_STEPS_MAX);
    const probeTimeoutMs =
      typeof options.clickProbeTimeoutMs === "number" &&
      Number.isFinite(options.clickProbeTimeoutMs) &&
      options.clickProbeTimeoutMs > 0
        ? options.clickProbeTimeoutMs
        : DEFAULT_CLICK_PROBE_TIMEOUT_MS;
    const sleep =
      typeof options.sleep === "function" ? options.sleep : defaultSleep;
    const random =
      typeof options.random === "function" ? options.random : Math.random;

    const dwellMs = Math.round(minDwell + random() * (maxDwell - minDwell));
    if (dwellMs > 0) {
      await sleep(dwellMs);
    }

    if (hasPendingModalState(tab) || typeof tab.targetLocator !== "function") {
      return null;
    }

    const probe = await withTimeout(
      (async () => {
        const resolved = await tab.targetLocator(params);
        const locator = resolved && resolved.locator;
        if (!locator || typeof locator.boundingBox !== "function") {
          return null;
        }
        if (typeof locator.scrollIntoViewIfNeeded === "function") {
          await locator.scrollIntoViewIfNeeded({ timeout: probeTimeoutMs });
          if (hasPendingModalState(tab)) {
            return null;
          }
        }
        const box = await locator.boundingBox({ timeout: probeTimeoutMs });
        return { box, locator, selector: resolved.selector };
      })(),
      probeTimeoutMs
    );

    const box = probe && probe !== TIMED_OUT ? probe.box : null;
    const locator = probe && probe !== TIMED_OUT ? probe.locator : null;
    if (
      hasPendingModalState(tab) ||
      !locator ||
      !box ||
      !Number.isFinite(box.x) ||
      !Number.isFinite(box.y) ||
      !Number.isFinite(box.width) ||
      !Number.isFinite(box.height) ||
      box.width <= 0 ||
      box.height <= 0
    ) {
      return null;
    }

    if (
      !tab.page ||
      !tab.page.mouse ||
      typeof tab.page.mouse.move !== "function"
    ) {
      return null;
    }

    const jitterX = (random() * 2 - 1) * 0.2 * box.width;
    const jitterY = (random() * 2 - 1) * 0.2 * box.height;
    const x = box.x + box.width / 2 + jitterX;
    const y = box.y + box.height / 2 + jitterY;
    const steps = minSteps + Math.floor(random() * (maxSteps - minSteps + 1));

    const moved = await moveCursorAlongCurve(tab, x, y, steps, options);
    if (!moved || hasPendingModalState(tab)) {
      return null;
    }

    const checkResult = await withTimeout(
      (async () => {
        if (typeof locator.click !== "function") {
          return false;
        }
        // boundingBox() returns the border box while locator.click({ position })
        // is relative to the padding box, so subtract left/top borders.
        const borders = await locator.evaluate(
          (el) => {
            const cs = window.getComputedStyle(el);
            return {
              left: parseFloat(cs.borderLeftWidth) || 0,
              top: parseFloat(cs.borderTopWidth) || 0,
            };
          },
          undefined,
          { timeout: probeTimeoutMs }
        );
        if (
          hasPendingModalState(tab) ||
          !borders ||
          !Number.isFinite(borders.left) ||
          !Number.isFinite(borders.top)
        ) {
          return false;
        }
        await locator.click({
          trial: true,
          position: { x: x - box.x - borders.left, y: y - box.y - borders.top },
          timeout: probeTimeoutMs,
        });
        if (hasPendingModalState(tab)) {
          return false;
        }
        const postBox = await locator.boundingBox({ timeout: probeTimeoutMs });
        if (
          hasPendingModalState(tab) ||
          !postBox ||
          !Number.isFinite(postBox.x) ||
          !Number.isFinite(postBox.y) ||
          !Number.isFinite(postBox.width) ||
          !Number.isFinite(postBox.height) ||
          Math.abs(postBox.x - box.x) > 1 ||
          Math.abs(postBox.y - box.y) > 1 ||
          Math.abs(postBox.width - box.width) > 1 ||
          Math.abs(postBox.height - box.height) > 1 ||
          x < postBox.x ||
          x > postBox.x + postBox.width ||
          y < postBox.y ||
          y > postBox.y + postBox.height
        ) {
          return false;
        }
        return true;
      })(),
      probeTimeoutMs
    );
    if (checkResult !== true || hasPendingModalState(tab)) {
      return null;
    }
    return { x, y, selector: probe.selector };
  } catch {
    // Best-effort: never block or fail browser_click.
    return null;
  }
}

async function performBareCursorClick(
  tab,
  params,
  response,
  clickTarget,
  options = {}
) {
  if (!tab || !clickTarget || hasPendingModalState(tab)) {
    return false;
  }
  if (
    Array.isArray(params && params.modifiers) &&
    params.modifiers.length > 0
  ) {
    return false;
  }
  const mouse = tab.page.mouse;

  const minHold =
    typeof options.clickHoldMinMs === "number" &&
    Number.isFinite(options.clickHoldMinMs)
      ? Math.max(0, options.clickHoldMinMs)
      : DEFAULT_CLICK_HOLD_MIN_MS;
  const maxHold =
    typeof options.clickHoldMaxMs === "number" &&
    Number.isFinite(options.clickHoldMaxMs)
      ? Math.max(minHold, options.clickHoldMaxMs)
      : Math.max(minHold, DEFAULT_CLICK_HOLD_MAX_MS);
  const sleep =
    typeof options.sleep === "function" ? options.sleep : defaultSleep;
  const random =
    typeof options.random === "function" ? options.random : Math.random;
  const nextHoldMs = () => Math.round(minHold + random() * (maxHold - minHold));

  const button = (params && params.button) || "left";
  const isDoubleClick = Boolean(params && params.doubleClick === true);
  const clickCount = isDoubleClick ? 2 : 1;

  const pressOnce = (count) =>
    pressMouseOnce(mouse, button, count, nextHoldMs, sleep);

  const runClick = async () => {
    if (response && typeof response.setIncludeSnapshot === "function") {
      response.setIncludeSnapshot();
    }
    if (response && typeof response.addAction === "function") {
      response.addAction({
        name: "click",
        selector: clickTarget.selector,
        button,
        modifiers: [],
        clickCount,
      });
    }
    await tab.waitForCompletion(async () => {
      await pressOnce(1);
      if (isDoubleClick) {
        const gapMs = nextHoldMs();
        if (gapMs > 0) {
          await sleep(gapMs);
        }
        await pressOnce(2);
      }
    });
  };

  if (typeof tab.raceAgainstNewModalState === "function") {
    await tab.raceAgainstNewModalState(runClick);
  } else {
    await runClick();
  }
  return true;
}

async function performHumanizedType(tab, params, response, signal, options = {}) {
  if (
    !tab ||
    hasPendingModalState(tab) ||
    !params ||
    !params.slowly ||
    typeof tab.targetLocator !== "function" ||
    typeof tab.waitForCompletion !== "function" ||
    !tab.page ||
    !tab.page.keyboard ||
    typeof tab.page.keyboard.type !== "function"
  ) {
    return false;
  }

  const resolved = await tab.targetLocator(params);
  const locator = resolved && resolved.locator;
  if (!locator || hasPendingModalState(tab)) {
    return false;
  }
  const selector = resolved.selector;

  const secret =
    tab.context && typeof tab.context.lookupSecret === "function"
      ? tab.context.lookupSecret(params.text)
      : { value: typeof params.text === "string" ? params.text : "", isSecret: false };
  const secretValue =
    secret && typeof secret.value === "string"
      ? secret.value
      : typeof params.text === "string"
        ? params.text
        : "";

  const minCharDelay =
    typeof options.typeCharDelayMinMs === "number" &&
    Number.isFinite(options.typeCharDelayMinMs)
      ? Math.max(0, options.typeCharDelayMinMs)
      : DEFAULT_TYPE_CHAR_DELAY_MIN_MS;
  const maxCharDelay =
    typeof options.typeCharDelayMaxMs === "number" &&
    Number.isFinite(options.typeCharDelayMaxMs)
      ? Math.max(minCharDelay, options.typeCharDelayMaxMs)
      : Math.max(minCharDelay, DEFAULT_TYPE_CHAR_DELAY_MAX_MS);
  const minSubmitDelay =
    typeof options.typeSubmitDelayMinMs === "number" &&
    Number.isFinite(options.typeSubmitDelayMinMs)
      ? Math.max(0, options.typeSubmitDelayMinMs)
      : DEFAULT_TYPE_SUBMIT_DELAY_MIN_MS;
  const maxSubmitDelay =
    typeof options.typeSubmitDelayMaxMs === "number" &&
    Number.isFinite(options.typeSubmitDelayMaxMs)
      ? Math.max(minSubmitDelay, options.typeSubmitDelayMaxMs)
      : Math.max(minSubmitDelay, DEFAULT_TYPE_SUBMIT_DELAY_MAX_MS);
  const maxTotalDelayMs =
    typeof options.typeMaxTotalDelayMs === "number" &&
    Number.isFinite(options.typeMaxTotalDelayMs)
      ? Math.max(0, options.typeMaxTotalDelayMs)
      : DEFAULT_TYPE_MAX_TOTAL_DELAY_MS;
  const minHold =
    typeof options.clickHoldMinMs === "number" &&
    Number.isFinite(options.clickHoldMinMs)
      ? Math.max(0, options.clickHoldMinMs)
      : DEFAULT_CLICK_HOLD_MIN_MS;
  const maxHold =
    typeof options.clickHoldMaxMs === "number" &&
    Number.isFinite(options.clickHoldMaxMs)
      ? Math.max(minHold, options.clickHoldMaxMs)
      : Math.max(minHold, DEFAULT_CLICK_HOLD_MAX_MS);
  const clearBeforeType = Boolean(options.clearBeforeType);
  const sleep =
    typeof options.sleep === "function" ? options.sleep : defaultSleep;
  const random =
    typeof options.random === "function" ? options.random : Math.random;
  const nextDelayMs = (min, max) => Math.round(min + random() * (max - min));
  const nextHoldMs = () => nextDelayMs(minHold, maxHold);
  const checkAborted = () => {
    if (signal && typeof signal.throwIfAborted === "function") {
      signal.throwIfAborted();
    }
  };
  // Latch once a modal appears so typing/submit never resumes even if the
  // dialog is cleared before a pending sleep resolves.
  let stoppedByModal = false;
  const stopForModal = () => {
    if (!stoppedByModal && hasPendingModalState(tab)) {
      stoppedByModal = true;
    }
    return stoppedByModal;
  };

  const runType = async () => {
    if (response && typeof response.setIncludeSnapshot === "function") {
      response.setIncludeSnapshot();
    }
    // Mirror upstream playwright-core tools/backend/keyboard.ts: the slowly
    // branch records pressSequentially via response.addCode (using secret.code
    // so resolved secret values are never emitted) rather than response.addAction.
    if (
      response &&
      typeof response.addCode === "function" &&
      resolved.resolved &&
      secret &&
      secret.code !== undefined
    ) {
      response.addCode(
        `await page.${resolved.resolved}.pressSequentially(${secret.code});`
      );
    }
    await tab.waitForCompletion(async () => {
      if (stopForModal()) {
        return;
      }
      checkAborted();
      const mouse = tab.page && tab.page.mouse;
      const canPointerFocus =
        Boolean(mouse) &&
        typeof mouse.move === "function" &&
        typeof mouse.down === "function" &&
        typeof mouse.up === "function";
      let focusedByPointer = false;
      if (canPointerFocus) {
        const clickTarget = await humanizeClick(tab, params, options);
        if (stopForModal()) {
          return;
        }
        checkAborted();
        if (clickTarget) {
          await pressMouseOnce(mouse, "left", 1, nextHoldMs, sleep);
          focusedByPointer = true;
        }
      }
      if (!focusedByPointer) {
        if (stopForModal()) {
          return;
        }
        checkAborted();
        await locator.focus(tab.actionTimeoutOptions);
      }
      if (stopForModal()) {
        return;
      }
      checkAborted();
      if (clearBeforeType) {
        await clearFocusedInput(tab, locator, signal, stopForModal, options);
      } else if (focusedByPointer) {
        // Pointer-click focus places the caret under the jittered click point;
        // move it to the end so explicit slowly: true appends instead of splicing.
        await moveCaretToEnd(tab, locator, signal, stopForModal, options);
      }
      if (stopForModal()) {
        return;
      }
      checkAborted();
      const chars = Array.from(secretValue);
      const gapCount = chars.length > 1 ? chars.length - 1 : 0;
      const delayScale =
        gapCount > 0 && gapCount * maxCharDelay > maxTotalDelayMs
          ? maxTotalDelayMs / (gapCount * maxCharDelay)
          : 1;
      const effMinCharDelay = minCharDelay * delayScale;
      const effMaxCharDelay = maxCharDelay * delayScale;
      let remainingDelayBudgetMs = maxTotalDelayMs;
      for (let i = 0; i < chars.length; i += 1) {
        if (stopForModal()) {
          return;
        }
        checkAborted();
        await tab.page.keyboard.type(chars[i]);
        if (i < chars.length - 1) {
          if (stopForModal()) {
            return;
          }
          const delayMs = Math.min(
            nextDelayMs(effMinCharDelay, effMaxCharDelay),
            remainingDelayBudgetMs
          );
          if (delayMs > 0) {
            remainingDelayBudgetMs -= delayMs;
            await sleep(delayMs);
          }
        }
      }
      if (params.submit) {
        if (stopForModal()) {
          return;
        }
        checkAborted();
        const submitDelayMs = nextDelayMs(minSubmitDelay, maxSubmitDelay);
        if (submitDelayMs > 0) {
          await sleep(submitDelayMs);
        }
        if (stopForModal()) {
          return;
        }
        checkAborted();
        if (response && typeof response.addAction === "function") {
          response.addAction({
            name: "press",
            selector,
            key: "Enter",
            modifiers: 0,
          });
        }
        await locator.press("Enter", tab.actionTimeoutOptions);
      }
    });
  };

  if (typeof tab.raceAgainstNewModalState === "function") {
    try {
      await tab.raceAgainstNewModalState(runType);
    } finally {
      // Upstream browser_handle_dialog clears modal state before accepting or
      // dismissing the dialog, so an abandoned runType whose keyboard.type was
      // blocked by alert()/confirm() could see no pending modal on resume.
      // Latch immediately when the race returns.
      stoppedByModal = true;
    }
  } else {
    await runType();
  }
  return true;
}

function hardenTools(tools, options = {}) {
  const list = tools && tools.browserTools;
  if (!Array.isArray(list)) {
    throw new Error("patchright-core tools.browserTools array is unavailable");
  }
  const domScanTimeoutMs =
    typeof options.domScanTimeoutMs === "number"
      ? options.domScanTimeoutMs
      : DEFAULT_DOM_SCAN_TIMEOUT_MS;
  const probeTimeoutMs =
    typeof options.probeTimeoutMs === "number"
      ? options.probeTimeoutMs
      : SENSITIVE_PROBE_TIMEOUT_MS;
  const z = loadZod(options);
  const kept = list.filter(
    (tool) => !tool || !tool.schema || !DISABLED_TOOLS.has(tool.schema.name)
  );
  list.splice(0, list.length, ...kept);

  for (const tool of list) {
    if (!tool || typeof tool.handle !== "function") {
      continue;
    }
    const name = tool.schema && tool.schema.name;
    let baseHandle = tool.handle;
    if (name === "browser_file_upload") {
      tool.schema = extendFileUploadSchema(tool.schema, z);
      baseHandle = handleFileUpload;
    }
    const isBrowserType = name === "browser_type";
    const isBrowserClick = name === "browser_click";
    const isBrowserNavigate = name === "browser_navigate";
    if (isBrowserType) {
      tool.schema = extendBrowserTypeSchema(tool.schema, z);
    }
    tool.handle = async (context, rawParams, response, signal) => {
      let params = rawParams;
      let defaulted = false;
      if (
        isBrowserType &&
        rawParams &&
        typeof rawParams === "object" &&
        rawParams.slowly === undefined
      ) {
        const text = typeof rawParams.text === "string" ? rawParams.text : "";
        // Newlines would press Enter and long text could exceed tool-call
        // timeouts, so only short single-line text defaults to humanized typing.
        const slow = text.length <= SLOW_TYPE_MAX_CHARS && !/[\r\n]/.test(text);
        params = { ...rawParams, slowly: slow };
        defaulted = slow;
      }
      ensureContextRedactor(context);
      const tabBefore =
        typeof context.currentTab === "function" ? context.currentTab() : null;
      if (NAVIGATION_TOOLS.has(name) && !hasPendingModalState(tabBefore)) {
        getSensitiveTargets(context).clear();
      }
      await captureDynamicSecrets(name, context, params, probeTimeoutMs);
      if (defaulted) {
        // Value-typed inputs (date, color, ...) keep fill semantics instead;
        // text inputs are cleared inside performHumanizedType after pointer
        // focus so empty fields receive genuine pointer events first.
        try {
          const tab =
            typeof context.currentTab === "function"
              ? context.currentTab()
              : null;
          const target =
            tab &&
            !hasPendingModalState(tab) &&
            typeof tab.targetLocator === "function"
              ? await tab.targetLocator(params)
              : null;
          const locator = target && target.locator;
          if (locator) {
            const inputType =
              typeof locator.getAttribute === "function"
                ? String((await locator.getAttribute("type")) || "").toLowerCase()
                : "";
            if (VALUE_INPUT_TYPES.has(inputType)) {
              params = { ...params, slowly: false };
              defaulted = false;
            }
          }
        } catch {
          // Best effort: fall back to upstream behavior.
        }
      }
      let handled = false;
      if (isBrowserClick) {
        const tab =
          typeof context.currentTab === "function"
            ? context.currentTab()
            : null;
        const clickTarget = await humanizeClick(tab, params, options);
        if (clickTarget && !hasPendingModalState(tab)) {
          handled = await performBareCursorClick(
            tab,
            params,
            response,
            clickTarget,
            options
          );
        }
      } else if (isBrowserType && params && params.slowly === true) {
        const tab =
          typeof context.currentTab === "function"
            ? context.currentTab()
            : null;
        handled = await performHumanizedType(
          tab,
          params,
          response,
          signal,
          defaulted ? { ...options, clearBeforeType: true } : options
        );
      }
      let result;
      if (!handled) {
        if (defaulted && isBrowserType && params && params.slowly === true) {
          // Upstream pressSequentially appends, so clear before fallback.
          try {
            const tab =
              typeof context.currentTab === "function"
                ? context.currentTab()
                : null;
            const target =
              tab &&
              !hasPendingModalState(tab) &&
              typeof tab.targetLocator === "function"
                ? await tab.targetLocator(params)
                : null;
            const locator = target && target.locator;
            if (locator && typeof locator.fill === "function") {
              await locator.fill("");
            }
          } catch {
            // Best effort: fall back to upstream behavior.
          }
        }
        result = await baseHandle.call(
          tool,
          context,
          params,
          response,
          signal
        );
      }
      if (isBrowserNavigate) {
        const tabAfter =
          typeof context.currentTab === "function" ? context.currentTab() : null;
        await waitAfterNavigate(tabAfter, signal, options);
      }
      await collectPageSensitiveValues(context, domScanTimeoutMs);
      return result;
    };
  }
  return list;
}

function isTransientCdpError(err) {
  if (!err) {
    return false;
  }
  const message =
    typeof err === "string"
      ? err
      : typeof err.message === "string"
        ? err.message
        : "";
  const cause = err && typeof err === "object" ? err.cause : null;
  const code =
    err && typeof err === "object" && typeof err.code === "string"
      ? err.code.toUpperCase()
      : "";
  const causeCode =
    cause && typeof cause === "object" && typeof cause.code === "string"
      ? cause.code.toUpperCase()
      : "";
  const status =
    err && typeof err === "object"
      ? Number.isInteger(err.status)
        ? err.status
        : Number.isInteger(err.statusCode)
          ? err.statusCode
          : null
      : null;

  if (
    (err && typeof err === "object" && err.name === "AbortError") ||
    NON_TRANSIENT_CDP_ERROR_CODES.has(code) ||
    NON_TRANSIENT_CDP_ERROR_CODES.has(causeCode) ||
    NON_TRANSIENT_CDP_STATUSES.has(status) ||
    NON_TRANSIENT_CDP_HTTP_RE.test(message) ||
    /\binvalid url\b/i.test(message) ||
    /\b(?:aborted|cancelled|canceled)\b/i.test(message)
  ) {
    return false;
  }

  if (
    TRANSIENT_CDP_STATUSES.has(status) ||
    TRANSIENT_CDP_ERROR_CODES.has(code) ||
    TRANSIENT_CDP_ERROR_CODES.has(causeCode)
  ) {
    return true;
  }

  return TRANSIENT_CDP_MESSAGE_RE.test(message);
}

function defaultSleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function sleepWithAbort(ms, options = {}, signal = null) {
  if (signal && signal.aborted) {
    return Promise.resolve();
  }
  if (typeof options.sleep === "function") {
    return Promise.resolve().then(() => options.sleep(ms));
  }
  if (!signal || typeof signal.addEventListener !== "function") {
    return defaultSleep(ms);
  }
  return new Promise((resolve) => {
    const onAbort = () => {
      clearTimeout(timer);
      resolve();
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

// patchright-core's browser_navigate already runs page.goto(..., { waitUntil: "domcontentloaded" })
// followed by waitForLoadState("load", { timeout: 5000 }). Add a short settle delay afterward so
// client-side JS bundles finish rendering before the snapshot and DOM secret scan run.
async function waitAfterNavigate(tab, signal, options = {}) {
  if (!tab || hasPendingModalState(tab) || (signal && signal.aborted)) {
    return;
  }
  const settleMs =
    typeof options.navigateSettleMs === "number" &&
    Number.isFinite(options.navigateSettleMs)
      ? Math.max(0, options.navigateSettleMs)
      : DEFAULT_NAVIGATE_SETTLE_MS;
  if (settleMs <= 0) {
    return;
  }
  await sleepWithAbort(settleMs, options, signal);
}

function installCdpRetry(browserTypeProto, options = {}) {
  if (
    !browserTypeProto ||
    typeof browserTypeProto.connectOverCDP !== "function"
  ) {
    throw new TypeError("browserTypeProto.connectOverCDP function is required");
  }
  if (wrappedBrowserTypes.has(browserTypeProto)) {
    return browserTypeProto;
  }

  const maxAttempts =
    typeof options.maxAttempts === "number" && options.maxAttempts >= 1
      ? Math.floor(options.maxAttempts)
      : CDP_RETRY_MAX_ATTEMPTS;
  const baseDelayMs =
    typeof options.baseDelayMs === "number" && options.baseDelayMs >= 0
      ? options.baseDelayMs
      : CDP_RETRY_BASE_DELAY_MS;
  const maxDelayMs =
    typeof options.maxDelayMs === "number" && options.maxDelayMs >= 0
      ? options.maxDelayMs
      : CDP_RETRY_MAX_DELAY_MS;
  const sleep =
    typeof options.sleep === "function" ? options.sleep : defaultSleep;
  const warn =
    typeof options.warn === "function"
      ? options.warn
      : (message) => console.warn(message);

  const originalConnectOverCDP = browserTypeProto.connectOverCDP;

  browserTypeProto.connectOverCDP = async function connectOverCDPWithRetry(
    ...args
  ) {
    let lastError;
    for (let attempt = 1; attempt <= maxAttempts; attempt += 1) {
      try {
        return await originalConnectOverCDP.apply(this, args);
      } catch (err) {
        lastError = err;
        if (attempt >= maxAttempts || !isTransientCdpError(err)) {
          throw err;
        }
        const delayMs = Math.min(baseDelayMs * 2 ** (attempt - 1), maxDelayMs);
        const msg = err && err.message ? err.message : String(err);
        warn(
          `[kernel-mcp] Transient CDP connect error (attempt ${attempt}/${maxAttempts}), retrying in ${delayMs}ms: ${msg}`
        );
        await sleep(delayMs);
      }
    }
    throw lastError;
  };

  wrappedBrowserTypes.add(browserTypeProto);
  return browserTypeProto;
}

async function run(env = process.env, deps = {}) {
  const config = parseConfig(env, {
    configPaths: deps.configPaths,
    readFileSync: deps.readFileSync,
  });
  const args = buildArgs(config);

  const loadDeps =
    deps.loadDeps ||
    (() => {
      const { program } = require("patchright-core/lib/utilsBundle");
      const { tools } = require("patchright-core/lib/coreBundle");
      const { version } = require("patchright-core/package.json");
      return { program, tools, version };
    });

  const { program, tools, version, browserTypeProto } = loadDeps();
  const resolvedBrowserTypeProto =
    browserTypeProto !== undefined
      ? browserTypeProto
      : Object.getPrototypeOf(require("patchright-core").chromium);
  installCdpRetry(resolvedBrowserTypeProto);
  hardenTools(tools);
  const command = program.version(`Version ${version}`).name("Patchright MCP");
  tools.decorateMCPCommand(command, version);
  await program.parseAsync(["node", "patchright-mcp", ...args]);
  return { config, args };
}

if (require.main === module) {
  run().catch((err) => {
    console.error(
      `[kernel-mcp] FATAL: ${err && err.message ? err.message : err}`
    );
    process.exit(1);
  });
}

module.exports = {
  DEFAULT_CONFIG_PATHS,
  DISABLED_TOOLS,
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
};
