// What someone's details say about a list. Expected answers were worked out by hand.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { source, shipped } = require('./page.cjs');
const context = vm.createContext({ stateNames: {}, minPayRoles: 5, minPayCompanies: 3 });
vm.runInContext(source.match(/^var skillAliases = .*$/m)[0], context);
for (const name of ['escapeHtml', 'postedPay', 'describedListing', 'mainListing', 'stateCode', 'placeFits', 'plainSkill', 'readyProfile', 'fitOf', 'fitOfRole', 'groupJobs', 'median', 'dollarPay', 'payRows', 'shortPay', 'typicalPay', 'resumeInsights', 'payText', 'percent', 'plural', 'insightRow', 'renderInsights']) vm.runInContext(shipped(name), context);
const same = (a, b, why) => assert.equal(JSON.stringify(a), JSON.stringify(b), why);
let id = 0;
const job = (company, title, details, kind, pay) => ({ job: { id: String(++id), company, title, location: 'Austin, TX', details, source: 'greenhouse', salary_range: pay ? '$' + pay + 'k' : '' }, tags: { states: ['TX'], categories: [kind], pay_low: pay ? pay * 1000 : 0, pay_high: pay ? pay * 1000 + 50000 : 0 } });
const p = context.readyProfile({ skills: ['Python', 'k8s', 'Cobol', 'python'], years: 5 });
const jobs = [
	job('A', 'One', { skills: ['Python', 'Kubernetes', 'COBOL'], years: 3 }, 'red', 100), // strong: 4 of 4
	job('A', 'One', { skills: ['Python', 'Kubernetes', 'COBOL'], years: 3 }, 'red', 100), // the same role in another place
	job('B', 'Two', { skills: ['Python', 'Kubernetes', 'COBOL', 'Go'], years: 5 }, 'red', 120), // strong: 4 of 5
	job('C', 'Three', { skills: ['Python', 'Kubernetes', 'Go', 'Rust'], years: 2 }, 'blue', 200), // 3 of 5, and Go or Rust makes it 4
	job('D', 'Four', { skills: ['Python', 'Kubernetes', 'Go'], years: 9 }, 'blue', 210), // asks for more years, so a skill isn't enough
	job('E', 'Five', { skills: ['Go', 'Rust', 'Java', 'C#'] }, 'blue'), // 0 of 4, and one more isn't enough
	job('F', 'Six', {}, 'blue', 90), // says nothing
];
const found = context.resumeInsights(jobs, p, j => j.tags.categories);
same([found.roles, found.compared, found.good], [6, 5, 2]);
same([found.years, found.yearsMet], [4, 3]);
same([found.naming, found.skillsAsked, found.skillsHad], [5, 18, 10]);
same(found.yours.map(s => [s.name, s.count]), [['Python', 4], ['k8s', 4], ['Cobol', 2]], 'by any usual name, once each');
same(found.gaps.map(g => [g.name, g.opens, g.asked]), [['Go', 1, 4], ['Rust', 1, 2]]);
same(found.kinds.map(k => [k.key, k.good, k.all]), [['red', 2, 2]]);
same(found.companies, [{ key: 'A', good: 1 }, { key: 'B', good: 1 }]);
same([found.pay, found.usualPay], [null, { low: 120000, high: 170000 }], 'two jobs are too few to call typical');

// What it says it would open is what adding the skill does.
for (const gap of found.gaps) {
	const then = context.resumeInsights(jobs, context.readyProfile({ skills: ['Python', 'k8s', 'Cobol', gap.name], years: 5 }), j => j.tags.categories);
	assert.equal(then.good, found.good + gap.opens, gap.name);
}

// The same for people with few skills, where one more raises what a match takes, and
// for roles whose listings ask for different things.
const kinds = () => [];
const plain = (...skills) => job('P' + id, 'T' + id, { skills });
const mixed = [plain('Python'), plain('Python'), plain('Python'), plain('Python', 'AWS'), plain('Python', 'Go', 'SQL', 'AWS'),
	job('M', 'Lead', { skills: ['Python', 'Go', 'SQL', 'AWS', 'Rust'] }, 'red'), job('M', 'Lead', { skills: ['Python', 'Go', 'SQL', 'Git', 'Java'], years: 3 }, 'red')];
for (const skills of [['Python'], ['Python', 'AWS'], ['Python', 'Go'], ['Python', 'Go', 'SQL']]) {
	const now = context.resumeInsights(mixed, context.readyProfile({ skills, years: 5 }), kinds), shown = {};
	for (const gap of now.gaps) shown[gap.name] = gap.opens;
	for (const name of ['Python', 'AWS', 'Go', 'SQL', 'Rust', 'Git', 'Java'].filter(name => !skills.includes(name))) {
		const gain = context.resumeInsights(mixed, context.readyProfile({ skills: skills.concat(name), years: 5 }), kinds).good - now.good;
		assert.equal(shown[name] || 0, Math.max(0, gain), skills + ' and ' + name);
	}
}
same(context.resumeInsights(mixed, context.readyProfile({ skills: ['Python', 'Go', 'SQL'], years: 5 }), kinds).gaps.map(g => g.name).sort(), ['Git', 'Java'], 'from any listing; the role is judged by its best one, which AWS is not in');
same(context.resumeInsights(mixed, context.readyProfile({ years: 5 }), kinds).gaps, [], 'nothing to say without skills');

// Names from jobs and resumes are shown as text.
const nasty = '<img src=x onerror=alert(1)>"\'';
const shown = context.renderInsights(context.resumeInsights([
	job(nasty, 'X', { skills: ['Python', 'Go', 'Java', nasty + 'mine'] }, nasty), job('G', 'Y', { skills: ['Python', 'Go', 'Java'] }, 'red'), job('H', 'Z', { skills: ['Python', 'Go', nasty], years: 1 }, 'red'),
], context.readyProfile({ skills: ['Python', 'Go', 'Java', nasty + 'mine'], years: 5 }), j => j.tags.categories), { label: 'specialty', name: key => key }, nasty);
for (const action of ['have-skill', 'fit-skill', 'fit-kind', 'fit-company']) assert(shown.includes('data-action="' + action + '" data-id="&lt;img'), action);
assert(shown.includes('&lt;img') && !shown.includes('<img') && !/data-id="[^"]*'/.test(shown), shown);
assert.match(context.renderInsights(context.resumeInsights([], p, () => []), {}, ''), /No job in this list/);
