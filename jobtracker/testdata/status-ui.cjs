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
  console, viewingSearchResults: false, allJobs: [], latestSearchRunID: null,
  toggleSearchFilters() {}, applyFilters() {}, setInterval: () => 1,
};
vm.createContext(context);
for (const name of ['checkActiveSearch', 'closeSearchResults', 'runCustomSearch', 'revealPanel', 'rememberClosedSearch', 'wasSearchClosed', 'updateSourceHealth', 'scanPresentation', 'showSearchCompletion', 'pollSearchStatus', 'pollRefreshStatus']) {
  vm.runInContext(shipped(name), context);
}
const tick = () => new Promise(resolve => setImmediate(resolve));
(async () => {
  elements.set('source-health', { textContent: 'default jobs' });
  for (const status of ['partial', 'failed', 'canceled', 'success']) {
    displayed = undefined; toast = undefined;
    response = { run_id: 'test-run', status, is_searching: false, query: 'synthetic', results: [{ id: 'useful' }], source_summary: 'lever: ' + status };
    context.pollSearchStatus(); await tick();
    assert.equal(displayed.length, 1, status + ' keeps useful results');
    assert.equal(elements.get('source-health').textContent, 'default jobs', 'a search does not describe the default jobs');
    assert.match(elements.get('search-status-msg').textContent, new RegExp('lever: ' + status), 'the search reports its own sources');
    assert.match(toast.title.toLowerCase(), new RegExp(status === 'success' ? 'complete' : status));
    assert.equal(toast.type === 'success', status === 'success');
  }
  response = { run_id: 'test-run', status: 'running', is_searching: true, partial_count: 1, partial_results: [{ id: 'early' }], sources: { lever: { status: 'failed' }, linkedin: { status: 'success' } }, message: 'Waiting for other sources' };
  context.pollSearchStatus(); await tick();
  assert.equal(displayed[0].id, 'early');
  assert.equal(elements.get('source-health').textContent, 'default jobs');
  assert.equal(elements.get('search-status-msg').textContent, 'Waiting for other sources lever: failed.', 'a failed source shows during the search');
  // On page load, an ended search must not hide the default jobs.
  const store = new Map();
  context.localStorage = { getItem: key => store.has(key) ? store.get(key) : null, setItem: (key, value) => store.set(key, value) };
  const load = async data => { displayed = undefined; response = data; context.document.getElementById('jobs-container').innerHTML = 'default jobs'; context.checkActiveSearch(); await tick(); };
  const ended = { run_id: 'ended', status: 'success', is_searching: false, query: 'synthetic', results: [{ id: 'found' }], source_summary: 'lever: success' };
  const message = () => elements.get('search-status-msg').textContent;
  for (const status of ['canceled', 'failed', 'success']) {
    elements.get('search-status-msg').textContent = '';
    await load({ ...ended, run_id: 'empty-' + status, status, results: [] });
    assert(message(), status + ' is reported once');
    elements.get('search-status-msg').textContent = '';
    await load({ ...ended, run_id: 'empty-' + status, status, results: [] });
    assert.equal(message(), '', status + ' is not repeated');
    assert.equal(elements.get('jobs-container').innerHTML, 'default jobs', status + ' search without results');
  }
  await load(ended);
  assert.equal(displayed.length, 1, 'open results survive a reload');
  context.closeSearchResults();
  await load(ended);
  assert.equal(displayed, undefined, 'closed results stay closed');
  await load({ ...ended, run_id: 'newer' });
  assert.equal(displayed.length, 1, 'a newer search still shows');
  // Reloading a closed but running search opens it again.
  context.closeSearchResults();
  await load({ ...ended, run_id: 'newer', is_searching: true });
  assert.equal(elements.get('custom-search-btn').disabled, true, 'a running search resumes');
  await load({ ...ended, run_id: 'newer' });
  assert.equal(displayed.length, 1, 'a resumed search keeps its results');
  // Closing must stick if a newer search is refused, or is still starting.
  const search = async (reply, whileStarting) => {
    context.document.getElementById('custom-search-input').value = 'another search';
    response = reply;
    context.runCustomSearch();
    if (whileStarting) context.closeSearchResults();
    await tick();
    if (!whileStarting) context.closeSearchResults();
  };
  await search({ error: 'Too many searches' }, false);
  await load({ ...ended, run_id: 'newer' });
  assert.equal(displayed, undefined, 'closed after a refused search');
  await search({ success: true, run_id: 'starting' }, true);
  await load({ ...ended, run_id: 'starting' });
  assert.equal(displayed, undefined, 'closed while starting');
  await search({ success: true, run_id: 'later' }, true);
  context.closeSearchResults(); // For example, results opened from history.
  await load({ ...ended, run_id: 'later' });
  assert.equal(displayed, undefined, 'still closed after closing something else');
  await search({ error: 'Too many searches' }, true);
  await load({ ...ended, run_id: 'later' });
  assert.equal(displayed, undefined, 'still closed after a search refused while starting');
  const panel = { classList: { remove(name) { this.removed = name; } }, scrollIntoView() { this.scrolled = true; } };
  context.revealPanel(panel);
  assert(panel.scrolled && panel.classList.removed === 'hidden', 'an opened panel is scrolled to');
  delete context.localStorage;
  await load(ended);
  assert.equal(displayed.length, 1, 'works without browser storage');
  context.activeSearchRunID = 'test-run';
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
