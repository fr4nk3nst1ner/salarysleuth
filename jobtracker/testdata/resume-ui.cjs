// Reading a resume. Expected answers were written before the code ran.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const zlib = require('node:zlib');
const { source, shipped } = require('./page.cjs');
const same = (a, b, why) => assert.equal(JSON.stringify(a), JSON.stringify(b), why || JSON.stringify(a) + ' is not ' + JSON.stringify(b));
console.warn = () => {}; // PDF.js misses drawing tools here, which reading doesn't need.

// A zip file with one file in it, as Word makes them.
function zipped(name, data, claims = {}) {
	const packed = zlib.deflateRawSync(data), file = Buffer.from(name);
	const head = Buffer.alloc(30), entry = Buffer.alloc(46), end = Buffer.alloc(22);
	head.writeUInt32LE(0x04034b50, 0); head.writeUInt16LE(8, 8); head.writeUInt16LE(file.length, 26);
	entry.writeUInt32LE(0x02014b50, 0); entry.writeUInt16LE(claims.method ?? 8, 10); entry.writeUInt32LE(packed.length, 20); entry.writeUInt16LE(file.length, 28); entry.writeUInt32LE(claims.offset ?? 0, 42);
	const start = head.length + file.length + packed.length;
	end.writeUInt32LE(0x06054b50, 0); end.writeUInt16LE(claims.entries ?? 1, 10); end.writeUInt32LE(claims.directory ?? start, 16);
	return Buffer.concat([head, file, packed, entry, file, end]);
}
const word = body => zipped('word/document.xml', `<?xml version="1.0"?><w:document><w:body>${body}</w:body></w:document>`);

function pdf(lines) {
	const draw = `BT /F1 12 Tf 14 TL 50 750 Td ${lines.map(line => `(${line.replace(/[()\\]/g, '\\$&')}) Tj T*`).join(' ')} ET`;
	const parts = ['<< /Type /Catalog /Pages 2 0 R /OpenAction << /S /JavaScript /JS (app.alert\\(1\\)) >> >>', '<< /Type /Pages /Kids [3 0 R] /Count 1 >>', '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>', `<< /Length ${draw.length} >>\nstream\n${draw}\nendstream`, '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>'];
	let text = '%PDF-1.4\n';
	const at = parts.map((part, i) => { const from = text.length; text += `${i + 1} 0 obj\n${part}\nendobj\n`; return from; });
	const table = text.length;
	return Buffer.from(text + `xref\n0 6\n0000000000 65535 f \n${at.map(from => String(from).padStart(10, '0') + ' 00000 n \n').join('')}trailer << /Size 6 /Root 1 0 R >>\nstartxref\n${table}\n%%EOF`, 'latin1');
}

(async () => {
	const { readResume, skillsIn, yearsOf } = await import('../resume/reader.mjs');
	const { skillNames, wordSkills } = await import('../resume/skills.mjs');
	const read = bytes => readResume({ file: new Blob([bytes]) });
	const refused = async (bytes, says) => assert.rejects(read(bytes), err => { assert.match(err.message, says); return true; });

	// The same skills, found by the same rules, as in job descriptions.
	const go = fs.readFileSync('../internal/utils/skills.go', 'utf8');
	const part = (from, to) => go.slice(go.indexOf(from), go.indexOf(to, go.indexOf(from))).replace(/^\s*\/\/.*$/gm, '');
	same(skillNames, part('var skillNames', '\n}\n').match(/"(?:[^"\\]|\\.)*"/g).map(JSON.parse), 'copy skillNames again');
	same(Object.entries(wordSkills), [...part('var wordSkills', '\n}\n').matchAll(/("[^"]*"): ("[^"]*")/g)].map(found => [JSON.parse(found[1]), JSON.parse(found[2])]), 'copy wordSkills again');
	for (const [line, names] of JSON.parse(fs.readFileSync('testdata/skill-lines.json', 'utf8'))) same(skillsIn(line), names, line);

	// Other kinds of work, with what is held apart from what was done.
	const nurse = await readResume({ text: 'Jamie Example, RN\nEXPERIENCE\nRegistered Nurse, Example Hospital, March 2020 - Present\n• Gave wound care and recorded vital signs for 20 patients a day\nCREDENTIALS\nBLS, ACLS\nSKILLS\nPhlebotomy, Spanish' });
	same(nurse.mentions.map(m => [m.name, m.used]), [['RN license', true], ['Wound care', true], ['Vital signs', true], ['BLS', false], ['ACLS', false], ['Phlebotomy', false], ['Spanish', false]]);

	// Years of work.
	const now = new Date(2026, 11, 31);
	const years = text => { const found = yearsOf(text, now); return found.from ? [found.years, found.from] : []; };
	same(years('Experience\nAcme, Jan 2020 - Present\nGlobex, 06/2017 – 12/2019'), [9, 'dates']);
	same(years('Experience\nAcme 2016 - 2019\nEducation\nState University 2008 - 2012'), [3, 'dates'], 'school is not work');
	same(years('EDUCATION\n2008 - 2012\nWORK EXPERIENCE:\nAcme, September 2024 to current'), [2, 'dates']);
	same(years('Experience\nA: Jan 2020 - Dec 2021\nB: Jan 2020 - Dec 2021'), [2, 'dates'], 'jobs at the same time count once');
	same(years('Acme Jan 2020 -\nDec 2022'), [3, 'dates'], 'no headings, and a date over two lines');
	same(years('10+ years of experience\nExperience\nAcme 2020 - 2023'), [10, 'words'], 'a resume can leave out old jobs');
	same(years('5 years of Python experience\nExperience\nAcme 2016 - 2026'), [10, 'dates']);
	same(years('Our team has 90 years of combined experience'), []);
	same(years('Experience\nIntern, Oct 2026 - Present'), [0, 'dates']);
	same(years('Experience\nAcme 2030 - 2035, 1901 - 2020, call 512-2019-2020'), [], 'dates that make no sense');
	same(years('no dates at all'), []);

	// What comes after the jobs is not work, whatever it is called.
	const job = 'Work Experience\nAcme, 2020 - 2023\n';
	for (const heading of ['Educational Background', 'Academic Background', 'Education History', 'EDUCATION / CERTIFICATIONS', 'Education and Professional Training', 'Education: State University', 'Continuing Education', 'Extracurricular Activities', 'Side Projects', 'Community Involvement', 'Volunteer Experience', 'Professional Service', 'Awards & Honors']) same(years(job + heading + '\nSomething, 2005 - 2012'), [3, 'dates'], heading);
	for (const heading of ['Clinical Experience', 'MILITARY SERVICE', 'Career History', 'Internships', 'Key Projects', 'Community Manager', 'Skills']) same(years(job + heading + '\nSomething, 2005 - 2012'), [10, 'dates'], heading);
	same(years('Engineer, Acme, 2016 - 2024\nBS Computer Science, State University, 2008 - 2012'), [8, 'dates'], 'school without a heading');
	same(years('Engineer, Acme, 2016 - 2024\nBachelor of Science\nState University\n2008 - 2012'), [8, 'dates'], 'school over three lines');
	same(years('EXPERIENCE            EDUCATION\nAcme 2015 - 2020      State U 2008 - 2012'), [5, 'dates'], 'two columns');
	same(years('Experience\nState University, researcher, 2015 - 2020'), [5, 'dates'], 'work at a school');
	same(years('Experience\nAnalyst, Jan 2021 - Dec 2024\nAnalyzed claims data from 1995 to 2015'), [4, 'dates']);
	same(years('Experience\nWorked at Acme from 2015 to 2020'), [5, 'dates']);
	// Someone else's years.
	for (const line of ['Led a team with a combined 40 years of experience.', 'Coached engineers with 25+ years of experience', 'Brought together 40 years of experience across the team']) {
		same(years(line + '\n' + job), [3, 'dates'], line);
		same(years(job + line), [3, 'dates'], line);
	}
	same(years(job + 'Acme, a firm with 75 years of experience in insurance'), [3, 'dates']);
	same(years('Nurse manager with over 12 years of\nexperience who has led teams\n' + job), [12, 'words']);
	// Other ways to write dates.
	for (const range of ['2018-03 - 2022-02', '03/01/2018 - 02/28/2022', '28/03/2018 - 27/02/2022', "Mar '18 - Feb '22", 'Mar 2018 \u2011 Feb 2022', '03/18 - 02/22', 'March, 2018 through February, 2022']) same(years('Experience\nAcme, ' + range), [4, 'dates'], range);

	for (const range of ['May 2018 -- Apr 2022', 'May 2018 --- Apr 2022', 'May 2018 \u2013\u2013 Apr 2022']) same(years('Experience\nAcme (' + range + ')'), [4, 'dates'], range);
	same(years('Security leader with 13+ years in red teaming.\n' + job), [13, 'words']);
	same(years('Consultant at a firm with 75 years in insurance.\n' + job), [3, 'dates']);

	// Words from other work that only look like skills.
	const skills = async text => (await readResume({ text })).skills;
	same(await skills('Cared for patients after PCI and with CAD on 12-hour workday shifts\nRecorded ROS. Trained in CBT and DBT\nInstalled hand rails\nHelped sales soar\nELT Teacher'), []);
	same(await skills('Python, Kubernetes, Rails, ROS and dbt'), ['Python', 'Kubernetes', 'Ruby on Rails', 'ROS', 'dbt']);
	same(await skills('Senior Manager: Salesforce - Austin, TX (Jan 2022 -- Mar 2023)\nUsed Python'), ['Python'], 'an employer');
	same(await skills('Skills: Salesforce, Python'), ['Salesforce', 'Python']);
	same(await skills('Learning Python; no experience with Java'), ['Python']);
	for (let length = 40; length < 80; length++) same(await skills('Notes\n' + 'x'.repeat(length) + ' scalable JavaScript cadence wizard\nGitHub Reactive'), ['JavaScript'], 'words cut in half');

	// What is kept for feedback has no way to reach the person.
	const kept = async text => (await readResume({ text })).text;
	same(await kept('Ann Lee\nann.lee+jobs@mail.example.com | (469) 555-0199 | +1 469.555.0199\nlinkedin.com/in/annlee https://ann.dev/x www.ann.org github.io/ann\nAcme 2016 - 2019, 2020 - 2023\nASP.NET, Node.js, socket.io, 10.5.2'), 'Ann Lee\n| |\nAcme 2016 - 2019, 2020 - 2023\nASP.NET, Node.js, socket.io, 10.5.2');
	for (const [text, left] of JSON.parse(fs.readFileSync('testdata/contacts.json', 'utf8'))) same(await kept(text), left);
	same((await kept('word '.repeat(9000))).length, 12000);

	// Each kind of file.
	const text = ['Senior Engineer', 'Experience', 'Acme, Jan 2020 - Dec 2024', 'Python, Kubernetes, Burp Suite and Threat', 'modeling for payment systems'];
	const wanted = { skills: ['Python', 'Kubernetes', 'Burp Suite', 'Threat modeling'], years: 5, from: 'dates', text: text.join('\n') };
	const line = 'Python, Kubernetes, Burp Suite and Threat modeling for payment systems';
	const where = (await readResume({ text: text.join('\n') })).mentions;
	same(where.map(m => [m.name, m.written, m.used, m.line]), ['Python', 'Kubernetes', 'Burp Suite', 'Threat modeling'].map(name => [name, [name], true, line]));
	same((await readResume({ text: text.join('\r\n') })), { ...wanted, mentions: where });
	wanted.mentions = where;
	same(await read(text.join('\n')), wanted);
	same(await read(pdf(text)), wanted);
	same(await read(word(text.map(line => `<w:p w:rsidR="1"><w:r><w:t xml:space="preserve">${line.slice(0, 5)}</w:t></w:r><w:r><w:t>${line.slice(5)}</w:t></w:r></w:p>`).join(''))), wanted, 'words split into pieces');
	same((await read(word('<w:p><w:r><w:t>MITRE ATT&amp;CK</w:t><w:tab/><w:t>C&#35;, Java &#x110000;</w:t><w:delText>PHP</w:delText></w:r></w:p>'))).skills, ['MITRE ATT&CK', 'C#', 'Java']);

	// Where each skill is. "Only listed" has to be right, since it tells people to act.
	const places = async (text, file) => Object.fromEntries((await readResume(file ? { file } : { text })).mentions.filter(m => !m.unsure).map(m => [m.name, [m.used, m.line]]));
	const resume = ['Ann Lee', 'Summary', 'Tester who knows Terraform', 'TECHNICAL SKILLS', 'Languages: Python, Go, Java', 'Tools: k8s, Burp Suite', 'Experience', 'Acme, Jan 2020 - Present', '• Wrote custom Python and Go tooling that cut review', 'time by 40% for ann@example.com', '• Ran Kubernetes clusters', 'Education', 'State University, coursework in Java'];
	same(await places(resume.join('\n')), {
		Terraform: [false, ''], Python: [true, 'Wrote custom Python and Go tooling that cut review time by 40% for'], Go: [true, 'Wrote custom Python and Go tooling that cut review time by 40% for'],
		Java: [false, ''], Kubernetes: [true, 'Ran Kubernetes clusters'], 'Burp Suite': [false, ''],
	});
	same((await readResume({ text: resume.join('\n') })).mentions.find(m => m.name === 'Kubernetes').written, ['k8s', 'Kubernetes']);
	same(await places('Experience\nAcme, 2020 - 2023\nRan AWS\nEnvironment: Python, Java\nSkills\nRust, Python'), { AWS: [true, 'Ran AWS'], Python: [true, 'Environment: Python, Java'], Java: [true, 'Environment: Python, Java'], Rust: [false, ''] });
	same(await places('Skills: Python, Java\nRan AWS at Acme'), { Python: [null, ''], Java: [null, ''], AWS: [null, ''] }, 'no heading says where the jobs are');
	same(await places('Experience\nUsed Python\nUsed Python to save 30 hours a week\nUsed Python again'), { Python: [true, 'Used Python to save 30 hours a week'] }, 'a line with a result is better');
	same(await places('Experience\nAble to Go to sites\nSkills\nPython, Go'), { Python: [false, ''], Go: [null, ''] });
	same((await places('Experience\n• ' + 'Python work '.repeat(60))).Python[1].length <= 221, true, 'a long line is cut');
	const used = async (text, name) => (await places(text))[name];
	// Lines inside or beside a job that look like headings don't end the work.
	const list = 'Skills\nPython, SQL, Terraform, Docker\nExperience\nData Engineer, Acme\nJan 2021 - Present\n• Built dashboards\n', rest = '\nPlatform Engineer, Beta\nJan 2018 - Dec 2020\n• Automated cloud setup with Terraform across 40 accounts\n• Packaged services with Docker';
	same(await places(list + 'Skills: Python · SQL' + rest), { Python: [true, 'Skills: Python · SQL'], SQL: [true, 'Skills: Python · SQL'], Terraform: [true, 'Automated cloud setup with Terraform across 40 accounts'], Docker: [true, 'Packaged services with Docker'] });
	for (const heading of ['Tools and Technologies', 'Overview', 'Training and Development', 'Awards', 'SKILLS']) for (const name of ['Terraform', 'Docker']) assert((await used(list + heading + rest, name))[0] !== false, heading);
	same((await used('Skills\nPython, Docker\nWork Experience (2015 - 2023)\nDev, Acme\n• Ran Docker\nEarlier Experience\nDev, Beta\n• Wrote SQL', 'Docker')), [true, 'Ran Docker']);
	same(await used('Skills: Salesforce, SQL\nExperience\nSalesforce Administrator, Contoso, 2019 - 2022\nKept records', 'Salesforce'), [null, ''], 'a job title that may be an employer');
	// Ordinary words prove nothing, and names we aren't sure of aren't called missing.
	const words = 'Skills: Python, Go, C, Spring Boot, Express, Swift\nExperience\nAcme, 2020 - 2023\n';
	for (const [line, name] of [['Owned Go-to-Market launch for 3 products', 'Go'], ['Presented to C-suite leaders each quarter', 'C'], ['Ran the Spring campaign for American Express', 'Spring Boot'], ['Gave Swift answers to customers', 'Swift']]) same((await used(words + line, name) || [])[1] || '', '', line);
	for (const [text, name] of [['Used Excel daily to reconcile accounts', 'Microsoft Excel'], ['Microsoft Office (Word, Excel, PowerPoint)', 'Microsoft Excel'], ['Jira\nLed Agile teams', 'Agile'], ['Jira\nRan CAD reviews', 'CAD']]) assert((await readResume({ text: 'Experience\n' + text })).mentions.some(m => m.name === name), text);
	// A quote is one line of theirs, as they wrote it, without a way to reach them.
	same(await used('Experience\nBuilt weekly sales reports in Python for the whole finance team\nHired and trained nine new staff for the two northern warehouses\nMoved all file storage', 'Python'), [true, 'Built weekly sales reports in Python for the whole finance team']);
	same(await used('Experience\nLed cloud tests using Burp\nSuite and Python', 'Burp Suite'), [true, 'Led cloud tests using Burp Suite and Python']);
	same(await used('Experience\n£2M saved with SQL reports', 'SQL'), [true, '£2M saved with SQL reports']);
	same(await used('Experience\nPortfolio: https://example.com/react/python', 'Python'), [null, '']);
	same(await used('Experience\nRan Python, call 020 7946 0958 now', 'Python'), [true, 'Ran Python, call now']);
	same(await places('', new File([word('<w:p><w:r><w:t>Experience</w:t></w:r></w:p><w:p><w:r><w:t>Ran AWS</w:t></w:r></w:p><w:p><w:r><w:t>and Python</w:t></w:r></w:p>')], 'a.docx')), { AWS: [true, 'Ran AWS'], Python: [true, 'and Python'] }, 'a paragraph in Word is a whole line');

	// Files that are something else, broken, or made to do harm.
	await refused(pdf(['']), /picture of the text/);
	await refused('%PDF-1.7\nnonsense', /could not be read/);
	await refused(Buffer.from([0xd0, 0xcf, 0x11, 0xe0, 1, 2]), /older Word file/);
	await refused(Buffer.from([0x7f, 0x45, 0x4c, 0x46, 0, 0]), /Only PDF, Word/);
	await refused(zipped('xl/workbook.xml', 'x'), /Only PDF, Word/);
	await refused(word('<w:p/>').subarray(0, 60), /could not be read/);
	for (const claims of [{ offset: 0xfffffff0 }, { directory: 0xfffffff0 }, { directory: 0 }, { entries: 65535, directory: 0 }, { method: 99 }]) await refused(zipped('word/document.xml', 'x', claims), /could not be read/);
	const started = Date.now();
	await refused(word(' '.repeat(300 << 20)), /too large/);
	for (const text of ['<'.repeat(3e5), '1 year '.repeat(5e4), '2016 - '.repeat(5e4), 'a-'.repeat(15e4), '9 years ' + 'a '.repeat(14e4), 'and '.repeat(7e4), 'Jan '.repeat(7e4), ' '.repeat(3e5) + 'x', '5' + ' '.repeat(299990), 'Experience\n' + '2016 - 2017 '.repeat(2e4), 'Experience\n' + '2016 - 2017\n'.repeat(2e4), ('go' + ' '.repeat(30)).repeat(9e3), 'Experience\n' + 'Python, Go, Java and AWS\n'.repeat(12e3), 'Experience\nPython, Go\n' + 'Go '.repeat(9e4), 'Experience\n' + 'SQL\n'.repeat(74e3)]) await readResume({ text });
	assert(Date.now() - started < 15000, 'text made to be slow: ' + (Date.now() - started) + ' ms');

	// What the page does with an answer, which it doesn't trust.
	const fields = {};
	const context = vm.createContext({ Object, Number, Array, String, Math, profileDraft: false, showInsights() {}, document: { getElementById: id => fields[id] = fields[id] || { value: '' } } });
	vm.runInContext(source.match(/^var skillAliases = .*$/m)[0], context);
	for (const name of ['plainSkill', 'addResume']) vm.runInContext(shipped(name), context);
	fields['profile-skills'] = { value: 'k8s, Cooking' };
	fields['profile-years'] = { value: '' };
	same(context.addResume({ skills: ['Python', 'Kubernetes'], years: 7, from: 'dates' }), 'Found 2 skills (1 new) and 7 years of experience, counted from your job dates. Check them below, then save.');
	same([fields['profile-skills'].value, fields['profile-years'].value], ['k8s, Cooking, Python', 7], 'what they wrote stays');
	same(context.profileDraft, true, 'kept if another panel opens');
	fields['profile-years'].value = '15';
	assert.match(context.addResume({ skills: ['Go'], years: 5, from: 'dates' }), /We kept the 15 you had for years\./);
	same(fields['profile-years'].value, '15');
	fields['profile-skills'].value = Array.from({ length: 59 }, (_, i) => 'skill ' + i).join(', ');
	assert.match(context.addResume({ skills: ['Python', 'Go', 'Rust'] }), /holds 60 skills, so 2 did not fit/);
	same(fields['profile-skills'].value.split(', ').length, 60);
	fields['profile-skills'].value = 'Python';
	fields['profile-years'].value = '';
	assert.match(context.addResume({ skills: [], years: undefined }), /found no skills/);
	assert.match(context.addResume({ skills: 'x', years: '<b>' }), /found no skills/);
	assert.match(context.addResume({ skills: ['Python'], years: 0, from: 'words' }), /^Found 1 skill \(0 new\) and less than a year of experience\./);
})().catch(err => { console.error(err); process.exit(1); });
