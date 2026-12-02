const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const m = require('./build-metadata.cjs');

const SHA = 'a'.repeat(40);
const DIGEST = 'sha256:' + 'f'.repeat(64);
const base = {
  version: 1,
  kind: 'manifest',
  repository: 'Owner/repo',
  workflow_path: '.github/workflows/ci.yml',
  run_id: 1,
  run_number: 2,
  run_attempt: 2,
  event: 'push',
  source_sha: SHA,
  execution_sha: SHA,
  pr_number: null,
  selected: [
    {service: 'api', image_name: 'aerial-api'},
    {service: 'worker', image_name: 'aerial-worker'}
  ]
};

test('selection normalizes sentinel and rejects malformed input', () => {
  assert.deepEqual(m.selection('[{"service":"none"}]', 'false'), []);
  for (const matrix of [
    '[{"service":"none","image_name":"none"}]',
    '[{"service":"api","image_name":"api"},{"service":"api","image_name":"api"}]',
    'null'
  ]) {
    assert.throws(() => m.selection(matrix, 'true'));
  }
  assert.throws(() => m.selection('[]', undefined));
});

test('directResults validates 1:1 coverage, refs, digests, and states', () => {
  const apiRec = {
    service: 'api',
    image_name: 'aerial-api',
    state: 'success',
    pushed: true,
    image_refs: [`ghcr.io/owner/aerial-api:${SHA}`],
    digest: DIGEST
  };
  const workerRec = {
    service: 'worker',
    image_name: 'aerial-worker',
    state: 'success',
    pushed: true,
    image_refs: [`ghcr.io/owner/aerial-worker:${SHA}`]
  };

  // Out-of-order input is normalized to base.selected order with source_attempt attached.
  const out = m.directResults(base, JSON.stringify([workerRec, apiRec]));
  assert.deepEqual(out, [
    {...apiRec, source_attempt: 2},
    {...workerRec, source_attempt: 2}
  ]);

  // Empty selection accepts absent or empty RESULTS_JSON.
  assert.deepEqual(m.directResults({...base, selected: []}, undefined), []);
  assert.deepEqual(m.directResults({...base, selected: []}, ''), []);
  assert.deepEqual(m.directResults({...base, selected: []}, '[]'), []);

  const badCases = [
    {name: 'missing RESULTS_JSON when selected non-empty', raw: undefined, err: /Missing RESULTS_JSON/},
    {name: 'missing service', raw: JSON.stringify([apiRec]), err: /Incomplete results/},
    {name: 'duplicate service', raw: JSON.stringify([apiRec, apiRec]), err: /Duplicate result/},
    {name: 'unexpected service', raw: JSON.stringify([apiRec, workerRec, {...apiRec, service: 'extra', image_name: 'aerial-extra'}]), err: /Unexpected service/},
    {name: 'wrong image_name', raw: JSON.stringify([{...apiRec, image_name: 'other'}, workerRec]), err: /Unexpected service/},
    {name: 'non-success state', raw: JSON.stringify([{...apiRec, state: 'failure'}, workerRec]), err: /Invalid result state/},
    {name: 'pushed false', raw: JSON.stringify([{...apiRec, pushed: false}, workerRec]), err: /Invalid result state/},
    {name: 'wrong image ref tag', raw: JSON.stringify([{...apiRec, image_refs: ['ghcr.io/owner/aerial-api:latest']}, workerRec]), err: /Invalid image_refs/},
    {name: 'empty image_refs', raw: JSON.stringify([{...apiRec, image_refs: []}, workerRec]), err: /Invalid image_refs/},
    {name: 'invalid digest', raw: JSON.stringify([{...apiRec, digest: 'sha256:short'}, workerRec]), err: /Invalid digest/}
  ];
  for (const tc of badCases) {
    assert.throws(() => m.directResults(base, tc.raw), tc.err, tc.name);
  }
});

test('publisher final publishes direct RESULTS_JSON without listing check-runs', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'metadata-direct-'));
  const eventPath = path.join(dir, 'event.json');
  fs.writeFileSync(eventPath, '{}');
  const savedFetch = global.fetch;
  try {
    const selected = [{service: 'api', image_name: 'aerial-api'}];
    const results = [{
      service: 'api',
      image_name: 'aerial-api',
      state: 'success',
      pushed: true,
      image_refs: [`ghcr.io/owner/aerial-api:${SHA}`],
      digest: DIGEST
    }];
    const env = {
      GITHUB_EVENT_PATH: eventPath,
      GITHUB_REPOSITORY: 'owner/repo',
      GITHUB_WORKFLOW_REF: 'owner/repo/.github/workflows/ci.yml@refs/heads/main',
      GITHUB_RUN_ID: '1',
      GITHUB_RUN_NUMBER: '2',
      GITHUB_RUN_ATTEMPT: '1',
      GITHUB_EVENT_NAME: 'push',
      GITHUB_SHA: SHA,
      MATRIX_JSON: JSON.stringify(selected),
      HAS_BUILDS: 'true',
      MATRIX_RESULT: 'success',
      NEEDS_JSON: '{}',
      RESULTS_JSON: JSON.stringify(results)
    };
    const calls = [];
    let published;
    global.fetch = async (url, options) => {
      calls.push(`${options.method} ${url}`);
      if (options.method === 'POST') {
        published = JSON.parse(options.body);
        return {ok: true, json: async () => ({id: 42})};
      }
      if (url.includes('/actions/runs/')) {
        return {
          ok: true,
          json: async () => ({
            id: 1,
            run_attempt: 1,
            run_number: 2,
            path: '.github/workflows/ci.yml',
            event: 'push',
            repository: {full_name: 'owner/repo'},
            head_sha: SHA
          })
        };
      }
      throw new Error(`Unexpected API call: ${options.method} ${url}`);
    };

    await m.main(env, ['final']);
    assert.equal(calls.length, 2);
    assert.match(calls[0], /^GET .*\/actions\/runs\/1$/);
    assert.match(calls[1], /^POST .*\/check-runs$/);
    assert.equal(published.name, 'build-metadata');
    assert.equal(published.head_sha, SHA);
    assert.equal(published.conclusion, 'neutral');
    const payload = JSON.parse(published.output.text);
    assert.equal(payload.kind, 'final');
    assert.deepEqual(payload.results, [{...results[0], source_attempt: 1}]);

    // Provenance and upstream failure checks fail closed.
    await assert.rejects(m.main({...env, MATRIX_RESULT: 'failure'}, ['final']), /Current matrix did not succeed/);
    await assert.rejects(m.main({...env, NEEDS_JSON: '{"test":{"result":"failure"}}'}, ['final']), /Upstream failure/);
    await assert.rejects(m.main({...env, GITHUB_RUN_ID: '99'}, ['final']), /Workflow identity changed/);
  } finally {
    global.fetch = savedFetch;
    fs.rmSync(dir, {recursive: true, force: true});
  }
});

test('HAS_BUILDS=false PR/no-op manifest and final publish cleanly', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'metadata-noop-'));
  const eventPath = path.join(dir, 'event.json');
  const prHead = 'c'.repeat(40);
  fs.writeFileSync(eventPath, JSON.stringify({
    pull_request: {number: 3, head: {sha: prHead, repo: {full_name: 'owner/repo'}}}
  }));
  const savedFetch = global.fetch;
  try {
    const env = {
      GITHUB_EVENT_PATH: eventPath,
      GITHUB_REPOSITORY: 'owner/repo',
      GITHUB_WORKFLOW_REF: 'owner/repo/.github/workflows/ci.yml@refs/pull/3/merge',
      GITHUB_RUN_ID: '1',
      GITHUB_RUN_NUMBER: '2',
      GITHUB_RUN_ATTEMPT: '1',
      GITHUB_EVENT_NAME: 'pull_request',
      GITHUB_SHA: 'b'.repeat(40),
      MATRIX_JSON: '[]',
      HAS_BUILDS: 'false',
      MATRIX_RESULT: 'skipped',
      NEEDS_JSON: '{"test":{"result":"success"}}'
    };
    const posted = [];
    global.fetch = async (url, options) => {
      if (options.method === 'POST') {
        posted.push(JSON.parse(options.body));
        return {ok: true, json: async () => ({id: posted.length})};
      }
      if (url.includes('/actions/runs/')) {
        return {
          ok: true,
          json: async () => ({
            id: 1,
            run_attempt: 1,
            run_number: 2,
            path: '.github/workflows/ci.yml',
            event: 'pull_request',
            repository: {full_name: 'owner/repo'},
            head_sha: prHead
          })
        };
      }
      throw new Error(`Unexpected API call: ${options.method} ${url}`);
    };

    await m.main(env, ['manifest']);
    await m.main(env, ['final']);
    assert.equal(posted.length, 2);
    assert.equal(posted[0].head_sha, prHead);
    assert.equal(JSON.parse(posted[0].output.text).kind, 'manifest');
    assert.deepEqual(JSON.parse(posted[0].output.text).selected, []);
    assert.equal(posted[1].head_sha, prHead);
    assert.equal(JSON.parse(posted[1].output.text).kind, 'final');
    assert.deepEqual(JSON.parse(posted[1].output.text).results, []);

    global.fetch = async () => ({ok: false, status: 403});
    await assert.rejects(m.main(env, ['manifest']), /403/);
  } finally {
    global.fetch = savedFetch;
    fs.rmSync(dir, {recursive: true, force: true});
  }
});

test('fork pull requests skip publication with a step summary', async () => {
  const savedFetch = global.fetch;
  for (const repo of [{full_name: 'contributor/repo'}, null]) {
    for (const mode of ['manifest', 'final']) {
      const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'metadata-fork-'));
      try {
        fs.writeFileSync(path.join(dir, 'event'), JSON.stringify({
          pull_request: {number: 3, head: {sha: 'c'.repeat(40), repo}}
        }));
        global.fetch = async () => { throw new Error('read-only fork token cannot publish checks'); };
        const outcome = await m.main({
          GITHUB_EVENT_PATH: path.join(dir, 'event'),
          GITHUB_EVENT_NAME: 'pull_request',
          GITHUB_REPOSITORY: 'owner/repo',
          GITHUB_STEP_SUMMARY: path.join(dir, 'summary')
        }, [mode]);
        assert.deepEqual(outcome, {status: 'unavailable', reason: 'fork_pull_request'});
        assert.match(fs.readFileSync(path.join(dir, 'summary'), 'utf8'), /unavailable for fork pull requests/);
      } finally {
        fs.rmSync(dir, {recursive: true, force: true});
      }
    }
  }
  global.fetch = savedFetch;
});

test('parseArgs validates mode and rejects unknown arguments', () => {
  assert.deepEqual(m.parseArgs(['manifest']), {mode: 'manifest'});
  assert.deepEqual(m.parseArgs(['final']), {mode: 'final'});
  assert.throws(() => m.parseArgs(['running']), /Invalid publisher mode/);
  assert.throws(() => m.parseArgs(['result']), /Invalid publisher mode/);
  assert.throws(() => m.parseArgs(['final', '--repo=x']), /Unknown argument: --repo=x/);
});

test('parseStrict rejects ambiguous or oversized JSON', () => {
  const tests = [
    {name: 'plain object', raw: '{"a":{"b":[1,{"c":2}]}}', want: {a: {b: [1, {c: 2}]}}},
    {name: 'same key in sibling objects', raw: '[{"a":1},{"a":2}]', want: [{a: 1}, {a: 2}]},
    {name: 'top-level duplicate', raw: '{"version":1,"version":1}', error: /Duplicate JSON key/},
    {name: 'nested duplicate', raw: '{"n":{"a":1,"a":2}}', error: /Duplicate JSON key/},
    {name: 'escaped duplicate', raw: '{"a":1,"\\u0061":2}', error: /Duplicate JSON key/},
    {name: 'oversized', raw: '"' + 'x'.repeat(65536) + '"', error: /Invalid metadata payload/},
    {name: 'not a string', raw: undefined, error: /Invalid metadata payload/}
  ];
  for (const tc of tests) {
    if (tc.error) assert.throws(() => m.parseStrict(tc.raw), tc.error, tc.name);
    else assert.deepEqual(m.parseStrict(tc.raw), tc.want, tc.name);
  }
});
