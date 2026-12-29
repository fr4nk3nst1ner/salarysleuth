// The page's own script, for tests that run single functions from it.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const order = fs.readFileSync('page.go', 'utf8').match(/pageScripts = \[\]string\{([^}]*)\}/)[1].match(/[\w-]+\.js/g);
const source = order.map(name => fs.readFileSync('page/' + name, 'utf8')).join('\n');
function shipped(name) {
  const start = ('\n' + source).indexOf('\nfunction ' + name + '(');
  assert(start >= 0, name + ' exists');
  return source.slice(start, source.indexOf('\n}', start) + 2);
}
module.exports = { source, shipped };
