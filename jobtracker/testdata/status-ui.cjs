// Execute the shipped polling functions with a synthetic DOM and local responses.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { shipped } = require('./page.cjs');
const elements = new Map();
let response, displayed, toast, reloads = 0, healthLoads = 0, expectedLoads = 0;
const otherPanel = { classList: { add(name) { this.added = name; } } };
const context = {
  document: { querySelectorAll: () => [otherPanel], getElementById(id) {
    if (!elements.has(id)) elements.set(id, { textContent: '', innerHTML: '', style: {}, classList: { add() {}, remove() {} } });
    return elements.get(id);
  } },
  fetch: async () => ({ json: async () => response }),
  showSearchResults: results => { displayed = results; },
  showToast: (type, title, message) => { toast = { type, title, message }; },
  loadSourceHealth() { healthLoads++; },
  resetSearchUI() { context.document.getElementById('custom-search-btn').disabled = false; }, checkRefreshStatus() {}, clearInterval() {},
  setTimeout() { reloads++; }, location: { reload() {} },
  activeSearchRunID: 'test-run', searchRequestSequence: 0,
  searchPollingInterval: 1, refreshPollingInterval: 1, lastPartialShown: '',
  console, viewingSearchResults: false, allJobs: [], latestSearchRunID: null, readyList: '', linkedSearch: '', listRequest: 0, salaryOnlyBeforeSearch: null,
  countUse() {}, toggleSearchFilters() {}, applyFilters() {}, showEmailAlertButton() {}, setInterval: () => 1,
};
context.showResumeStrip = context.showInsights = () => {};
vm.createContext(context);
for (const name of ['escapeHtml', 'postedPay', 'checkActiveSearch', 'closeSearchResults', 'runCustomSearch', 'searchRefused', 'revealPanel', 'rememberClosedSearch', 'wasSearchClosed', 'renderSourceHealth', 'scanPresentation', 'showSearchCompletion', 'pollSearchStatus', 'pollRefreshStatus']) {
  vm.runInContext(shipped(name), context);
}
const tick = () => new Promise(resolve => setImmediate(resolve));
(async () => {
  for (const status of ['partial', 'failed', 'canceled', 'success']) {
    displayed = undefined; toast = undefined;
    response = { run_id: 'test-run', status, is_searching: false, query: 'synthetic', results: [{ id: 'useful' }], source_summary: 'lever: ' + status };
    context.pollSearchStatus(); await tick();
    assert.equal(displayed.length, 1, status + ' keeps useful results');
    assert.equal(healthLoads, 0, 'a search does not describe the default jobs');
    if (status === 'success') assert.equal(elements.get('search-status-msg').textContent, 'Search Complete: 1 job for "synthetic".');
    else assert.match(elements.get('search-status-msg').textContent, new RegExp('lever: ' + status), 'an incomplete search names its sources');
    assert.match(toast.title.toLowerCase(), new RegExp(status === 'success' ? 'complete' : status));
    assert.equal(toast.type === 'success', status === 'success');
  }
  response = { run_id: 'test-run', status: 'running', is_searching: true, results: [{ job: { id: 'early' } }], sources: { lever: { status: 'failed' }, linkedin: { status: 'success' } }, message: 'Waiting for other sources' };
  context.pollSearchStatus(); await tick();
  assert.equal(displayed[0].job.id, 'early');
  assert.equal(healthLoads, 0);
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
  // A refused search goes back to the default list and says why.
  context.viewingSearchResults = false;
  elements.get('custom-search-input').value = 'over the limit';
  response = { error: 'Limit reached' };
  context.runCustomSearch(); await tick();
  assert.equal(context.viewingSearchResults, false, 'a refused search does not keep waiting');
  assert.equal(elements.get('search-status-msg').textContent, 'Limit reached');
  assert.equal(elements.get('search-status-msg').style.display, 'block');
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
  assert.equal(otherPanel.classList.added, 'hidden', 'only one panel is open at a time');
  // A second search cannot start while one is running, for example with Enter.
  let started = 0;
  const reply = context.fetch;
  context.fetch = async (...args) => { started++; return reply(...args); };
  elements.get('custom-search-btn').disabled = true;
  context.runCustomSearch(); await tick();
  assert.equal(started, 0, 'a running search is not doubled');
  elements.get('custom-search-btn').disabled = false;
  context.fetch = reply;
  // Searches start with the salary filter off, and closing one restores it.
  const fields = {}, presets = ['', 'Data Scientist'].map(query => ({ dataset: { query }, classList: { toggle(name, on) { this.active = on; } } }));
  const filters = { currentSearchQuery: 'data scientist', salaryOnlyBeforeSearch: null, mainListUpdated: '', showEmailAlertButton() {}, document: {
    getElementById: id => fields[id] || (fields[id] = { checked: true, style: {}, parentElement: { style: {} } }), querySelectorAll: () => presets } };
  vm.createContext(filters);
  vm.runInContext(shipped('toggleSearchFilters'), filters);
  filters.toggleSearchFilters(true);
  assert.equal(fields['filter-salary-only'].checked, false, 'jobs without a salary show in a search');
  assert.deepEqual(presets.map(p => p.classList.active), [false, true]);
  fields['filter-salary-only'].checked = true;
  filters.toggleSearchFilters(true); // More results arrived.
  assert.equal(fields['filter-salary-only'].checked, true, 'arriving results keep a filter chosen meanwhile');
  fields['filter-salary-only'].checked = false;
  filters.toggleSearchFilters(false);
  assert.equal(fields['filter-salary-only'].checked, true, 'the default list gets its filter back');
  assert.equal(fields['results-title'].textContent, 'Security jobs');
  // A ready-made list opens without a search, and an earlier search doesn't replace it.
  vm.runInContext(shipped('openReadyList'), context);
  let searched = '';
  context.runPreset = query => { searched = query; };
  const list = (found, status = 404) => async () => ({ ok: found, status, json: async () => ({ name: 'Software engineering', query: 'Software Engineer', last_updated: '2026-12-29T15:20:00Z', jobs: [{ id: 'ready' }] }) });
  context.fetch = list(false);
  context.openReadyList('software', 'Software Engineer'); await tick();
  assert.equal(searched, 'Software Engineer', 'without the list, search instead');
  assert.equal(context.readyList, '');
  searched = ''; context.fetch = list(false, 503);
  context.openReadyList('software', 'Software Engineer'); await tick();
  assert.equal(searched, '', 'a passing problem starts no search');
  context.fetch = list(true); displayed = null;
  context.openReadyList('software', 'Software Engineer');
  context.listRequest++; await tick(); // Something else was opened meanwhile.
  assert.equal(displayed, null);
  context.openReadyList('software', 'Software Engineer'); await tick();
  assert.deepEqual([searched, context.readyList, displayed[0].id, elements.get('results-title').textContent], ['', 'software', 'ready', 'Software engineering jobs']);
  context.fetch = reply;
  await load(ended);
  assert.equal(displayed, undefined, 'an ended search leaves the list in place');
  context.closeSearchResults();
  assert.equal(context.readyList, '');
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
    assert.equal(healthLoads, ++expectedLoads, 'a finished refresh updates the Admin panel');
  }
  context.renderSourceHealth({
    linkedin: { status: 'success', last_success: '2026-12-28T16:48:14-06:00' },
    lever: { status: 'partial', last_success: '0001-01-01T00:00:00Z', warnings: [{ code: 'board_removed', board: 'gone' }, { code: 'missing', board: '<b>lost</b>' }] },
  });
  const health = elements.get('sources-list').innerHTML;
  assert.match(health, /lever<\/strong>: <span class="source-problem">Incomplete<\/span>, no complete scan yet/);
  assert.match(health, /linkedin<\/strong>: <span class="source-ok">OK<\/span>, last complete scan .*2026/);
  assert.match(health, /no longer scanned, saved jobs kept \(1\)<\/summary>gone</);
  assert.match(health, /not found \(1\)<\/summary>&lt;b&gt;lost/);
  context.renderSourceHealth({});
  assert.match(elements.get('sources-list').innerHTML, /No scan recorded yet/);
  console.log('PASS shipped search/refresh polling: health, partial results, completion labels');
})().catch(error => { console.error(error); process.exitCode = 1; });
