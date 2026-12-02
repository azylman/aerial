'use strict';
const fs = require('node:fs');
function requireValid(ok, message) { if (!ok) throw new Error(message); }
// CLI: build-metadata.cjs <manifest|final>
function parseArgs(argv) {
  const [mode, ...rest] = argv;
  requireValid(rest.length === 0, `Unknown argument: ${rest[0]}`);
  requireValid(mode === 'manifest' || mode === 'final', 'Invalid publisher mode');
  return {mode};
}
// JSON.parse alone accepts duplicate keys. Reject ambiguous records before
// interpreting them, including escaped spellings of the same property.
function parseStrict(raw) {
  requireValid(typeof raw === 'string' && Buffer.byteLength(raw) <= 65536, 'Invalid metadata payload');
  const stack = [];
  const tokens = raw.match(/"(?:[^"\\]|\\.)*"|[{}\[\]:,]|[^\s{}\[\]:,]+/g) || [];
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (t === '{') stack.push(new Set());
    else if (t === '[') stack.push(null);
    else if (t === '}' || t === ']') stack.pop();
    else if (t.startsWith('"') && tokens[i+1] === ':') {
      const key = JSON.parse(t), keys = stack.at(-1);
      requireValid(keys && !keys.has(key), 'Duplicate JSON key');
      keys.add(key);
    }
  }
  return JSON.parse(raw);
}
function selection(matrix, hasBuilds) {
  requireValid(hasBuilds === 'true' || hasBuilds === 'false', 'Missing build selection');
  if (hasBuilds === 'false') return [];
  const rows = JSON.parse(matrix);
  requireValid(Array.isArray(rows), 'Invalid matrix');
  const selected = rows.map(({service,image_name}) => ({service,image_name}));
  const seen = new Set();
  for (const row of selected) {
    requireValid(/^[a-z0-9][a-z0-9_-]*$/.test(row.service) && row.service !== 'none' && /^[a-z0-9][a-z0-9_-]*$/.test(row.image_name) && !seen.has(row.service), 'Invalid selection');
    seen.add(row.service);
  }
  return selected;
}
function directResults(base, rawResults) {
  requireValid(Array.isArray(base.selected), 'Missing selection');
  if (base.selected.length === 0 && (!rawResults || rawResults.trim() === '')) return [];
  requireValid(typeof rawResults === 'string' && rawResults.trim() !== '', 'Missing RESULTS_JSON');
  const records = parseStrict(rawResults);
  requireValid(Array.isArray(records), 'Invalid RESULTS_JSON');
  const owner = base.repository.split('/')[0].toLowerCase();
  const byService = new Map();
  for (const r of records) {
    requireValid(r !== null && typeof r === 'object' && !Array.isArray(r), 'Invalid result record');
    requireValid(base.selected.some(s => s.service === r.service && s.image_name === r.image_name), 'Unexpected service');
    requireValid(!byService.has(r.service), 'Duplicate result');
    requireValid(r.state === 'success' && r.pushed === true, 'Invalid result state');
    const expectedRef = `ghcr.io/${owner}/${r.image_name}:${base.execution_sha}`;
    requireValid(Array.isArray(r.image_refs) && r.image_refs.length === 1 && r.image_refs[0] === expectedRef, 'Invalid image_refs');
    if (r.digest !== undefined && r.digest !== '') {
      requireValid(typeof r.digest === 'string' && /^sha256:[a-f0-9]{64}$/.test(r.digest), 'Invalid digest');
    }
    byService.set(r.service, {
      service: r.service,
      image_name: r.image_name,
      state: 'success',
      pushed: true,
      source_attempt: base.run_attempt,
      image_refs: [expectedRef],
      ...(r.digest ? {digest: r.digest} : {})
    });
  }
  requireValid(byService.size === base.selected.length, 'Incomplete results');
  return base.selected.map(s => byService.get(s.service));
}
function externalID(m) { return `build-metadata:v1:${m.repository}:${m.run_id}:${m.run_attempt}:${m.kind}`; }
async function main(env=process.env, argv=process.argv.slice(2)) {
  const {mode} = parseArgs(argv);
  const event = JSON.parse(fs.readFileSync(env.GITHUB_EVENT_PATH,'utf8'));
  // Fork PRs keep native CI validation with their read-only token. Missing
  // transport records mean unavailable metadata, never an empty selection.
  const headRepo = event.pull_request?.head?.repo?.full_name;
  if (env.GITHUB_EVENT_NAME === 'pull_request' && headRepo !== env.GITHUB_REPOSITORY) {
    const message = 'Build metadata unavailable for fork pull requests: read-only token; native CI validation continues.\n';
    if (env.GITHUB_STEP_SUMMARY) fs.appendFileSync(env.GITHUB_STEP_SUMMARY,message);
    console.log(message.trim());
    return {status:'unavailable',reason:'fork_pull_request'};
  }
  const base = {version:1,kind:'manifest',repository:env.GITHUB_REPOSITORY,workflow_path:env.GITHUB_WORKFLOW_REF.split('@')[0].split('/').slice(2).join('/'),run_id:Number(env.GITHUB_RUN_ID),run_number:Number(env.GITHUB_RUN_NUMBER),run_attempt:Number(env.GITHUB_RUN_ATTEMPT),event:env.GITHUB_EVENT_NAME,source_sha:event.pull_request?.head.sha || env.GITHUB_SHA,execution_sha:env.GITHUB_SHA,pr_number:event.pull_request?.number || null,selected:selection(env.MATRIX_JSON,env.HAS_BUILDS)};
  const api = async (path,method='GET',body) => {
    const response = await fetch(`${env.GITHUB_API_URL || 'https://api.github.com'}${path}`,{method,headers:{Authorization:`Bearer ${env.GITHUB_TOKEN}`,Accept:'application/vnd.github+json','X-GitHub-Api-Version':'2022-11-28'},...(body ? {body:JSON.stringify(body)} : {})});
    requireValid(response.ok,`Checks API failed (${response.status})`);
    return response.json();
  };
  let metadata = base;
  if (mode === 'final') {
    const run = await api(`/repos/${base.repository}/actions/runs/${base.run_id}`);
    requireValid(!base.selected.length || env.MATRIX_RESULT === 'success', 'Current matrix did not succeed');
    requireValid(run.id === base.run_id && run.run_attempt === base.run_attempt && run.run_number === base.run_number && run.path === base.workflow_path && run.event === base.event && run.repository?.full_name === base.repository && run.head_sha === (event.pull_request?.head.sha || base.execution_sha), 'Workflow identity changed');
    const needs = JSON.parse(env.NEEDS_JSON);
    requireValid(Object.values(needs).every(n => ['success','skipped'].includes(n.result)), 'Upstream failure');
    metadata = {...base,kind:'final',results:directResults(base,env.RESULTS_JSON)};
  }
  const summary = JSON.stringify(metadata);
  requireValid(Buffer.byteLength(summary) <= 65536,'Metadata too large');
  const body = {name:'build-metadata',head_sha:base.source_sha,external_id:externalID(metadata),status:'completed',conclusion:'neutral',output:{title:'Build metadata v1',summary:`Build metadata v1: ${metadata.kind}`,text:summary}};
  await api(`/repos/${base.repository}/check-runs`,'POST',body);
}
module.exports = {parseArgs,parseStrict,selection,directResults,externalID,main};
if (require.main === module) main().catch(error => { console.error(error.message); process.exitCode=1; });
