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

function updateCoreImagesLockfile({ previous, commit, changedServices }) {
  requireValid(
    typeof commit === 'string' && SHA_RE.test(commit),
    `Invalid commit SHA: ${commit}`
  );
  requireValid(Array.isArray(changedServices), 'changedServices must be an array');

  const merged = {};
  if (previous !== null && previous !== undefined) {
    requireValid(
      typeof previous === 'object' && !Array.isArray(previous),
      'previous must be an object'
    );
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
    }
  }

  for (const svc of changedServices) {
    merged[serviceToTagKey(svc)] = commit;
  }

  const sortedTags = {};
  for (const key of Object.keys(merged).sort()) {
    sortedTags[key] = merged[key];
  }

  return {
    commit,
    tags: sortedTags,
  };
}

function parseArgs(argv) {
  const args = {};
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    if (flag === '--prev' || flag === '--commit' || flag === '--changed-json' || flag === '--out') {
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
  const changedServices = JSON.parse(args['changed-json']);
  const result = updateCoreImagesLockfile({
    previous,
    commit: args.commit,
    changedServices,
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
