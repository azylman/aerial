'use strict';

const fs = require('node:fs');
const path = require('node:path');

const SHA_RE = /^[0-9a-f]{40}$/;
const SERVICE_RE = /^[a-z0-9][a-z0-9_-]*$/;

function requireValid(ok, message) {
  if (!ok) throw new Error(message);
}

function serviceToTagKey(service) {
  requireValid(
    typeof service === 'string' && SERVICE_RE.test(service),
    `Invalid service name: ${service}`
  );
  return `TAG_AERIAL_${service.toUpperCase().replace(/-/g, '_')}`;
}

function validateAndSortTags(tags, label) {
  requireValid(
    tags !== null && typeof tags === 'object' && !Array.isArray(tags),
    `${label} must be an object`
  );
  const sorted = {};
  for (const key of Object.keys(tags).sort()) {
    const val = tags[key];
    requireValid(
      typeof key === 'string' && key.length > 0 && typeof val === 'string' && SHA_RE.test(val),
      `Invalid ${label} entry: ${key}`
    );
    sorted[key] = val;
  }
  return sorted;
}

function updateCoreImagesLockfile({ previous, commit, changedServices, checkpointsConfig }) {
  requireValid(
    typeof commit === 'string' && SHA_RE.test(commit),
    `Invalid commit SHA: ${commit}`
  );
  requireValid(Array.isArray(changedServices), 'changedServices must be an array');

  const merged = {};
  let prevCommit = null;
  let prevSortedTags = null;
  const outCheckpoints = [];
  const recordedCommits = new Set();
  const outHistory = [];
  const recordedHistory = new Set();

  if (previous !== null && previous !== undefined) {
    requireValid(
      typeof previous === 'object' && !Array.isArray(previous),
      'previous must be an object'
    );
    if (previous.commit !== undefined && previous.commit !== null) {
      if (typeof previous.commit === 'string' && SHA_RE.test(previous.commit)) {
        prevCommit = previous.commit;
      }
    }
    if (previous.history !== undefined && previous.history !== null) {
      requireValid(Array.isArray(previous.history), 'previous.history must be an array');
      for (const h of previous.history) {
        requireValid(
          typeof h === 'string' && SHA_RE.test(h),
          `Invalid previous history commit: ${h}`
        );
        if (!recordedHistory.has(h)) {
          recordedHistory.add(h);
          outHistory.push(h);
        }
      }
    }
    if (previous.tags !== undefined && previous.tags !== null) {
      requireValid(
        typeof previous.tags === 'object' && !Array.isArray(previous.tags),
        'previous.tags must be an object'
      );
      for (const [k, v] of Object.entries(previous.tags)) {
        requireValid(
          typeof k === 'string' && k.length > 0 && typeof v === 'string' && SHA_RE.test(v),
          `Invalid previous tag entry: ${k}`
        );
        merged[k] = v;
      }
      prevSortedTags = {};
      for (const key of Object.keys(merged).sort()) {
        prevSortedTags[key] = merged[key];
      }
    }
    if (previous.checkpoints !== undefined && previous.checkpoints !== null) {
      requireValid(Array.isArray(previous.checkpoints), 'previous.checkpoints must be an array');
      for (const cp of previous.checkpoints) {
        requireValid(
          cp !== null && typeof cp === 'object' && !Array.isArray(cp),
          'previous checkpoint entry must be an object'
        );
        requireValid(
          typeof cp.commit === 'string' && SHA_RE.test(cp.commit),
          `Invalid previous checkpoint commit: ${cp.commit}`
        );
        const cpTags = validateAndSortTags(cp.tags, 'previous checkpoint tags');
        const reason = cp.reason === undefined ? '' : cp.reason;
        requireValid(typeof reason === 'string', 'previous checkpoint reason must be a string');
        if (!recordedCommits.has(cp.commit)) {
          recordedCommits.add(cp.commit);
          outCheckpoints.push({ commit: cp.commit, tags: cpTags, reason });
        }
      }
    }
  }

  for (const svc of changedServices) {
    merged[serviceToTagKey(svc)] = commit;
  }

  const sortedTags = {};
  for (const key of Object.keys(merged).sort()) {
    sortedTags[key] = merged[key];
  }

  const configByCommit = new Map();
  if (checkpointsConfig !== null && checkpointsConfig !== undefined) {
    requireValid(
      typeof checkpointsConfig === 'object' && !Array.isArray(checkpointsConfig),
      'checkpointsConfig must be an object'
    );
    if (checkpointsConfig.checkpoints !== undefined && checkpointsConfig.checkpoints !== null) {
      requireValid(
        Array.isArray(checkpointsConfig.checkpoints),
        'checkpointsConfig.checkpoints must be an array'
      );
      for (const cp of checkpointsConfig.checkpoints) {
        requireValid(
          cp !== null && typeof cp === 'object' && !Array.isArray(cp),
          'checkpoint config entry must be an object'
        );
        requireValid(
          typeof cp.commit === 'string' && SHA_RE.test(cp.commit),
          `Invalid checkpoint config commit: ${cp.commit}`
        );
        const reason = cp.reason === undefined ? '' : cp.reason;
        requireValid(typeof reason === 'string', 'checkpoint config reason must be a string');
        if (!configByCommit.has(cp.commit)) {
          configByCommit.set(cp.commit, reason);
        }
      }
    }
  }

  if (prevCommit && prevSortedTags && configByCommit.has(prevCommit) && !recordedCommits.has(prevCommit)) {
    recordedCommits.add(prevCommit);
    outCheckpoints.push({
      commit: prevCommit,
      tags: prevSortedTags,
      reason: configByCommit.get(prevCommit),
    });
  }

  if (configByCommit.has(commit) && !recordedCommits.has(commit)) {
    recordedCommits.add(commit);
    outCheckpoints.push({
      commit,
      tags: sortedTags,
      reason: configByCommit.get(commit),
    });
  }

  const result = {
    commit,
    tags: sortedTags,
  };
  if (outCheckpoints.length > 0) {
    result.checkpoints = outCheckpoints;
  }
  if (outCheckpoints.length > 0 || outHistory.length > 0) {
    if (prevCommit && !recordedHistory.has(prevCommit)) {
      recordedHistory.add(prevCommit);
      outHistory.push(prevCommit);
    }
    if (!recordedHistory.has(commit)) {
      recordedHistory.add(commit);
      outHistory.push(commit);
    }
    result.history = outHistory;
  }
  return result;
}

function parseArgs(argv) {
  const args = {};
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    if (
      flag === '--prev' ||
      flag === '--commit' ||
      flag === '--changed-json' ||
      flag === '--out' ||
      flag === '--checkpoints-file'
    ) {
      requireValid(i + 1 < argv.length, `Missing value for ${flag}`);
      args[flag.slice(2)] = argv[++i];
    } else {
      throw new Error(`Unknown argument: ${flag}`);
    }
  }
  requireValid(typeof args.commit === 'string' && args.commit.length > 0, 'Missing --commit');
  requireValid(typeof args['changed-json'] === 'string', 'Missing --changed-json');
  requireValid(typeof args.out === 'string' && args.out.length > 0, 'Missing --out');
  return args;
}

function main(argv = process.argv.slice(2)) {
  const args = parseArgs(argv);
  let previous = null;
  if (args.prev && fs.existsSync(args.prev)) {
    const raw = fs.readFileSync(args.prev, 'utf8').trim();
    if (raw.length > 0) {
      previous = JSON.parse(raw);
    }
  }
  let checkpointsConfig = null;
  if (args['checkpoints-file'] && fs.existsSync(args['checkpoints-file'])) {
    const raw = fs.readFileSync(args['checkpoints-file'], 'utf8').trim();
    if (raw.length > 0) {
      checkpointsConfig = JSON.parse(raw);
    }
  }
  const changedServices = JSON.parse(args['changed-json']);
  const result = updateCoreImagesLockfile({
    previous,
    commit: args.commit,
    changedServices,
    checkpointsConfig,
  });
  fs.mkdirSync(path.dirname(path.resolve(args.out)), { recursive: true });
  fs.writeFileSync(args.out, `${JSON.stringify(result, null, 2)}\n`, 'utf8');
  return result;
}

module.exports = {
  serviceToTagKey,
  updateCoreImagesLockfile,
  parseArgs,
  main,
};

if (require.main === module) {
  try {
    main();
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
