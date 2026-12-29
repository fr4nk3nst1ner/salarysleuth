// Typical pay counts each role once, in dollars, and says nothing on thin data.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { shipped } = require('./page.cjs');
const context = vm.createContext({ Object, Math, RegExp });
for (const name of ['groupJobs', 'median', 'dollarPay', 'payRows', 'shortPay']) vm.runInContext(shipped(name), context);
const job = (title, states, low, high, extra = {}) => ({ job: { id: title + states, company: 'Acme', title, salary_range: '$' + low + ' - $' + high, ...extra }, tags: { states, pay_low: low, pay_high: high } });
const jobs = [
  job('A', ['TX'], 100000, 140000), job('A', ['TX'], 100000, 140000), job('A', ['CA'], 150000, 190000),
  job('B', ['TX'], 120000, 160000), job('C', ['TX', 'CA'], 200000, 300000),
  job('D', ['TX'], 900000, 900000, { salary_range: 'CA$900,000' }), job('E', ['TX'], 900000, 900000, { salary_range: '£900,000' }),
  job('F', ['TX'], 900000, 900000, { international: true }), job('G', ['TX'], 0, 0, { salary_range: '' }),
];
const rows = context.payRows(context.groupJobs(jobs), j => j.tags.states).sort((a, b) => a.key < b.key ? -1 : 1);
assert.deepEqual(JSON.parse(JSON.stringify(rows)), [
  { key: 'CA', roles: 2, employers: 1, low: 175000, high: 245000 },
  { key: 'TX', roles: 3, employers: 1, low: 120000, high: 160000 },
]);
assert.equal(context.median([3, 1, 2]), 2);
assert.equal(context.shortPay(183250), '$183k');
assert.equal(context.payRows(context.groupJobs([job('X', ['constructor'], 1000, 2000)]), j => j.tags.states)[0].roles, 1);
