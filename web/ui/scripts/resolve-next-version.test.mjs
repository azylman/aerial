import test from 'node:test';
import assert from 'node:assert/strict';
import { parseSemver, compareSemver, resolvePublishMeta } from './resolve-next-version.mjs';

test('parseSemver strips prefixes and rejects junk', () => {
  assert.equal(parseSemver('ui-v1.2.3').version, '1.2.3');
  assert.equal(parseSemver('v1.2.3-rc.1').prerelease, 'rc.1');
  assert.throws(() => parseSemver('1.2'));
  assert.throws(() => parseSemver('abc'));
});

test('compareSemver orders versions', () => {
  assert.equal(compareSemver('1.2.3', '1.2.4'), -1);
  assert.equal(compareSemver('1.10.0', '1.9.0'), 1);
  assert.equal(compareSemver('1.0.0', '1.0.0'), 0);
});

test('dispatch defaults to dry run 0.1.0', () => {
  assert.deepEqual(resolvePublishMeta({ eventName: 'workflow_dispatch' }),
    { version: '0.1.0', dry_run: true, dist_tag: 'latest' });
});

test('dispatch non-dry-run requires version', () => {
  assert.throws(() => resolvePublishMeta({ eventName: 'workflow_dispatch', inputDryRun: 'false' }));
  assert.equal(resolvePublishMeta({ eventName: 'workflow_dispatch', inputDryRun: false, inputVersion: 'ui-v0.3.0-beta.1' }).dist_tag, 'next');
});

test('tag push publishes exact version', () => {
  assert.deepEqual(resolvePublishMeta({ eventName: 'push', refName: 'ui-v0.4.0' }),
    { version: '0.4.0', dry_run: false, dist_tag: 'latest' });
  assert.throws(() => resolvePublishMeta({ eventName: 'push', refName: 'ui-vnope' }));
});

test('main push bumps highest of npm and tags', () => {
  const r = resolvePublishMeta({ eventName: 'push', refName: 'main', npmLatest: '0.2.1',
    gitTags: ['refs/tags/ui-v0.2.5', 'refs/tags/ui-v0.2.3', 'refs/tags/ui-v0.3.0-rc.1'] });
  assert.equal(r.version, '0.2.6');
  assert.equal(r.dry_run, false);
});

test('main push with nothing published yields 0.1.0', () => {
  assert.equal(resolvePublishMeta({ eventName: 'push', refName: 'refs/heads/main', gitTags: [] }).version, '0.1.0');
});

test('main push rejects invalid npmLatest', () => {
  assert.throws(() => resolvePublishMeta({ eventName: 'push', refName: 'main', npmLatest: 'bad' }));
});

test('main push uses npmLatest when above every tag', () => {
  const r = resolvePublishMeta({ eventName: 'push', refName: 'main', npmLatest: '0.2.7',
    gitTags: ['refs/tags/ui-v0.2.5'] });
  assert.equal(r.version, '0.2.8');
});

test('main push uses highest published version when latest moved backwards', () => {
  const r = resolvePublishMeta({ eventName: 'push', refName: 'main', npmLatest: '0.1.5',
    npmVersions: ['0.1.5', '0.2.3', '0.3.0-rc.1'], gitTags: [] });
  assert.equal(r.version, '0.2.4');
});
