// How jobs compare with a profile. Expected answers were written before the code.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
const { source, shipped } = require('./page.cjs');
const context = vm.createContext({ Object, Math, String, Number, stateNames: { texas: 'TX', colorado: 'CO', 'new york': 'NY', washington: 'WA', 'district of columbia': 'DC', california: 'CA', nevada: 'NV', oregon: 'OR' } });
vm.runInContext(source.match(/^var skillAliases = .*$/m)[0], context);
for (const name of ['escapeHtml', 'postedPay', 'describedListing', 'mainListing', 'stateCode', 'placeFits', 'splitPlaces', 'plainSkill', 'readyProfile', 'fitOf', 'fitOfRole', 'renderFit']) vm.runInContext(shipped(name), context);
const job = (details = {}, tags = {}, extra = {}) => ({ job: { id: '1', location: 'Austin, TX', details, ...extra }, tags: { states: ['TX'], ...tags } });
const fit = (j, p) => context.fitOfRole([j], context.readyProfile(p));
const same = (a, b, why) => assert.equal(JSON.stringify(a), JSON.stringify(b), why);

// Skills, by any usual name.
let got = fit(job({ skills: ['Kubernetes', 'Apache Spark', 'Python', 'Go'], years: 5 }), { skills: ['k8s', 'spark', 'PYTHON'], years: 5 });
same([got.met, got.named, got.missing, got.gaps, got.good], [4, 5, ['Go'], [], true]);
assert.match(context.renderFit(got), /You match 4 of 5<\/strong> things we could compare. You have: Kubernetes, Apache Spark, Python. Missing: Go\.</);
same(fit(job({ skills: ['constructor'] }), { skills: ['python'] }).met, 0, 'no match by accident');

assert(fit(job({ years: 8 }), { years: 9 }).score > fit(job({ years: 1 }), { years: 9 }).score, 'a job far below their experience comes later');
assert(fit(job({ years: 1 }), { years: 30 }).score > fit(job({ years: 31 }), { years: 30 }).score, 'but before one that asks for more');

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
same(stops({ citizen: 'export' }, { permission: 'resident' }), [0, true]);
same(stops({ citizen: 'export' }, { permission: 'visa' }), [0, false], 'harder, but not ruled out');
same(fit(job({ citizen: 'export' }), { permission: 'visa' }).gaps, ['Would need an export authorization']);
same(stops({ visa: 'no' }, { permission: 'visa' }), [1, false]);
same(stops({ visa: 'no' }, { permission: 'citizen' }), [0, false]);
same(stops({ visa: 'yes' }, { permission: 'visa' }), [0, true]);

// Years, places and pay.
same(fit(job({ years: 8 }), { years: 5 }).gaps, ['Asks for 8+ years']);
same(fit(job({ years: 1 }), { years: 0 }).gaps, ['Asks for 1+ years'], 'no experience is an answer too');
same(fit(job(), { places: ['Colorado'] }).gaps, ['Not in your places']);
same(fit(job(), { places: ['Colorado', 'austin, tx'] }).gaps, []);
same(fit(job({}, { is_remote: true }), { places: ['Colorado'], remote: true }).gaps, []);
same(fit(job(), { remote: true }).gaps, ['Not remote']);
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

// Every name the scraper knows for a skill works here too.
const skills = fs.readFileSync('../internal/utils/skills.go', 'utf8');
let aliases = 0;
const known = skills.slice(skills.indexOf('var skillNames'), skills.indexOf('// wordSkills')).replace(/^\s*\/\/.*$/gm, '');
for (const [, names] of known.matchAll(/"([^"]+)"/g)) {
  const all = names.split('|'), shown = all[0].split('>').pop();
  for (const name of all.concat(all[0].split('>'))) if (name && !name.includes('>')) { aliases++; assert.equal(context.plainSkill(name), context.plainSkill(shown), name); }
}
const words = skills.slice(skills.indexOf('var wordSkills'), skills.indexOf('skillsByWords'));
for (const [, name, shown] of words.matchAll(/"([^"]+)": "([^"]+)"/g)) { aliases++; assert.equal(context.plainSkill(name), context.plainSkill(shown), name); }
assert(aliases > 400, String(aliases));
same(fit(job({ skills: ['C', 'C++', 'AWS'] }), { skills: ['C/C++', 'Amazon Web Services'] }).missing, []);
same(fit(job({ skills: ['JavaScript', 'C#'] }), { skills: ['Java', 'C'] }).met, 0);

// Places as people write them, and jobs that don't say where.
const places = { 'Austin, TX; Denver': ['Austin, TX', 'Denver'], 'Austin, Denver': ['Austin', 'Denver'], 'Austin, TX, Denver, CO': ['Austin, TX', 'Denver, CO'], 'Texas, Nevada': ['Texas', 'Nevada'], 'TX, CO': ['TX', 'CO'],
  'New York, NY, Boston': ['New York, NY', 'Boston'], 'Washington, DC': ['Washington, DC'], 'San Francisco, CA, USA': ['San Francisco, CA, USA'], 'Portland, Oregon': ['Portland, Oregon'], 'New York, Texas': ['New York', 'Texas'] };
for (const text in places) same(context.splitPlaces(text), places[text], text);
const at = (location, states, place, international) => context.placeFits({ job: { location, international }, tags: { states } }, place);
for (const place of ['New York City', 'NYC', 'New York, NY']) for (const location of ['New York, NY', 'NYC', 'New York City', 'New York', 'Boston; New York', 'New York, New York']) assert.equal(at(location, ['NY'], place), true, place + ' in ' + location);
assert.equal(at('Buffalo, New York', ['NY'], 'NYC'), false);
assert.equal(at('San Francisco', ['CA'], 'San Francisco, CA, USA'), true);
assert.equal(at('Milwaukee, WI', ['WI'], 'UK'), false);
assert.equal(at('London, UK', [], 'UK', true), true);
assert.equal(at('London, UK', [], 'USA', true), false);
for (const open of ['United States', 'Hybrid', 'In-Office', 'N/A', 'Remote - US', '', 'Multiple Locations']) {
  assert.equal(at(open, [], 'Austin, TX'), null, open);
  same(fit(job({}, { states: [] }, { location: open }), { places: ['Austin, TX'] }).gaps, [], open);
}

// Empty details are none: the other listing of the role speaks for it.
const copies = [job({ years: 12, clearance: 'active' }), job({})];
same([context.fitOfRole(copies, context.readyProfile({ years: 3, clearance: 'none' }))].map(f => [f.gaps, f.stops]), [[['Asks for 12+ years'], ['Needs a clearance now']]]);
// A fit in another city than the card's says so.
const cities = [job({ skills: ['Python'] }, { states: ['CO'] }, { location: 'Denver, CO' }), job({ skills: ['Python'] })];
assert.match(context.renderFit(context.fitOfRole(cities, context.readyProfile({ skills: ['python'], places: ['Texas'] }))), />In Austin, TX: <strong>/);
assert.doesNotMatch(context.renderFit(context.fitOfRole(cities, context.readyProfile({ skills: ['python'] }))), />In /);
// Good needs the skills or years someone gave to be compared, or else what they did give.
same(fit(job({ citizen: 'citizen' }), { permission: 'citizen', skills: ['python'] }).good, false);
same(fit(job({}, { pay_high: 200000 }), { places: ['Texas'], pay: 150000 }).good, true);
same(fit(job(), { pay: 150000 }).good, false);

const hostile = `"'><img src=x>`;
const drawn = context.renderFit(fit(job({ skills: [hostile], years: hostile }, {}, { location: hostile }), { skills: ['x'], years: 1 }));
assert(!drawn.includes('<img'), drawn);
assert.equal(context.renderFit(fit(job(), { years: 3 })), '', 'nothing to say');

// A strong match: three quarters of what the job names, and three skills.
const strong = (asks, skills, years) => fit(job({ skills: asks, years: 2 }), { skills, years }).good;
same(strong(['Python', 'Go', 'AWS', 'Rust'], ['Python', 'Go', 'AWS', 'SQL'], 5), true, '4 of 5');
same(strong(['Python', 'Go', 'AWS', 'Rust', 'C#'], ['Python', 'Go', 'AWS', 'SQL'], 5), false, '4 of 6');
same(strong(['Python'], ['Python', 'Go', 'AWS', 'SQL'], 5), false, 'one common skill says little');
same(strong(['Python', 'Go'], ['Python', 'Go'], 5), true, 'all they gave');
same(fit(job({ years: 2 }), { years: 5 }).good, true, 'only years given');

// Feedback is about the jobs that share the most, not those that name little.
Object.assign(context, { readFilters: () => ({}), matchesFilters: () => true, groupJobs: jobs => jobs.map(j => ({ jobs: [j] })) });
vm.runInContext(shipped('feedbackJobs'), context);
const cloudSkills = ['Python', 'Go', 'AWS', 'GCP', 'Azure', 'Kubernetes', 'Terraform', 'SAML', 'IAM', 'SIEM'];
const posting = (title, company, skills, source) => job({ skills, years: 10 }, {}, { title, company, source });
const asked = context.feedbackJobs([posting('Auditor', 'Acme', ['Terraform', 'AWS', 'Go']), posting('Red Team', 'Globex', cloudSkills.concat('Okta')), posting('Hidden', 'Initech', cloudSkills, 'linkedin')], context.readyProfile({ skills: cloudSkills, years: 13 }));
same(asked.map(j => j.title), ['Red Team', 'Auditor'], 'and none from LinkedIn');

// Whichever order the listings come in, a role fits the same.
const mixed = [job({ skills: ['Python', 'AWS', 'Go'] }, {}, { id: '1', location: 'Austin, TX' }), job({ skills: ['Java', 'Ruby', 'Perl'] }, {}, { id: '2', location: 'Austin, TX' }), { job: { id: '3', location: 'Remote' }, tags: { is_remote: true } }];
const anyOrder = context.readyProfile({ skills: ['python', 'aws', 'go'], remote: true });
const ways = [[0, 1, 2], [1, 0, 2], [2, 1, 0], [1, 2, 0]].map(way => { const f = context.fitOfRole(way.map(i => mixed[i]), anyOrder); return [f.score, f.good]; });
ways.forEach(way => same(way, ways[0], 'the order of the listings changed the match'));
