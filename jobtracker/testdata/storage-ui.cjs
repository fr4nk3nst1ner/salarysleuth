// A failed save, removal or load must be shown and must not look like success
// or like an empty list. No browser or network.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('web.go', 'utf8');
function shipped(name) {
  const start = source.indexOf('\t\tfunction ' + name + '(');
  assert(start >= 0, name + ' exists');
  return source.slice(start, source.indexOf('\n\t\t}', start) + '\n\t\t}'.length);
}
const names = ['alertReply', 'alertFailed', 'showLoadFailure', 'loadSavedJobIDs', 'setSavedJobs', 'saveLabel', 'showSaveState', 'savedChanged', 'updateSavedJob', 'toggleSaveJob', 'unsaveJob', 'loadSavedJobsList', 'loadHistory', 'loadAdminHistoryData', 'clearHistory', 'loadHistoryResults', 'deleteToken', 'loadSourceHealth', 'loadAdminData'];
async function run(call, status, body) {
  const toasts = [], rendered = [], elements = {}, changes = [];
  const context = {
    fetch: async () => ({ ok: status < 400, status, json: async () => body }),
    showToast: (type, title, message) => toasts.push([type, title, message]),
    escapeHtml: text => String(text).replace(/</g, '&lt;'),
    confirm: () => true, applyFilters() {}, viewingSearchResults: false, savedJobIDs: { one: true }, savedJobs: [{ job_id: 'one' }], stageNames: { '': 'Saved' },
    document: { getElementById: id => elements[id] = elements[id] || { innerHTML: 'before', textContent: 'before', classList: { remove() {}, add() {}, contains: () => true, toggle: (name, on) => changes.push(name, on) } } },
  };
  for (const name of ['renderSavedJobsList', 'renderHistory', 'renderAdminHistory', 'renderTokens', 'renderUsers', 'renderSourceHealth']) context[name] = () => rendered.push(name);
  vm.createContext(context);
  for (const name of names) vm.runInContext(shipped(name), context);
  context.button = saved => ({ getAttribute: () => 'one', classList: { contains: () => saved, add: c => changes.push(c), remove: c => changes.push(c) } });
  call(context);
  await new Promise(resolve => setTimeout(resolve, 5));
  return { toasts, rendered, elements, changes, saved: context.savedJobIDs };
}
(async () => {
  const failure = { error: 'Your file is <damaged>' };
  for (const [label, call] of [
    ['save', c => { c.savedJobIDs = { two: true }; c.toggleSaveJob(c.button(false)); c.savedJobIDs = { one: true }; }],
    ['note', c => c.updateSavedJob({ value: 'x', dataset: { id: 'one', field: 'note' } })],
    ['remove from card', c => c.toggleSaveJob(c.button(true))],
    ['remove from list', c => c.unsaveJob('one')],
    ['load saved ids', c => c.loadSavedJobIDs()],
    ['clear history', c => c.clearHistory()],
    ['delete invitation', c => c.deleteToken('one')],
  ]) {
    const { toasts, rendered, changes, saved, elements } = await run(call, 500, failure);
    assert.deepEqual(toasts.map(t => [t[0], t[2]]), [['error', failure.error]], label);
    assert.deepEqual(rendered, [], label);
    assert.deepEqual(changes, [], label + ' leaves the button alone');
    assert.deepEqual(saved, { one: true }, label + ' keeps the saved marks');
    for (const element of Object.values(elements)) assert.equal(element.innerHTML, 'before', label + ' keeps the list');
  }
  for (const [list, call] of [
    ['saved-jobs-list', c => c.loadSavedJobsList()],
    ['history-list', c => c.loadHistory()],
    ['admin-history-list', c => c.loadAdminHistoryData()],
    ['tokens-list', c => c.loadAdminData()],
    ['sources-list', c => c.loadAdminData()],
  ]) {
    const { elements, rendered } = await run(call, 500, failure);
    assert.match(elements[list].innerHTML, /Your file is &lt;damaged>/, list + ' shows the escaped reason');
    assert.deepEqual(rendered, [], list + ' is not drawn as empty');
  }
  const results = await run(c => c.loadHistoryResults('one', 'query'), 500, failure);
  assert.deepEqual(results.toasts[1], ['error', 'Results not loaded', failure.error]);
  // One unreadable user is flagged, and the others are still listed.
  const element = {}, admin = { escapeHtml: String, renderHistoryEntry: () => 'ENTRY', document: { getElementById: () => element } };
  vm.createContext(admin);
  vm.runInContext(shipped('renderAdminHistory'), admin);
  admin.renderAdminHistory({ alice: null, bob: [{}] });
  assert.match(element.innerHTML, /alice.*left unchanged.*bob.*ENTRY/);
  // Filter history saves in the background, so a failure is shown once per visit.
  const shown = [], field = { value: '', checked: false };
  const filters = {
    isAuthenticated: true, lastSavedFilterKey: '', historyFailureShown: false, JSON, Error,
    fetch: async () => ({ ok: false, json: async () => failure }),
    showToast: (type, title) => shown.push([type, title]),
    document: { getElementById: () => field },
  };
  vm.createContext(filters);
  for (const name of ['alertReply', 'alertFailed', 'saveFilterHistory']) vm.runInContext(shipped(name), filters);
  for (const value of ['first', 'second']) {
    field.value = value;
    filters.saveFilterHistory(1);
    await new Promise(resolve => setTimeout(resolve, 5));
  }
  assert.deepEqual(shown, [['error', 'Search history not saved']]);
  const gone = await run(c => c.unsaveJob('one'), 200, { success: false, message: 'Job not found in saved list' });
  assert.equal(gone.toasts[0][0], 'error');
  const saved = await run(c => { c.savedJobIDs = {}; c.savedJobs = []; c.toggleSaveJob(c.button(false)); }, 200, { success: true });
  assert.deepEqual([saved.toasts[0][0], saved.changes, saved.elements['save-btn-one'].innerHTML], ['success', ['saved', true], '&#9733; Saved']);
})().catch(err => { console.error(err); process.exit(1); });
