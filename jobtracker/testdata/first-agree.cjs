// The roles the server puts in the page are the ones the page shows first, and
// the whole list then replaces them without a redraw. Jobs come on standard input.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { source, shipped } = require('./page.cjs');
const { jobs, first } = JSON.parse(fs.readFileSync(0, 'utf8'));
const elements = {}, timers = [];
let resets = 0, depth = 0;
const container = {
  children: [], get lastElementChild() { return this.children.at(-1) ?? null; },
  set innerHTML(html) { resets++; this.children = []; this.insertAdjacentHTML('', html); },
  insertAdjacentHTML(_, html) { for (const id of html.match(/<[^>]+>/g) || []) this.children.push({ id }); },
};
const context = vm.createContext({
  document: { getElementById: id => id === 'jobs-container' ? container : elements[id] ||= { value: '', checked: false, insertAdjacentHTML() {} } },
  setTimeout: run => timers.push(run), viewingSearchResults: false, listReady: false, listFailed: false, profile: null, currentSearchQuery: '',
  firstList: first, allJobs: first.jobs, filterLink: () => '', renderJobCard: group => '<' + group.jobs.map(j => j.job.id).join() + '>',
  firstCards: Number(source.match(/firstCards = (\d+)/)[1]), moreCards: Number(source.match(/moreCards = (\d+)/)[1]), lastCard: null, firstDrawn: '', drawing: 0,
  intoList: () => depth, listSkills() {}, updateFilterCount() {}, showNewCount() {}, rememberFilters() {}, renderPay() {}, showResumeStrip() {}, showInsights() {}, recordMatches() {},
});
for (const name of ['applyFilters', 'showFirstJobs', 'readFilters', 'matchesFilters', 'postedPay', 'groupJobs', 'dayOf', 'renderJobs']) vm.runInContext(shipped(name), context);
elements['filter-sort'] = { value: 'salary_high' };
const cards = () => container.children.map(card => card.id);
const drawRest = () => { while (timers.length) timers.shift()(); };
const counts = () => [elements['stat-showing'].textContent, elements['stat-total'].textContent];

context.applyFilters();
const before = cards(), said = counts(), opened = container.children[0];
assert.equal(before.length, context.firstCards);
context.allJobs = jobs;
context.listReady = true;
context.applyFilters();
assert.deepEqual(cards(), before, 'the same roles, in the same order, with the same listings');
assert.deepEqual(counts(), said, 'the same counts');
assert.equal(container.children[0], opened, 'cards already shown are kept');
drawRest();
assert.equal(cards().length, said[0], 'every role is drawn in the end');
assert.equal(new Set(cards()).size, said[0], 'once');
assert.equal(resets, 1);

// A redraw keeps the length of the page for someone further down.
depth = 5000;
elements['filter-sort'].value = 'newest';
context.applyFilters();
assert.equal(cards().length, said[0]);
drawRest();
assert.equal(new Set(cards()).size, said[0]);
depth = 0;
elements['filter-sort'].value = 'salary_high';

// A new filter stops the drawing of the old list.
context.applyFilters();
elements['search-input'] = { value: 'role 1' };
context.applyFilters();
drawRest();
const matching = new Set(jobs.filter(j => !j.job.international && !j.tags.is_excluded && j.job.title.toLowerCase().includes('role 1')).map(j => j.job.title.toLowerCase().replace('!', '')));
assert.equal(cards().length, matching.size);
// Even when both lists start with the same cards.
const shownFirst = new Set(before.flatMap(card => card.slice(1, -1).split(',')));
const hidden = jobs.find(j => !shownFirst.has(j.job.id) && !j.job.international && !j.tags.is_excluded);
elements['search-input'].value = '';
context.applyFilters();
hidden.tags.is_excluded = true;
context.applyFilters();
drawRest();
assert(!cards().some(card => card.slice(1, -1).split(',').includes(hidden.job.id)), 'an older list was drawn');
hidden.tags.is_excluded = false;
// So does anything else that takes the list's place.
elements['search-input'].value = '';
context.applyFilters();
container.innerHTML = '<cleared>';
drawRest();
assert.deepEqual(cards(), ['<cleared>']);
context.applyFilters(true);
assert.equal(cards().length, said[0], 'all at once when asked');
// With a filter chosen, nothing is shown from part of the list.
context.listReady = false;
context.filterLink = () => 'q=x';
context.applyFilters();
assert.equal(elements['stat-showing'].textContent, '\u2026');
