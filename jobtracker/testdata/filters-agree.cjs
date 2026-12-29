// Compare the page's filter rules with the server's, given on standard input.
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('web.go', 'utf8');
const { jobs, filters, matches, states } = JSON.parse(fs.readFileSync(0, 'utf8'));
const context = { stateNames: states };
vm.createContext(context);
for (const name of ['postedPay', 'inPlace', 'matchesFilters']) {
  const start = source.indexOf('\t\tfunction ' + name + '(');
  if (start < 0) throw new Error(name + ' is missing');
  vm.runInContext(source.slice(start, source.indexOf('\n\t\t}', start) + 4), context);
}
let wrong = 0;
filters.forEach((filter, f) => jobs.forEach((job, j) => {
  const page = !!context.matchesFilters(job, filter);
  if (page !== matches[f][j]) { wrong++; console.error(JSON.stringify(filter), job.job.title, 'page', page, 'server', matches[f][j]); }
}));
if (!matches.flat().includes(true) || !matches.flat().includes(false)) throw new Error('nothing compared');
process.exit(wrong ? 1 : 0);
