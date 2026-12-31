// Reading a resume. Expected answers were written before the code ran.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const zlib = require('node:zlib');
const { source, shipped } = require('./page.cjs');
const same = (a, b, why) => assert.equal(JSON.stringify(a), JSON.stringify(b), why);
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

	// Each kind of file.
	const text = ['Senior Engineer', 'Experience', 'Acme, Jan 2020 - Dec 2024', 'Python, Kubernetes, Burp Suite and Threat', 'modeling for payment systems'];
	const wanted = { skills: ['Python', 'Kubernetes', 'Burp Suite', 'Threat modeling'], years: 5, from: 'dates' };
	same(await readResume({ text: text.join('\r\n') }), wanted);
	same(await read(text.join('\n')), wanted);
	same(await read(pdf(text)), wanted);
	same(await read(word(text.map(line => `<w:p w:rsidR="1"><w:r><w:t xml:space="preserve">${line.slice(0, 5)}</w:t></w:r><w:r><w:t>${line.slice(5)}</w:t></w:r></w:p>`).join(''))), wanted, 'words split into pieces');
	same((await read(word('<w:p><w:r><w:t>MITRE ATT&amp;CK</w:t><w:tab/><w:t>C&#35;, Java &#x110000;</w:t><w:delText>PHP</w:delText></w:r></w:p>'))).skills, ['MITRE ATT&CK', 'C#', 'Java']);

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
	for (const text of ['<'.repeat(3e5), '1 year '.repeat(5e4), '2016 - '.repeat(5e4), 'a-'.repeat(15e4), '9 years ' + 'a '.repeat(14e4), 'and '.repeat(7e4), 'Jan '.repeat(7e4), ' '.repeat(3e5) + 'x', ('go' + ' '.repeat(30)).repeat(9e3)]) await readResume({ text });
	assert(Date.now() - started < 15000, 'text made to be slow: ' + (Date.now() - started) + ' ms');

	// What the page does with an answer, which it doesn't trust.
	const fields = {};
	const context = vm.createContext({ Object, Number, Array, String, document: { getElementById: id => fields[id] = fields[id] || { value: '' } } });
	vm.runInContext(source.match(/^var skillAliases = .*$/m)[0], context);
	for (const name of ['plainSkill', 'addResume']) vm.runInContext(shipped(name), context);
	fields['profile-skills'] = { value: 'k8s, Cooking' };
	same(context.addResume({ skills: ['Python', 'Kubernetes'], years: 7, from: 'dates' }), 'Found 2 skills (1 new) and 7 years of experience, counted from your job dates. Check them below, then save.');
	same([fields['profile-skills'].value, fields['profile-years'].value], ['k8s, Cooking, Python', 7], 'what they wrote stays');
	assert.match(context.addResume({ skills: [], years: undefined }), /found no skills/);
	assert.match(context.addResume({ skills: 'x', years: '<b>' }), /found no skills/);
	assert.match(context.addResume({ skills: ['Python'], years: 0, from: 'words' }), /^Found 1 skill \(0 new\) and less than a year of experience\./);
})().catch(err => { console.error(err); process.exit(1); });
