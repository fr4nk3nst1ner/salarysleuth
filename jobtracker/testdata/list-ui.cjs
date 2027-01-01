// Run the page's own list functions: one card per role, places, visits, links.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { source, shipped } = require('./page.cjs');
const elements = {};
const field = (type, value = '') => ({ type, value, checked: false, style: {}, classList: { add() {} }, tagName: type === 'select' ? 'SELECT' : 'INPUT', selectedIndex: 0 });
const store = new Map();
const counted = [];
const context = {
  countUse: (what, from) => counted.push([what, from]), cameFrom: () => 'www.google.com', lastActive: undefined,
  document: { getElementById: id => elements[id] ||= field('text') },
  localStorage: { getItem: k => store.get(k) ?? null, setItem: (k, v) => store.set(k, v) },
  location: { hash: '', pathname: '/', search: '' },
  history: { replaceState(_, __, url) { context.location.hash = url.includes('#') ? url.slice(url.indexOf('#')) : ''; } },
  URLSearchParams, URL, console, viewingSearchResults: false, currentSearchQuery: '', linkedSearch: '', readyList: '',
  stateNames: { texas: 'TX', washington: 'WA', 'district of columbia': 'DC', 'new york': 'NY' }, seenBefore: 0,
};
vm.createContext(context);
const fields = source.slice(source.indexOf('var linkFields = {'));
vm.runInContext(fields.slice(0, fields.indexOf('};') + 2), context);
for (const name of ['escapeHtml', 'safeJobURL', 'jobLinkAttributes', 'postedPay', 'groupJobs', 'dayOf', 'timeAgo', 'mainListing', 'renderPlaces', 'stateCode', 'inPlace', 'startVisit', 'isNewGroup', 'filterLink', 'rememberFilters', 'openLink']) vm.runInContext(shipped(name), context);

const job = (id, title, location, extra = {}, tags = {}) => ({ job: { id, company: 'Acme, Inc.', title, location, source: 'linkedin', url: 'https://example.com/' + id, first_seen: '2026-12-01T00:00:00Z', ...extra }, tags });

// One card per role.
const same = (actual, expected, why) => assert.equal(JSON.stringify(actual), JSON.stringify(expected), why);
let groups = context.groupJobs([
  job('1', 'Red Team - Senior', 'Austin, TX', { first_seen: '2026-12-20T00:00:00Z' }),
  job('2', 'Other', 'Austin, TX'),
  job('3', 'red  team senior', 'Reno, NV', { source: 'greenhouse', salary_range: '$1' }),
  job('4', 'Red Team - Senior', '<b>Rome</b>', { salary_range: '$2' }),
]);
same(groups.map(g => g.jobs.map(j => j.job.id).join()), ['1,3,4', '2']);
assert.equal(groups[0].firstSeen, Date.parse('2026-12-01T00:00:00Z'), 'a role is as old as its oldest listing');
const today = context.dayOf(Date.now());
assert.deepEqual([0, 1, 13, 14, 59, 60, 365, 729, 730].map(days => context.timeAgo(today - days * 86400000)),
  ['today', 'yesterday', '13 days ago', '2 weeks ago', '8 weeks ago', '2 months ago', '12 months ago', '24 months ago', '2 years ago']);
assert.equal(context.timeAgo(today + 86400000), 'today', 'a source can be a day ahead');
const dated = context.groupJobs([job('p1', 'Dated', 'A', { posted: '2026-03-05' }), job('p2', 'Dated', 'B', { posted: '2026-02-01' }), job('p3', 'Dated', 'C')]);
assert.equal(dated[0].posted, Date.parse('2026-02-01'), 'posted when its oldest listing was');
assert.equal(context.groupJobs([job('p4', 'Undated', 'A', { posted: 'soon' })])[0].posted, 0);
assert.equal(context.mainListing(groups[0].jobs).job.id, '3', 'pay and the company page come first');
const places = context.renderPlaces(groups[0].jobs);
assert.match(places, /3 listings, pay varies/);
assert.match(places, /&lt;b&gt;Rome/);
assert.equal(context.renderPlaces(groups[1].jobs), '');
assert.equal(context.groupJobs([job('a', 'C Developer', ''), job('b', 'C++ Developer', ''), job('c', 'C# Developer', '')]).length, 3, 'C, C++ and C# differ');
assert.equal(context.groupJobs([job('a', '研究員', ''), job('b', '警備員', '')]).length, 2, 'other alphabets count');
assert.equal(context.groupJobs([job('a', 'constructor', '', { company: '' })]).length, 1);

// Places.
const at = (location, states, place) => context.inPlace(job('x', 'T', location, {}, { states }), place);
assert(at('Austin, Texas, United States', ['TX'], 'texas'));
assert(at('Austin, Texas, United States', ['TX'], ' Austin,  TX '));
assert(at('Austin, Texas, United States', ['TX'], 'tx'));
assert(at('Austin, TX', ['TX'], 'aust'));
assert(at('Washington, D.C.', ['DC'], 'Washington, DC'));
assert(!at('Washington, DC', ['DC'], 'Washington'), 'Washington is the state');
assert(!at('Reno, NV', ['NV'], 'Texas'));
assert(!at('Portland, ME', ['ME'], 'Portland, OR'));
assert(at('Anywhere', undefined, '  '));

// Visits.
const day = 86400000, seen = Date.parse('2026-12-01T00:00:00Z'), now = seen + 5 * day;
assert.equal(context.startVisit([job('1', 'T', '')], now), 0, 'nothing is new on a first visit');
const later = [job('1', 'T', ''), job('2', 'U', '', { first_seen: new Date(seen + 6 * day).toISOString() })];
assert.equal(context.startVisit(later, now + 60000), 0, 'a reload is the same visit');
assert.equal(context.startVisit(later, now + 2 * day, true), 0, 'a page reloading itself is not a visit');
assert.equal(context.startVisit(later, now + 2 * day), seen + 6 * day, 'jobs already loaded are not new');
assert.equal(context.visitBegan, now + 2 * day, 'a visit is known by its start');
same(counted, [['visits', 'www.google.com'], ['visits', 'www.google.com']], 'each visit is counted once');
context.seenBefore = seen + 6 * day;
const newest = later.concat(job('3', 'V', '', { first_seen: new Date(seen + 7 * day).toISOString() }));
same(context.groupJobs(newest).map(context.isNewGroup), [false, false, true]);
store.set('visit', '{broken');
assert.equal(context.startVisit(later, now), 0);

// Links.
Object.values(context.linkFields).forEach(id => { elements[id] = field(/remote|salary|excluded|international/.test(id) ? 'checkbox' : /place|words|search/.test(id) ? 'text' : 'select'); });
elements['filter-sort'].value = 'salary_high';
context.rememberFilters();
assert.equal(context.location.hash, '', 'the default list has a plain address');
elements['filter-place'].value = 'Austin, TX'; elements['filter-min-pay'].value = '180000'; elements['filter-remote'].checked = true; elements['search-input'].value = 'a&b=c#d';
context.viewingSearchResults = true; context.currentSearchQuery = 'Nurse';
context.rememberFilters();
const link = context.location.hash;
context.readyList = 'software';
context.rememberFilters();
assert.match(context.location.hash, /list=software/);
assert.doesNotMatch(context.location.hash, /job=/);
context.readyList = ''; context.location.hash = link;
context.viewingSearchResults = false;
Object.values(elements).forEach(e => { e.value = ''; e.checked = false; });
context.openLink();
assert.equal(elements['filter-place'].value, 'Austin, TX');
assert.equal(elements['filter-min-pay'].value, '180000');
assert.equal(elements['filter-remote'].checked, true);
assert.equal(elements['filter-sort'].value, 'salary_high');
assert.equal(elements['search-input'].value, 'a&b=c#d');
assert.equal(elements['custom-search-input'].value, 'Nurse');
assert.match(elements['search-status-msg'].textContent, /Press Search/);
context.rememberFilters();
assert.equal(context.location.hash, link, 'opening a link keeps it');
