// What changed in someone's strong matches. Expected answers were worked out by hand.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { shipped } = require('./page.cjs');
const context = vm.createContext({ Date });
for (const name of ['escapeHtml', 'postedPay', 'mainListing', 'plural', 'roleName', 'matchVisit', 'goneMatches', 'localDay', 'dayText', 'renderMatchDays', 'renderChanges']) vm.runInContext(shipped(name), context);
const same = (a, b, why) => assert.equal(JSON.stringify(a), JSON.stringify(b), why);
const role = (key, title) => ({ key, jobs: [{ job: { title: title || key, company: 'Acme' }, tags: {} }] });

// Visits.
const all = [role('a'), role('b'), role('c'), role('d')], keys = list => list.map(r => r[0]);
let kept = context.matchVisit(null, 'ann', [role('a'), role('b')], all, 100);
same(kept.before, null, 'nothing to compare with on a first visit');
kept = context.matchVisit(kept, 'ann', [role('a'), role('c')], all, 100);
same([kept.before, keys(kept.now)], [null, ['a', 'c']], 'the same visit, and b no longer matches');
kept = context.matchVisit(kept, 'ann', [role('c')], all.slice(1), 100);
same([kept.before, keys(kept.now)], [null, ['c', 'a']], 'a left while nobody was looking');
kept = context.matchVisit(kept, 'ann', [role('d')], all.slice(1), 200);
same([keys(kept.before), keys(kept.now)], [['c', 'a'], ['d']]);
same(context.goneMatches(kept.before, all.slice(1)), ['a at Acme'], 'c is still listed, so it is not gone');
kept = context.matchVisit(kept, 'ann', [role('d')], all.slice(1), 200);
same(keys(kept.before), ['c', 'a'], 'a reload in the same visit still tells of it');
same(context.matchVisit(kept, 'bob', [role('b')], all, 300).before, null, 'nothing from another account');
for (const bad of [{}, { who: 'ann', now: 5 }, 'x', 7]) same(context.matchVisit(bad, 'ann', [], all, 1).before, null);
same(context.goneMatches([null, 3, ['q', 5]], []), ['5']);

// The chart.
const day = (d, strong, extra) => ({ day: '2027-01-' + d, strong, compared: 100, rule: 2, ...extra });
same(context.renderMatchDays([]), '');
assert.match(context.renderMatchDays([day('01', 5)]), /starts with the second day/);
const chart = context.renderMatchDays([day('01', 10), day('03', 20), day('05', 15, { changed: true })]);
assert.match(chart, /d="M0\.00 [\d.]+ L50\.00 [\d.]+ M100\.00 [\d.]+"/, 'by date, and broken where the details changed');
assert.match(chart, /from 10 on Jan 1 to 15 on Jan 5/);
assert.match(chart, /hollow dot/);
assert(!/NaN|Infinity/.test(chart + context.renderMatchDays([day('01', 0), day('02', 0)])), 'a flat line is fine');

const small = context.renderMatchDays([day('01', 100), day('02', 101)]), heights = small.match(/top:([\d.]+)%/g).map(h => parseFloat(h.slice(4)));
assert(Math.abs(heights[0] - heights[1]) < 6, 'one more in a hundred looks like little: ' + heights);
assert(!/top:-/.test(small + chart));

const nasty = '<img src=x onerror=alert(1)>';
const shown = context.renderChanges({ fresh: [role('n', nasty)], gone: [nasty] }, [day('01', 1), { day: nasty, strong: nasty, compared: nasty }], true);
assert(!shown.includes('<img') && shown.includes('1 new strong match<'), shown);
same(context.renderChanges({ fresh: [], gone: [] }, [], false), '', 'nothing to say on a first visit');
same(context.localDay(new Date(2027, 0, 5, 23, 59).getTime()), '2027-01-05');
