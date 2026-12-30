// How jobs compare with a profile. Expected answers were written before the code.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { source, shipped } = require('./page.cjs');
const context = vm.createContext({ Object, Math, String, Number, stateNames: { texas: 'TX', colorado: 'CO' } });
vm.runInContext(source.match(/^var skillNicknames = .*$/m)[0], context);
for (const name of ['escapeHtml', 'inPlace', 'plainSkill', 'readyProfile', 'fitOf', 'fitOfRole', 'renderFit']) vm.runInContext(shipped(name), context);
const job = (details = {}, tags = {}, extra = {}) => ({ job: { id: '1', location: 'Austin, TX', details, ...extra }, tags: { states: ['TX'], ...tags } });
const fit = (j, p) => context.fitOfRole([j], context.readyProfile(p));
const same = (a, b, why) => assert.equal(JSON.stringify(a), JSON.stringify(b), why);

// Skills, by any usual name.
let got = fit(job({ skills: ['Kubernetes', 'Apache Spark', 'Python', 'Go'], years: 5 }), { skills: ['k8s', 'spark', 'PYTHON'], years: 5 });
same([got.met, got.named, got.missing, got.gaps, got.good], [4, 5, ['Go'], [], true]);
assert.match(context.renderFit(got), /You match 4 of 5<\/strong> things it names. Missing: Go\.</);
same(fit(job({ skills: ['constructor'] }), { skills: ['python'] }).met, 0, 'no match by accident');

// Things that rule someone out, and things that don't.
const stops = (details, p) => { const f = fit(job(details), p); return [f.stops.length, f.good]; };
same(stops({ clearance: 'active' }, { clearance: 'none' }), [1, false]);
same(stops({ clearance: 'active' }, { clearance: 'active' }), [0, true]);
same(stops({ clearance: 'active' }, { years: 3 }), [0, false], 'an open question is not held against anyone');
same(stops({ clearance: 'obtain' }, { permission: 'resident' }), [1, false]);
same(stops({ clearance: 'obtain' }, { permission: 'citizen', clearance: 'none' }), [0, true]);
same(stops({ clearance: 'helpful' }, { clearance: 'none' }), [0, false]);
same(stops({ citizen: 'citizen' }, { permission: 'resident' }), [1, false]);
same(stops({ citizen: 'person' }, { permission: 'resident' }), [0, true]);
same(stops({ citizen: 'person' }, { permission: 'visa' }), [1, false]);
same(stops({ visa: 'no' }, { permission: 'visa' }), [1, false]);
same(stops({ visa: 'no' }, { permission: 'citizen' }), [0, false]);
same(stops({ visa: 'yes' }, { permission: 'visa' }), [0, true]);

// Years, places and pay.
same(fit(job({ years: 8 }), { years: 5 }).gaps, ['Asks for 8+ years']);
same(fit(job({ years: 1 }), { years: 0 }).gaps, ['Asks for 1+ years'], 'no experience is an answer too');
same(fit(job(), { places: ['Colorado'] }).gaps, ['Not in your places']);
same(fit(job(), { places: ['Colorado', 'austin, tx'] }).gaps, []);
same(fit(job({}, { is_remote: true }), { places: ['Colorado'], remote: true }).gaps, []);
same(fit(job(), { remote: true }).gaps, ['Not in your places']);
same(fit(job({}, { pay_high: 140000 }), { pay: 150000 }).gaps, ['Pays less than you want']);
same(fit(job({}, { pay_high: 150000 }), { pay: 150000 }).gaps, []);
same(fit(job(), { pay: 150000 }).gaps, [], 'unposted pay is unknown');

// Order: best first. The same listing in a better place counts for its role.
const p = { skills: ['python', 'aws', 'linux', 'go', 'sql', 'bash', 'git'], years: 6, clearance: 'none', permission: 'citizen', places: ['Texas'], pay: 150000 };
const order = [
  job({ skills: ['Python', 'AWS', 'Linux', 'Go', 'SQL', 'Bash', 'Git'], years: 5 }, { pay_high: 200000 }),
  job({ skills: ['Python', 'AWS', 'Linux', 'Rust'], years: 5 }, { pay_high: 200000 }),
  job({ skills: ['Python'], years: 5 }, { pay_high: 120000 }),
  job({ skills: ['Python', 'AWS', 'Linux', 'Go', 'SQL', 'Bash', 'Git'], years: 12 }, { pay_high: 200000, states: ['CO'] }, { location: 'Denver, CO' }),
  job({ skills: ['Python', 'AWS', 'Linux', 'Go', 'SQL', 'Bash', 'Git'], clearance: 'active' }, { pay_high: 200000 }),
].map(j => fit(j, p).score);
same(order, [...order].sort((a, b) => b - a));
same(new Set(order).size, order.length);
const two = context.fitOfRole([job({ years: 3 }, { states: ['CO'] }, { location: 'Denver, CO' }), { job: { id: '2', location: 'Austin, TX' }, tags: { states: ['TX'] } }], context.readyProfile(p));
same([two.gaps, two.named], [[], 1], 'the better place, with the description of the other listing');

const hostile = `"'><img src=x>`;
const drawn = context.renderFit(fit(job({ skills: [hostile], years: hostile }), { skills: ['x'], years: 1 }));
assert(!drawn.includes('<img'), drawn);
assert.equal(context.renderFit(fit(job(), { years: 3 })), '', 'nothing to say');
