#!/usr/bin/env node
"use strict";

const fs = require("fs");

const DEFAULT_CONFIG_PATHS = ["/config/config.yaml", "/local/config.yaml"];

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
    result[key] = stripQuotes(trimmed.slice(colonIdx + 1));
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
  ];
  if (config.caps) {
    args.push("--caps", String(config.caps));
  }
  return args;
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
  parseSimpleYaml,
  parseConfig,
  buildArgs,
  run,
};
