// Compare the page's typical pay with the server's, given on standard input.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { shipped } = require('./page.cjs');
const { jobs, rows } = JSON.parse(fs.readFileSync(0, 'utf8'));
const context = vm.createContext({ Object, Math, RegExp });
for (const name of ['groupJobs', 'median', 'dollarPay', 'payRows']) vm.runInContext(shipped(name), context);
const page = {};
for (const row of context.payRows(context.groupJobs(jobs), j => ['all'].concat(j.tags.states || []))) {
  page[row.key] = { low: Math.round(row.low), high: Math.round(row.high), roles: row.roles, employers: row.employers };
}
assert.ok(Object.keys(page).length > 2);
assert.deepEqual(page, rows);
