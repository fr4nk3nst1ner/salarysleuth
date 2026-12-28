// Execute the shipped polling functions with a synthetic DOM and local responses.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('web.go', 'utf8');
function shipped(name) {
  const start = source.indexOf('\t\tfunction ' + name + '(');
  assert(start >= 0, name + ' exists');
  const end = source.indexOf('\n\t\t}', start) + '\n\t\t}'.length;
  return source.slice(start, end);
}
const elements = new Map();
let response, displayed, toast, reloads = 0;
const context = {
  document: { getElementById(id) {
    if (!elements.has(id)) elements.set(id, { textContent: '', innerHTML: '', style: {}, classList: { add() {}, remove() {} } });
    return elements.get(id);
  } },
  fetch: async () => ({ json: async () => response }),
  showSearchResults: results => { displayed = results; },
  showToast: (type, title, message) => { toast = { type, title, message }; },
  resetSearchUI() {}, checkRefreshStatus() {}, clearInterval() {},
  setTimeout() { reloads++; }, location: { reload() {} },
  escapeHtml: text => text,
  activeSearchRunID: 'test-run', searchRequestSequence: 0,
  searchPollingInterval: 1, refreshPollingInterval: 1, lastPartialCount: 0,
  console
};
vm.createContext(context);
for (const name of ['updateSourceHealth', 'scanPresentation', 'showSearchCompletion', 'pollSearchStatus', 'pollRefreshStatus']) {
  vm.runInContext(shipped(name), context);
}
const tick = () => new Promise(resolve => setImmediate(resolve));
(async () => {
  for (const status of ['partial', 'failed', 'canceled', 'success']) {
    displayed = undefined; toast = undefined;
    response = { run_id: 'test-run', status, is_searching: false, query: 'synthetic', results: [{ id: 'useful' }], source_summary: 'lever: ' + status };
    context.pollSearchStatus(); await tick();
    assert.equal(displayed.length, 1, status + ' keeps useful results');
    assert.equal(elements.get('source-health').textContent, response.source_summary);
    assert.match(toast.title.toLowerCase(), new RegExp(status === 'success' ? 'complete' : status));
    assert.equal(toast.type === 'success', status === 'success');
  }
  response = { run_id: 'test-run', status: 'running', is_searching: true, partial_count: 1, partial_results: [{ id: 'early' }], source_summary: 'lever: failed', message: 'Waiting for other sources' };
  context.pollSearchStatus(); await tick();
  assert.equal(displayed[0].id, 'early');
  assert.equal(elements.get('source-health').textContent, 'lever: failed');
  let resolveOld;
  context.fetch = () => new Promise(resolve => { resolveOld = resolve; });
  context.pollSearchStatus();
  context.activeSearchRunID = 'new-run';
  context.searchRequestSequence++;
  displayed = undefined; toast = undefined;
  resolveOld({ json: async () => ({ run_id: 'test-run', status: 'success', results: [{ id: 'stale' }] }) });
  await tick();
  assert.equal(displayed, undefined, 'old response cannot replace a newer search');
  assert.equal(toast, undefined);
  context.fetch = async () => ({ json: async () => response });
  for (const status of ['partial', 'failed', 'canceled', 'success', 'unknown']) {
    toast = undefined;
    response = { status, is_refreshing: false, source_summary: 'linkedin: ' + status };
    const before = reloads;
    context.pollRefreshStatus(); await tick();
    assert.equal(toast.type === 'success', status === 'success');
    assert.equal(reloads > before, status === 'success', 'degraded outcome stays visible');
    assert.equal(elements.get('source-health').textContent, response.source_summary);
  }
  console.log('PASS shipped search/refresh polling: health, partial results, completion labels');
})().catch(error => { console.error(error); process.exitCode = 1; });
