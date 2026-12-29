#!/usr/bin/env node
// Resolves publish metadata (version, dry_run, dist_tag) for the
// @azylman/aerial-ui npm publish workflow. Node built-ins only.
import { pathToFileURL } from 'node:url';

const SEMVER_RE =
  /^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+([0-9A-Za-z.-]+))?$/;

export function parseSemver(raw) {
  const text = String(raw ?? '').trim().replace(/^ui-v/, '').replace(/^v/, '');
  const m = SEMVER_RE.exec(text);
  if (!m) throw new Error(`Invalid semver version: ${raw}`);
  return {
    major: Number(m[1]),
    minor: Number(m[2]),
    patch: Number(m[3]),
    prerelease: m[4] ?? null,
    build: m[5] ?? null,
    version: text,
  };
}

function comparePre(a, b) {
  if (a === b) return 0;
  if (a === null) return 1;
  if (b === null) return -1;
  const pa = a.split('.');
  const pb = b.split('.');
  for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
    if (pa[i] === undefined) return -1;
    if (pb[i] === undefined) return 1;
    const na = /^\d+$/.test(pa[i]);
    const nb = /^\d+$/.test(pb[i]);
    if (na && nb) {
      const d = Number(pa[i]) - Number(pb[i]);
      if (d !== 0) return d < 0 ? -1 : 1;
    } else if (na) return -1;
    else if (nb) return 1;
    else if (pa[i] !== pb[i]) return pa[i] < pb[i] ? -1 : 1;
  }
  return 0;
}

export function compareSemver(a, b) {
  const x = typeof a === 'string' ? parseSemver(a) : a;
  const y = typeof b === 'string' ? parseSemver(b) : b;
  for (const k of ['major', 'minor', 'patch']) {
    if (x[k] !== y[k]) return x[k] < y[k] ? -1 : 1;
  }
  return comparePre(x.prerelease, y.prerelease);
}

export function bumpPatch(version) {
  const v = typeof version === 'string' ? parseSemver(version) : version;
  return `${v.major}.${v.minor}.${v.patch + 1}`;
}

function distTagFor(version) {
  return parseSemver(version).prerelease ? 'next' : 'latest';
}

export function resolvePublishMeta({
  eventName,
  refName,
  inputVersion,
  inputDryRun,
  npmLatest,
  gitTags,
} = {}) {
  if (eventName === 'workflow_dispatch') {
    const dryRun = !(inputDryRun === false || String(inputDryRun) === 'false');
    let raw = inputVersion ? String(inputVersion) : '';
    if (!raw) {
      if (!dryRun) throw new Error('inputs.version is required when dry_run is false.');
      raw = '0.1.0';
    }
    const version = parseSemver(raw).version;
    return { version, dry_run: dryRun, dist_tag: distTagFor(version) };
  }
  if (eventName !== 'push') throw new Error(`Unsupported event: ${eventName}`);

  const ref = String(refName ?? '');
  if (ref === 'main' || ref === 'refs/heads/main') {
    const candidates = [];
    if (npmLatest) {
      const p = parseSemver(npmLatest);
      if (!p.prerelease) candidates.push(p);
    }
    for (const tag of gitTags ?? []) {
      const m = /^(?:refs\/tags\/)?ui-v(\d+\.\d+\.\d+)$/.exec(String(tag).trim());
      if (m) candidates.push(parseSemver(m[1]));
    }
    const version = candidates.length
      ? bumpPatch(candidates.reduce((h, c) => (compareSemver(c, h) > 0 ? c : h)))
      : '0.1.0';
    return { version, dry_run: false, dist_tag: 'latest' };
  }
  const version = parseSemver(ref.replace(/^refs\/tags\//, '')).version;
  return { version, dry_run: false, dist_tag: distTagFor(version) };
}

function main() {
  const e = process.env;
  try {
    const meta = resolvePublishMeta({
      eventName: e.EVENT_NAME,
      refName: e.REF_NAME,
      inputVersion: e.INPUT_VERSION,
      inputDryRun: e.INPUT_DRY_RUN === '' ? undefined : e.INPUT_DRY_RUN,
      npmLatest: e.NPM_LATEST || undefined,
      gitTags: (e.GIT_TAGS ?? '').split(/\s+/).filter(Boolean),
    });
    for (const [k, v] of Object.entries(meta)) console.log(`${k}=${v}`);
  } catch (err) {
    console.error(`::error::${err.message}`);
    process.exit(1);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) main();
