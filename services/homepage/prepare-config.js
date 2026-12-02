'use strict';

const fs = require('fs');
const os = require('os');
const path = require('path');
const { spawn, execFileSync } = require('child_process');
const {
  mergeServices,
  mergeBookmarks,
  mergeWidgets,
  mergeSettings,
  mergeDocker
} = fs.existsSync(path.join(__dirname, 'lib', 'merge.js'))
  ? require('./lib/merge')
  : require('./merge');

function resolveDefaultCoreDir(existsFn = fs.existsSync) {
  if (existsFn('/local/core-homepage/config')) {
    return '/local/core-homepage/config';
  }
  if (existsFn('/share/aerial/services/homepage/config')) {
    return '/share/aerial/services/homepage/config';
  }
  return '/app/core-homepage/config';
}

function resolveDefaultUserDir(existsFn = fs.existsSync) {
  if (existsFn('/local/user-homepage')) {
    return '/local/user-homepage';
  }
  return '/share/aerial-config/homepage';
}

function resolveDefaultAppConfigDir(existsFn = fs.existsSync) {
  if (existsFn('/app/config')) {
    return '/app/config';
  }
  return null;
}

const CORE_DIR = process.env.CORE_CONFIG_DIR || resolveDefaultCoreDir();
const USER_DIR = process.env.USER_CONFIG_DIR || resolveDefaultUserDir();
const TARGET_DIR = process.env.TARGET_CONFIG_DIR || '/config';

function resolveYamlParser() {
  try {
    return require('js-yaml');
  } catch (_) {
    // Try common container paths
    const candidates = [
      '/app/node_modules/js-yaml',
      '/app/.next/standalone/node_modules/js-yaml',
      '/usr/local/lib/node_modules/js-yaml'
    ];
    for (const p of candidates) {
      try {
        return require(p);
      } catch (_) {}
    }
    return null;
  }
}

function safeRead(filePath) {
  try {
    if (fs.existsSync(filePath)) {
      return fs.readFileSync(filePath, 'utf8');
    }
  } catch (err) {
    console.error(`[prepare-config] Warning: Failed to read ${filePath}: ${err.message}`);
  }
  return null;
}

function parseYaml(yaml, content, filePath) {
  if (!content || !content.trim()) {
    return null;
  }
  try {
    return yaml.load(content);
  } catch (err) {
    console.error(`[prepare-config] Error parsing YAML in ${filePath}: ${err.message}`);
    return { __parseError: err.message };
  }
}

function writeAtomic(targetDir, filename, content) {
  const targetPath = path.join(targetDir, filename);
  const tempPath = path.join(targetDir, `.${filename}.tmp.${process.pid}.${Date.now()}`);

  try {
    fs.writeFileSync(tempPath, content, { mode: 0o644, encoding: 'utf8' });
    // Remove symlink if exists to prevent writing through to read-only mounts
    try {
      const lstat = fs.lstatSync(targetPath);
      if (lstat.isSymbolicLink()) {
        fs.unlinkSync(targetPath);
      }
    } catch (_) {}
    fs.renameSync(tempPath, targetPath);
  } catch (err) {
    console.error(`[prepare-config] Error writing ${targetPath}: ${err.message}`);
    try {
      if (fs.existsSync(tempPath)) fs.unlinkSync(tempPath);
    } catch (_) {}
    throw err;
  }
}

function escapeShellValue(val) {
  return `'${String(val).replace(/'/g, "'\\''")}'`;
}

// Theme assets merged into Homepage's officially supported custom.css / custom.js hooks.
// Each composed file is: shared Aerial source + core file + optional user file, in that order.
const THEME_ASSETS = [
  { name: 'custom.css', shared: 'aerial-tokens.css', separator: '\n' },
  { name: 'custom.js', shared: 'aerial-theme.js', separator: '\n;\n' }
];

// Files that are composed (or are composition inputs) and must never be raw-copied.
function isComposedAsset(file) {
  return file.startsWith('aerial-') || THEME_ASSETS.some(a => a.name === file);
}

const USER_EXTRA_EXTENSIONS = new Set(['.yaml', '.yml', '.js']);

function copyExtraUserFiles(userDir, appConfigDir, mergedConfigNames, logEntries) {
  if (!appConfigDir || !userDir || !fs.existsSync(appConfigDir) || !fs.existsSync(userDir)) {
    return;
  }
  try {
    for (const file of fs.readdirSync(userDir)) {
      if (!USER_EXTRA_EXTENSIONS.has(path.extname(file))) continue;
      if (isComposedAsset(file) || mergedConfigNames.has(file)) continue;
      const src = path.join(userDir, file);
      if (fs.statSync(src).isFile()) {
        writeAtomic(appConfigDir, file, fs.readFileSync(src));
        logEntries.push(`${file}: copied from user`);
      }
    }
  } catch (err) {
    console.error(`[prepare-config] Warning: Copying extra user files failed: ${err.message}`);
  }
}

// Shared theme sources ship next to the core configs (ConfigMap mount); when running from a repo
// checkout they live in web/theme at the repository root instead.
function resolveThemeAsset(coreDir, filename, existsFn = fs.existsSync) {
  const candidates = [
    path.join(coreDir, filename),
    path.resolve(coreDir, '..', '..', '..', 'web', 'theme', filename)
  ];
  return candidates.find(p => existsFn(p)) || null;
}

function composeParts(parts, separator) {
  const present = parts.filter(p => typeof p === 'string' && p.trim() !== '');
  if (present.length === 0) return '';
  return present.map(p => p.replace(/\s+$/, '')).join(separator) + '\n';
}

// Returns [{ name, content }] for custom.css and custom.js. Missing parts are skipped.
function composeThemeAssets(coreDir, userDir) {
  return THEME_ASSETS.map(asset => {
    const sharedPath = resolveThemeAsset(coreDir, asset.shared);
    if (!sharedPath) {
      console.error(`[prepare-config] Warning: ${asset.shared} not found; ${asset.name} omits the shared theme.`);
    }
    const parts = [
      sharedPath ? safeRead(sharedPath) : null,
      safeRead(path.join(coreDir, asset.name)),
      userDir ? safeRead(path.join(userDir, asset.name)) : null
    ];
    return { name: asset.name, content: composeParts(parts, asset.separator) };
  });
}

function copyFallback(srcDir, dstDir, userDir) {
  try {
    if (!fs.existsSync(srcDir)) return;
    const entries = fs.readdirSync(srcDir);
    for (const entry of entries) {
      if (isComposedAsset(entry)) continue;
      const srcPath = path.join(srcDir, entry);
      const dstPath = path.join(dstDir, entry);
      try {
        const stat = fs.statSync(srcPath);
        if (stat.isFile()) {
          const content = fs.readFileSync(srcPath);
          fs.writeFileSync(dstPath, content, { mode: 0o644 });
        }
      } catch (_) {}
    }
    for (const asset of composeThemeAssets(srcDir, userDir)) {
      writeAtomic(dstDir, asset.name, asset.content);
    }
  } catch (err) {
    console.error(`[prepare-config] Fallback copy error: ${err.message}`);
  }
}

function run(dirs = {}) {
  const useDefaultTargets = !dirs.targetDir && !process.env.TARGET_CONFIG_DIR;
  if (useDefaultTargets) {
    for (const dir of ['/config', '/app/config']) {
      if (!fs.existsSync(dir)) {
        fs.mkdirSync(dir, { recursive: true, mode: 0o755 });
      }
    }
  }

  const coreDir = dirs.coreDir || process.env.CORE_CONFIG_DIR || CORE_DIR;
  const userDir = dirs.userDir || process.env.USER_CONFIG_DIR || resolveDefaultUserDir();
  const targetDir = dirs.targetDir || process.env.TARGET_CONFIG_DIR || TARGET_DIR;
  const appConfigDir = dirs.appConfigDir !== undefined
    ? dirs.appConfigDir
    : (useDefaultTargets ? resolveDefaultAppConfigDir() : null);
  const targetDirs = appConfigDir && appConfigDir !== targetDir
    ? [targetDir, appConfigDir]
    : [targetDir];

  console.log(`[prepare-config] Initializing Homepage configuration...`);
  console.log(`[prepare-config] Core: ${coreDir} | User: ${userDir} | Targets: ${targetDirs.join(', ')}`);

  for (const dir of targetDirs) {
    if (!fs.existsSync(dir)) {
      fs.mkdirSync(dir, { recursive: true, mode: 0o755 });
    }
  }

  const writeTargets = (filename, content) => {
    for (const dir of targetDirs) {
      writeAtomic(dir, filename, content);
    }
  };

  const configFiles = [
    { name: 'services.yaml', merger: mergeServices },
    { name: 'widgets.yaml', merger: mergeWidgets },
    { name: 'bookmarks.yaml', merger: mergeBookmarks },
    { name: 'settings.yaml', merger: mergeSettings },
    { name: 'docker.yaml', merger: mergeDocker }
  ];
  const mergedConfigNames = new Set(configFiles.map(c => c.name));
  const logEntries = [];

  copyExtraUserFiles(userDir, appConfigDir, mergedConfigNames, logEntries);

  const yaml = dirs.yaml || resolveYamlParser();
  if (!yaml) {
    console.error(`[prepare-config] js-yaml not found in container environment. Falling back to raw core copy.`);
    for (const dir of targetDirs) {
      copyFallback(coreDir, dir, userDir);
    }
    return {};
  }

  for (const asset of composeThemeAssets(coreDir, userDir)) {
    try {
      writeTargets(asset.name, asset.content);
      logEntries.push(`${asset.name}: composed from shared theme, core and user files`);
    } catch (err) {
      logEntries.push(`${asset.name}: failed (${err.message})`);
    }
  }

  for (const cfg of configFiles) {
    try {
      const corePath = path.join(coreDir, cfg.name);
      const userPath = path.join(userDir, cfg.name);

      const coreRaw = safeRead(corePath);
      const userRaw = safeRead(userPath);

      const coreParsed = parseYaml(yaml, coreRaw, corePath);
      const userParsed = parseYaml(yaml, userRaw, userPath);

      let finalObj;
      if (userParsed && userParsed.__parseError) {
        console.error(`[prepare-config] Warning: Skipping malformed user ${cfg.name}; falling back to core.`);
        logEntries.push(`${cfg.name}: user parse error (${userParsed.__parseError}) - fell back to core`);
        finalObj = (coreParsed && !coreParsed.__parseError) ? coreParsed : null;
      } else {
        const safeCore = (coreParsed && !coreParsed.__parseError) ? coreParsed : null;
        const safeUser = (userParsed && !userParsed.__parseError) ? userParsed : null;
        finalObj = cfg.merger(safeCore, safeUser);
        logEntries.push(`${cfg.name}: merged successfully`);
      }

      const defaultFallback = (cfg.name === 'settings.yaml' || cfg.name === 'docker.yaml') ? {} : [];
      const dumped = yaml.dump(finalObj !== null && finalObj !== undefined ? finalObj : defaultFallback);
      writeTargets(cfg.name, dumped);
    } catch (err) {
      console.error(`[prepare-config] Error processing ${cfg.name}: ${err.message}`);
      logEntries.push(`${cfg.name}: failed (${err.message})`);
      // Fallback: copy core file directly if present
      const corePath = path.join(coreDir, cfg.name);
      if (fs.existsSync(corePath)) {
        try {
          const content = fs.readFileSync(corePath, 'utf8');
          writeTargets(cfg.name, content);
        } catch (_) {}
      }
    }
  }

  // Copy any extra core files not explicitly merged (e.g. custom.js, icons, etc.)
  try {
    if (fs.existsSync(coreDir)) {
      const coreFiles = fs.readdirSync(coreDir);
      for (const file of coreFiles) {
        if (!isComposedAsset(file) && !configFiles.some(c => c.name === file)) {
          const src = path.join(coreDir, file);
          if (fs.statSync(src).isFile()) {
            const data = fs.readFileSync(src);
            for (const dir of targetDirs) {
              const dst = path.join(dir, file);
              if (!fs.existsSync(dst) || fs.statSync(dst).size === 0) {
                writeAtomic(dir, file, data);
              }
            }
            logEntries.push(`${file}: copied from core`);
          }
        }
      }
    }
  } catch (err) {
    console.error(`[prepare-config] Warning: Copying extra files failed: ${err.message}`);
  }

  // Generate runtime.env from declarative service configuration if present
  const runtimeEnv = {};
  try {
    const candidatePaths = dirs.candidatePaths || [
      process.env.CONFIG_PATH,
      '/local/homepage.yaml',
      '/share/aerial-config/services/homepage/homepage.yaml',
      '/config/config.yaml'
    ].filter(Boolean);

    let parsed = null;
    let serviceConfigPath = null;

    for (const cand of candidatePaths) {
      if (fs.existsSync(cand)) {
        const raw = fs.readFileSync(cand, 'utf8');
        const res = parseYaml(yaml, raw, cand);
        if (res && typeof res === 'object' && !res.__parseError && Object.keys(res).length > 0) {
          parsed = res;
          serviceConfigPath = cand;
          break;
        }
      }
    }

    if (parsed && serviceConfigPath) {
      if (parsed.port) runtimeEnv.PORT = String(parsed.port);
      if (parsed.allowed_hosts) runtimeEnv.HOMEPAGE_ALLOWED_HOSTS = String(parsed.allowed_hosts);
      if (parsed.log_level) runtimeEnv.LOG_LEVEL = String(parsed.log_level);
      if (parsed.node_tls_reject_unauthorized !== undefined) {
        runtimeEnv.NODE_TLS_REJECT_UNAUTHORIZED = String(parsed.node_tls_reject_unauthorized);
      }

      const reservedKeys = new Set(['port', 'allowed_hosts', 'log_level', 'node_tls_reject_unauthorized']);
      for (const [k, v] of Object.entries(parsed)) {
        if (reservedKeys.has(k)) continue;
        const varName = `HOMEPAGE_VAR_${k.toUpperCase()}`;
        if (!/^[a-zA-Z_][a-zA-Z0-9_]*$/.test(varName)) {
          console.error(`[prepare-config] Warning: Skipping invalid environment variable name "${varName}" for key "${k}".`);
          continue;
        }
        if ((typeof v === 'string' && v !== '') || typeof v === 'number' || typeof v === 'boolean') {
          runtimeEnv[varName] = String(v);
        }
      }

      const envLines = Object.entries(runtimeEnv).map(([k, v]) => `${k}=${escapeShellValue(v)}`);
      if (envLines.length > 0) {
        writeAtomic(targetDir, 'runtime.env', envLines.join('\n') + '\n');
        logEntries.push(`runtime.env: generated from ${serviceConfigPath}`);
      }
    }
  } catch (err) {
    console.error(`[prepare-config] Error generating runtime.env: ${err.message}`);
  }

  try {
    const summary = `Homepage Config Merge Summary - ${new Date().toISOString()}\n` +
      logEntries.map(e => ` • ${e}`).join('\n') + '\n';
    fs.writeFileSync(path.join(targetDir, 'merge-summary.log'), summary, { mode: 0o644 });
  } catch (_) {}

  console.log(`[prepare-config] Configuration preparation complete.`);
  return runtimeEnv;
}

function runWithFallback(runFn = run) {
  try {
    return runFn() || {};
  } catch (fatalErr) {
    console.error(`[prepare-config] Fatal error during config preparation: ${fatalErr.message}`);
    console.error(`[prepare-config] Copying raw core configs to prevent container crash loop.`);
    copyFallback(CORE_DIR, TARGET_DIR, USER_DIR);
    const appCfg = resolveDefaultAppConfigDir();
    if (appCfg && appCfg !== TARGET_DIR) {
      copyFallback(CORE_DIR, appCfg, USER_DIR);
    }
    return {};
  }
}

function launch(args = [], deps = {}) {
  const {
    runFn = run,
    spawnFn = spawn,
    execFileSyncFn = execFileSync,
    getuidFn = process.getuid,
    env = process.env,
    onSignal = (sig, fn) => process.on(sig, fn),
    exitFn = (code) => process.exit(code)
  } = deps;

  const runtimeEnv = runWithFallback(runFn);

  if (typeof getuidFn === 'function' && getuidFn() === 0) {
    try {
      execFileSyncFn('chown', ['-R', 'node:node', '/config', '/app/config'], { stdio: 'ignore' });
    } catch (_) {}
  }

  const childEnv = { ...env, ...runtimeEnv };
  if (!childEnv.HOMEPAGE_ALLOWED_HOSTS) {
    childEnv.HOMEPAGE_ALLOWED_HOSTS = '*';
  }

  const childArgs = args.length > 0 ? args : ['node', 'server.js'];
  const child = spawnFn('/usr/local/bin/docker-entrypoint.sh', childArgs, {
    stdio: 'inherit',
    env: childEnv
  });

  for (const sig of ['SIGTERM', 'SIGINT']) {
    onSignal(sig, () => {
      try {
        child.kill(sig);
      } catch (_) {}
    });
  }

  child.on('error', (err) => {
    console.error(`[prepare-config] Failed to spawn docker-entrypoint.sh: ${err.message}`);
    exitFn(1);
  });

  child.on('exit', (code, signal) => {
    if (code !== null && code !== undefined) {
      exitFn(code);
    } else if (signal) {
      const sigNum = (os.constants && os.constants.signals && os.constants.signals[signal]) || 0;
      exitFn(sigNum ? 128 + sigNum : 1);
    } else {
      exitFn(0);
    }
  });

  return child;
}

if (require.main === module) {
  const cliArgs = process.argv.slice(2);
  if (cliArgs[0] === '--exec') {
    launch(cliArgs.slice(1));
  } else {
    runWithFallback();
    process.exit(0);
  }
}

module.exports = {
  run,
  launch,
  resolveDefaultCoreDir,
  resolveDefaultUserDir,
  resolveDefaultAppConfigDir,
  resolveYamlParser,
  parseYaml,
  safeRead,
  writeAtomic,
  copyFallback,
  composeParts,
  composeThemeAssets,
  resolveThemeAsset,
  escapeShellValue
};
