'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const lock = require('./core-images-lockfile.cjs');

const SHA_A = 'a'.repeat(40);
const SHA_B = 'b'.repeat(40);
const SHA_C = 'c'.repeat(40);

test('serviceToTagKey converts service names to TAG_AERIAL_ upper snake case', () => {
  assert.equal(lock.serviceToTagKey('eri-restate'), 'TAG_AERIAL_ERI_RESTATE');
  assert.equal(lock.serviceToTagKey('bsky-mcp'), 'TAG_AERIAL_BSKY_MCP');
  assert.equal(lock.serviceToTagKey('eri'), 'TAG_AERIAL_ERI');
  assert.equal(lock.serviceToTagKey('haro_v2'), 'TAG_AERIAL_HARO_V2');

  for (const bad of ['', 'Eri', '-eri', 'eri/restate', 'eri restate', null, undefined, 42]) {
    assert.throws(() => lock.serviceToTagKey(bad), /Invalid service name/);
  }
});

test('updateCoreImagesLockfile bootstraps from empty previous', () => {
  const out = lock.updateCoreImagesLockfile({
    previous: null,
    commit: SHA_A,
    changedServices: ['haro', 'eri-restate', 'bsky-mcp'],
  });

  assert.deepEqual(out, {
    commit: SHA_A,
    tags: {
      TAG_AERIAL_BSKY_MCP: SHA_A,
      TAG_AERIAL_ERI_RESTATE: SHA_A,
      TAG_AERIAL_HARO: SHA_A,
    },
  });
  assert.deepEqual(Object.keys(out.tags), [
    'TAG_AERIAL_BSKY_MCP',
    'TAG_AERIAL_ERI_RESTATE',
    'TAG_AERIAL_HARO',
  ]);
});

test('updateCoreImagesLockfile preserves unchanged SHAs on incremental update', () => {
  const prev = {
    commit: SHA_A,
    tags: {
      TAG_AERIAL_ERI: SHA_A,
      TAG_AERIAL_HARO: SHA_A,
    },
  };

  const out = lock.updateCoreImagesLockfile({
    previous: prev,
    commit: SHA_B,
    changedServices: ['eri', 'vanadis'],
  });

  assert.deepEqual(out, {
    commit: SHA_B,
    tags: {
      TAG_AERIAL_ERI: SHA_B,
      TAG_AERIAL_HARO: SHA_A,
      TAG_AERIAL_VANADIS: SHA_B,
    },
  });
});

test('updateCoreImagesLockfile advances commit only when changedServices is empty', () => {
  const prev = {
    commit: SHA_A,
    tags: {
      TAG_AERIAL_ERI: SHA_A,
      TAG_AERIAL_HARO: SHA_B,
    },
  };

  const out = lock.updateCoreImagesLockfile({
    previous: prev,
    commit: SHA_C,
    changedServices: [],
  });

  assert.deepEqual(out, {
    commit: SHA_C,
    tags: {
      TAG_AERIAL_ERI: SHA_A,
      TAG_AERIAL_HARO: SHA_B,
    },
  });
});

test('updateCoreImagesLockfile produces deterministic lexicographical key ordering', () => {
  const out = lock.updateCoreImagesLockfile({
    previous: {
      commit: SHA_A,
      tags: {
        TAG_AERIAL_Z_SVC: SHA_A,
        TAG_AERIAL_A_SVC: SHA_A,
      },
    },
    commit: SHA_B,
    changedServices: ['m-svc', 'b-svc'],
  });

  assert.deepEqual(Object.keys(out.tags), [
    'TAG_AERIAL_A_SVC',
    'TAG_AERIAL_B_SVC',
    'TAG_AERIAL_M_SVC',
    'TAG_AERIAL_Z_SVC',
  ]);
});

test('updateCoreImagesLockfile rejects invalid SHAs and malformed inputs', () => {
  for (const badSha of ['', 'abc123', 'A'.repeat(40), 'g'.repeat(40), 'a'.repeat(39), 'a'.repeat(41), null]) {
    assert.throws(
      () => lock.updateCoreImagesLockfile({ previous: null, commit: badSha, changedServices: [] }),
      /Invalid commit SHA/
    );
  }
  assert.throws(
    () => lock.updateCoreImagesLockfile({ previous: null, commit: SHA_A, changedServices: 'eri' }),
    /changedServices must be an array/
  );
  assert.throws(
    () => lock.updateCoreImagesLockfile({ previous: { tags: { TAG_AERIAL_ERI: 'not-a-sha' } }, commit: SHA_A, changedServices: [] }),
    /Invalid previous tag entry/
  );
});

test('CLI main handles missing prev, incremental updates, and formatted trailing newline', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'core-lockfile-'));
  try {
    const outPath = path.join(dir, 'core-images.json');

    // Bootstrap when --prev does not exist yet
    lock.main([
      '--prev', outPath,
      '--commit', SHA_A,
      '--changed-json', '["haro","eri-restate"]',
      '--out', outPath,
    ]);
    const raw1 = fs.readFileSync(outPath, 'utf8');
    assert.ok(raw1.endsWith('\n'));
    assert.deepEqual(JSON.parse(raw1), {
      commit: SHA_A,
      tags: {
        TAG_AERIAL_ERI_RESTATE: SHA_A,
        TAG_AERIAL_HARO: SHA_A,
      },
    });

    // Incremental update reading existing --prev
    lock.main([
      '--prev', outPath,
      '--commit', SHA_B,
      '--changed-json', '["eri-restate"]',
      '--out', outPath,
    ]);
    const raw2 = fs.readFileSync(outPath, 'utf8');
    assert.ok(raw2.endsWith('\n'));
    assert.deepEqual(JSON.parse(raw2), {
      commit: SHA_B,
      tags: {
        TAG_AERIAL_ERI_RESTATE: SHA_B,
        TAG_AERIAL_HARO: SHA_A,
      },
    });
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('parseArgs rejects missing or unknown arguments', () => {
  assert.throws(() => lock.parseArgs(['--unknown', '1']), /Unknown argument/);
  assert.throws(() => lock.parseArgs(['--commit', SHA_A, '--changed-json', '[]']), /Missing --out/);
  assert.throws(() => lock.parseArgs(['--commit', SHA_A, '--out', 'x']), /Missing --changed-json/);
  assert.throws(() => lock.parseArgs(['--changed-json', '[]', '--out', 'x']), /Missing --commit/);
  assert.throws(() => lock.parseArgs(['--commit', SHA_A, '--changed-json', '[]', '--out', 'x', '--checkpoints-file']), /Missing value for --checkpoints-file/);
});

test('updateCoreImagesLockfile records and preserves checkpoints in chronological order', () => {
  const SHA_D = 'd'.repeat(40);
  const checkpointsConfig = {
    checkpoints: [
      { commit: SHA_A, reason: 'pre-drop-legacy-table' },
      { commit: SHA_B, reason: 'post-backfill-v2' },
      { commit: SHA_C, reason: 'final-cleanup' },
    ],
  };

  // First transition: previous=SHA_A, current=SHA_B -> records both SHA_A and SHA_B in order.
  const out1 = lock.updateCoreImagesLockfile({
    previous: {
      commit: SHA_A,
      tags: {
        TAG_AERIAL_ERI: SHA_A,
        TAG_AERIAL_HARO: SHA_A,
      },
    },
    commit: SHA_B,
    changedServices: ['eri'],
    checkpointsConfig,
  });

  assert.deepEqual(out1, {
    commit: SHA_B,
    tags: {
      TAG_AERIAL_ERI: SHA_B,
      TAG_AERIAL_HARO: SHA_A,
    },
    checkpoints: [
      {
        commit: SHA_A,
        tags: { TAG_AERIAL_ERI: SHA_A, TAG_AERIAL_HARO: SHA_A },
        reason: 'pre-drop-legacy-table',
      },
      {
        commit: SHA_B,
        tags: { TAG_AERIAL_ERI: SHA_B, TAG_AERIAL_HARO: SHA_A },
        reason: 'post-backfill-v2',
      },
    ],
    history: [SHA_A, SHA_B],
  });

  // Next transition: previous=SHA_B (already recorded), current=SHA_C -> preserves A & B, appends C.
  const out2 = lock.updateCoreImagesLockfile({
    previous: out1,
    commit: SHA_C,
    changedServices: ['haro'],
    checkpointsConfig,
  });

  assert.deepEqual(out2.checkpoints, [
    {
      commit: SHA_A,
      tags: { TAG_AERIAL_ERI: SHA_A, TAG_AERIAL_HARO: SHA_A },
      reason: 'pre-drop-legacy-table',
    },
    {
      commit: SHA_B,
      tags: { TAG_AERIAL_ERI: SHA_B, TAG_AERIAL_HARO: SHA_A },
      reason: 'post-backfill-v2',
    },
    {
      commit: SHA_C,
      tags: { TAG_AERIAL_ERI: SHA_B, TAG_AERIAL_HARO: SHA_C },
      reason: 'final-cleanup',
    },
  ]);

  // Subsequent non-checkpoint commit preserves existing checkpoints unchanged and appends to history.
  const out3 = lock.updateCoreImagesLockfile({
    previous: out2,
    commit: SHA_D,
    changedServices: ['eri'],
    checkpointsConfig,
  });
  assert.deepEqual(out3.checkpoints, out2.checkpoints);
  assert.deepEqual(out3.history, [SHA_A, SHA_B, SHA_C, SHA_D]);
});

test('CLI main loads --checkpoints-file and records matching checkpoint', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'core-lockfile-cp-'));
  try {
    const outPath = path.join(dir, 'core-images.json');
    const cpPath = path.join(dir, 'checkpoints.json');
    fs.writeFileSync(
      cpPath,
      JSON.stringify({ checkpoints: [{ commit: SHA_A, reason: 'schema-v2' }] }),
      'utf8'
    );

    lock.main([
      '--prev', outPath,
      '--commit', SHA_A,
      '--changed-json', '["eri"]',
      '--checkpoints-file', cpPath,
      '--out', outPath,
    ]);
    const parsed = JSON.parse(fs.readFileSync(outPath, 'utf8'));
    assert.deepEqual(parsed.checkpoints, [
      {
        commit: SHA_A,
        tags: { TAG_AERIAL_ERI: SHA_A },
        reason: 'schema-v2',
      },
    ]);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
