// What to change in a resume for a group of jobs. Expected answers were worked out by hand.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { source, shipped } = require('./page.cjs');
const nodes = {};
const node = id => nodes[id] = nodes[id] || { value: '', innerHTML: '', dataset: {}, hidden: id === 'profile-panel', classList: { add: () => { nodes[id].hidden = true; }, toggle: (name, on) => { nodes[id].hidden = on; }, contains: () => nodes[id].hidden } };
const context = vm.createContext({ document: { getElementById: node }, resumeMentions: null, tailorShown: null, tailorDrawn: '', profile: null, listsReady: () => true });
vm.runInContext(source.match(/^var skillAliases = .*$/m)[0], context);
vm.runInContext(source.match(/^var certificates = .*$/m)[0], context);
for (const name of ['escapeHtml', 'plainSkill', 'readyProfile', 'percent', 'readMentions', 'tailorGroups', 'tailoring', 'tailorParts', 'renderTailoring', 'showTailoring', 'tailorText']) vm.runInContext(shipped(name), context);
const same = (a, b, why) => assert.equal(JSON.stringify(a), JSON.stringify(b), why);
const names = list => list.map(item => item.name);

// 20 jobs: Python in all, Kubernetes in 10, Go in 6, Java in 4, Rust in 1, and one job naming Python twice.
const jobs = Array.from({ length: 20 }, (_, i) => ({ good: i < 5, kinds: [i < 12 ? 'red' : 'blue'], skills: ['Python'].concat(i < 10 ? 'Kubernetes' : [], i < 6 ? 'Go' : [], i < 4 ? 'Java' : [], i < 1 ? ['Rust', 'python'] : []) }));
const mention = (name, more) => Object.assign({ name, written: [name], at: 0.1, used: true, line: 'Did ' + name }, more);
const mentions = [mention('Kubernetes', { written: ['k8s'], at: 0.8 }), mention('Python'), mention('Go', { used: false, line: '' }), mention('Cobol'), mention('Rust')];
const p = context.readyProfile({ skills: ['python', 'golang', 'java'] });
const advice = context.tailoring(jobs, mentions, p);
same(advice.lead.map(m => [m.name, m.count]), [['Python', 20], ['Kubernetes', 10]], 'by demand, each job counted once');
same(names(advice.listed), ['Go']);
same(names(advice.words), ['Kubernetes']);
same(advice.mine, [{ name: 'java', count: 4 }], 'in the details by any name, and not in the resume');
same(names(advice.missing), [], 'Rust is asked for by one job in twenty');
same(names(advice.quiet), ['Cobol']);
same(names(context.tailoring(jobs, [], context.readyProfile({ skills: ['Java'] })).missing), ['Python', 'Kubernetes', 'Go']);
same(context.tailoring(jobs.slice(0, 19), mentions, p).quiet, [], 'too few jobs to call a skill unwanted');
same(names(context.tailoring(jobs, mentions.map(m => Object.assign({}, m, { used: null })), p).listed), [], 'nothing about use when the jobs were not found');
for (const [name, written, other] of [['LLMs', 'LLM', false], ['REST APIs', 'rest api', false], ['CI/CD', 'CI-CD', false], ['Go', 'golang', false], ['Linux', 'Ubuntu', true], ['JavaScript', 'JS', true], ['PostgreSQL', 'Postgres', false], ['C#', 'C Sharp', true]]) {
	same(names(context.tailoring([0, 1].map(() => ({ kinds: [], skills: [name] })), [mention(name, { written: [written] })], null).words), other ? [name] : [], written);
}
same(names(context.tailoring(jobs, [mention('Kubernetes', { written: ['k8s', 'Kubernetes'] })], p).words), [], 'written both ways');

const held = context.tailoring([0, 1].map(() => ({ kinds: [], skills: ['OSCP'] })), [mention('OSCP', { used: false, line: '' })], null);
same([names(held.lead), names(held.listed)], [['OSCP'], []], 'a certificate is not used in a job');
assert.match(context.tailorParts(held)[0].points[0].note, /^A certificate/);
const nurse = context.tailoring([0, 1].map(() => ({ kinds: [], skills: ['RN license', 'BLS', 'Wound care'] })), [mention('RN license', { written: ['RN'] }), mention('BLS', { used: false, line: '' }), mention('Wound care', { used: false, line: '' })], null);
same([names(nurse.lead), names(nurse.listed), names(nurse.words)], [['RN license', 'BLS'], ['Wound care'], []], 'a license is held too, and "RN" is its usual name');

const maybe = context.tailoring(jobs, [mention('Java', { used: null, unsure: true })], context.readyProfile({ skills: ['Java'] }));
same([names(maybe.lead), names(maybe.mine), names(maybe.missing)], [[], [], ['Python', 'Kubernetes', 'Go']], 'a word that may be Java: neither there nor missing');

// Any kind of job, and only groups large enough to say something.
const kind = { name: key => key.toUpperCase() };
same(context.tailorGroups(jobs, kind).map(g => [g.id, g.name, g.jobs.length]), [['good', 'your strong matches', 5], ['all', 'every job in this list', 20], ['=red', 'RED', 12], ['=blue', 'BLUE', 8]]);
same(context.tailorGroups(jobs.slice(0, 4), kind), []);
same(context.tailorGroups(jobs.slice(5, 12), kind).map(g => g.id), ['all'], 'no second name for the same jobs');
same(context.tailorGroups(jobs.map(job => Object.assign({}, job, { kinds: ['__proto__'] })).concat({ kinds: [], skills: ['Go'] }), { name: String }).pop().id, '=__proto__');

// A line that shows two skills is quoted once.
const parts = context.tailorParts(context.tailoring(jobs, [mention('Python', { line: 'Both' }), mention('Kubernetes', { line: 'Both', at: 0.9 })], p));
same(parts[0].points, [{ name: 'Python', share: '100% ask for it', quote: 'Both', note: '' }, { name: 'Kubernetes', share: '50% ask for it', note: 'In the same line as Python. First named in the lower half of your resume.' }]);

// On the page, and as text to copy.
context.shownProfile = () => p;
context.insightsFor = () => ({ wants: jobs });
context.insightKind = () => kind;
context.showTailoring();
assert(nodes.tailor.hidden, 'not while the panel is closed');
nodes['profile-panel'].hidden = false;
context.showTailoring();
assert.match(nodes['tailor-advice'].innerHTML, /Choose your resume above/);
assert(nodes['tailor-choice'].hidden && nodes['tailor-copy'].hidden);
context.resumeMentions = context.readMentions(mentions);
context.showTailoring();
same([nodes.tailor.hidden, nodes['tailor-choice'].hidden, nodes['tailor-copy'].hidden, nodes['tailor-for'].value], [false, false, false, 'good']);
nodes['tailor-for'].value = '=blue';
context.showTailoring();
same([nodes['tailor-for'].value, context.tailorShown.name], ['=blue', 'BLUE'], 'keeps the choice');
assert.match(context.tailorText(context.tailorShown), /^Resume changes for BLUE\n\nPut these first\n.*\n\[ \] Python \(100% ask for it\)\n    "Did Python"\n/);
context.insightsFor = () => ({ wants: jobs.slice(0, 3) });
context.showTailoring();
assert.match(nodes['tailor-advice'].innerHTML, /Too few jobs/);
assert(nodes['tailor-copy'].hidden);

// Names from jobs, and everything from the resume, are shown as text.
const nasty = '<img src=x onerror=alert(1)>"';
context.insightsFor = () => ({ wants: jobs.map(job => ({ good: false, kinds: [nasty], skills: [nasty, nasty + 2, nasty + 3] })).concat(jobs) });
context.insightKind = () => ({ name: key => key });
context.resumeMentions = context.readMentions([mention(nasty, { written: [nasty], line: nasty }), mention(nasty + 2, { used: false }), mention(nasty + 4), null, 'x', { name: 1 }]);
nodes['tailor-for'].value = 'all';
same(context.resumeMentions.length, 3);
same(context.readMentions('x'), null);
context.showTailoring();
for (const html of [nodes['tailor-for'].innerHTML, nodes['tailor-advice'].innerHTML]) assert(html.includes('&lt;img') && !html.includes('<img'), html);

// Another person, a deleted profile or logging out leaves nothing of a resume.
for (const name of ['loadProfile', 'deleteProfile', 'logout', 'readResume']) assert(shipped(name).includes("keepResumeText('')"), name);
Object.assign(context, { resumeText: 'x', feedbackOn: false, feedbackAsked: 0 });
vm.runInContext(shipped('keepResumeText'), context);
context.keepResumeText('x');
assert(context.resumeMentions, 'deleting only the feedback keeps it');
context.keepResumeText('');
assert(context.resumeMentions === null && context.tailorShown === null && /Choose your resume above/.test(nodes['tailor-advice'].innerHTML));
