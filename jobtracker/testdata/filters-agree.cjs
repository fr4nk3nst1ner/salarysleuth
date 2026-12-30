// Compare the page's filter rules with the server's, given on standard input.
const fs = require('node:fs');
const vm = require('node:vm');
const { shipped } = require('./page.cjs');
const { jobs, filters, matches, states } = JSON.parse(fs.readFileSync(0, 'utf8'));
const context = { stateNames: states };
vm.createContext(context);
for (const name of ['postedPay', 'dayOf', 'stateCode', 'inPlace', 'matchesFilters']) {
  vm.runInContext(shipped(name), context);
}
let wrong = 0;
filters.forEach((filter, f) => jobs.forEach((job, j) => {
  const page = !!context.matchesFilters(job, filter);
  if (page !== matches[f][j]) { wrong++; console.error(JSON.stringify(filter), job.job.title, 'page', page, 'server', matches[f][j]); }
}));
if (!matches.flat().includes(true) || !matches.flat().includes(false)) throw new Error('nothing compared');
process.exit(wrong ? 1 : 0);
