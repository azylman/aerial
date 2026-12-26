#!/usr/bin/env node
"use strict";

const fs = require("fs");

const DEFAULT_CONFIG_PATHS = ["/config/config.yaml", "/local/config.yaml"];

// Default tools removed before MCP registration to prevent arbitrary JS
// execution, local file reads, and network-buffer auth/body disclosure.
const DISABLED_TOOLS = new Set([
  "browser_run_code_unsafe",
  "browser_evaluate",
  "browser_file_upload",
  "browser_network_request",
  "browser_network_requests",
]);

const CARD_PATTERN = /\b(?:\d[ -]*?){13,16}\b/g;
const SENSITIVE_FIELD_RE =
  /password|passcode|passphrase|secret|otp|2fa|mfa|totp|cvv|cvc|security.?code|pin\b|card.?num|ssn|routing.?num|account.?num/i;
const SENSITIVE_AUTOCOMPLETE_RE = /password|one-time-code|^cc-/i;
const MAX_TRACKED_SECRETS = 64;

const wrappedContexts = new WeakSet();
const contextSecrets = new WeakMap();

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

function getSecretsSet(context) {
  let set = contextSecrets.get(context);
  if (!set) {
    set = new Set();
    contextSecrets.set(context, set);
  }
  return set;
}

function recordSecret(context, value, minLength) {
  if (typeof value !== "string" || value.length < minLength) {
    return;
  }
  const set = getSecretsSet(context);
  if (set.has(value)) {
    set.delete(value);
  } else if (set.size >= MAX_TRACKED_SECRETS) {
    const oldest = set.values().next().value;
    set.delete(oldest);
  }
  set.add(value);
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
    const secrets = contextSecrets.get(context);
    if (secrets && secrets.size > 0) {
      const ordered = Array.from(secrets).sort((a, b) => b.length - a.length);
      for (const secret of ordered) {
        out = out.replaceAll(secret, "[REDACTED_SECRET]");
      }
    }
    return sanitizeCardNumbers(out);
  };
}

async function isSensitiveTarget(tab, ref, label) {
  if (tab && typeof tab.targetLocator === "function" && ref) {
    try {
      const target = await tab.targetLocator({ ref, element: label });
      const locator = target && target.locator;
      if (locator && typeof locator.getAttribute === "function") {
        const typeAttr = String(
          (await locator.getAttribute("type", { timeout: 1000 })) || ""
        ).toLowerCase();
        if (typeAttr === "password") {
          return { sensitive: true, minLength: 4 };
        }
        const autoAttr = String(
          (await locator.getAttribute("autocomplete", { timeout: 1000 })) || ""
        ).toLowerCase();
        if (SENSITIVE_AUTOCOMPLETE_RE.test(autoAttr)) {
          return { sensitive: true, minLength: 4 };
        }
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

async function captureDynamicSecrets(toolName, context, params) {
  if (!params || (toolName !== "browser_type" && toolName !== "browser_fill_form")) {
    return;
  }
  const tab =
    typeof context.currentTab === "function" ? context.currentTab() : null;
  if (toolName === "browser_type") {
    const check = await isSensitiveTarget(tab, params.ref, params.element);
    if (check.sensitive) {
      recordSecret(context, params.text, check.minLength);
    }
    return;
  }
  const fields = Array.isArray(params.fields) ? params.fields : [];
  for (const field of fields) {
    const check = await isSensitiveTarget(tab, field.ref, field.name);
    if (check.sensitive) {
      recordSecret(context, field.value, check.minLength);
    }
  }
}

function hardenTools(tools) {
  const list = tools && tools.browserTools;
  if (!Array.isArray(list)) {
    throw new Error("patchright-core tools.browserTools array is unavailable");
  }
  const kept = list.filter(
    (tool) => !tool || !tool.schema || !DISABLED_TOOLS.has(tool.schema.name)
  );
  list.splice(0, list.length, ...kept);

  for (const tool of list) {
    if (!tool || typeof tool.handle !== "function") {
      continue;
    }
    const name = tool.schema && tool.schema.name;
    const origHandle = tool.handle;
    tool.handle = async (context, params, response, signal) => {
      ensureContextRedactor(context);
      await captureDynamicSecrets(name, context, params);
      return origHandle.call(tool, context, params, response, signal);
    };
  }
  return list;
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

  const { program, tools, version } = loadDeps();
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
  parseSimpleYaml,
  parseConfig,
  buildArgs,
  sanitizeCardNumbers,
  hardenTools,
  run,
};
