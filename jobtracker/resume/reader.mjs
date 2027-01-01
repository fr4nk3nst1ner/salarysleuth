// Reads a resume in the visitor's browser, in a worker of its own. The server
// sends it with rules that allow no network access beyond loading these scripts,
// and a worker has no page or cookies, so a harmful file has nothing to reach.
// Skills from our own list, where they are, a number of years and plain text come back.
import { skillNames, wordSkills } from './skills.mjs';

const maxText = 300000, maxUnpacked = 20 << 20, maxPages = 30;

class Problem extends Error {} // Its message is for the visitor.

// --- Getting the text out ---

async function textOf(file) {
	const bytes = new Uint8Array(await file.arrayBuffer());
	const starts = signature => [...signature].every((letter, i) => bytes[i] === letter.charCodeAt(0));
	if (new TextDecoder('latin1').decode(bytes.subarray(0, 1024)).includes('%PDF-')) return pdfText(bytes);
	if (starts('PK\u0003\u0004')) return wordText(bytes);
	if (starts('\u00d0\u00cf\u0011\u00e0')) throw new Problem('This is an older Word file, or has a password. Save it as .docx or PDF, or paste the text.');
	if (starts('{\\rtf') || bytes.subarray(0, 4096).includes(0)) throw new Problem('Only PDF, Word (.docx) and plain text files can be read. You can also paste the text.');
	return new TextDecoder().decode(bytes);
}

async function pdfText(data) {
	const [pdf, worker] = await Promise.all([import('./pdf.min.mjs'), import('./pdf.worker.min.mjs')]);
	globalThis.pdfjsWorker = worker; // Work here rather than start another worker.
	let doc;
	try {
		doc = await pdf.getDocument({ data, isEvalSupported: false, useWorkerFetch: false, useWasm: false, enableXfa: false, disableFontFace: true, useSystemFonts: false, isOffscreenCanvasSupported: false, isImageDecoderSupported: false, verbosity: 0 }).promise;
	} catch (err) {
		throw new Problem(err && err.name === 'PasswordException' ? 'This PDF has a password. Save a copy without one, or paste the text.' : 'This PDF could not be read. Try pasting the text instead.');
	}
	let text = '';
	for (let i = 1; i <= Math.min(doc.numPages, maxPages) && text.length < maxText; i++) {
		const { items } = await (await doc.getPage(i)).getTextContent();
		for (const item of items) text += (item.str || '') + (item.hasEOL ? '\n' : '');
		text += '\n';
	}
	if (text.replace(/\s/g, '').length < 50) throw new Problem('This PDF holds a picture of the text, not the text itself. Paste the text instead.');
	return text;
}

// A .docx is a zip file, and its text is in one XML file inside it.
async function wordText(bytes) {
	const broken = () => new Problem('This Word file could not be read. Try pasting the text instead.');
	const view = new DataView(bytes.buffer), names = new TextDecoder();
	let end = bytes.length - 22;
	while (end >= 0 && view.getUint32(end, true) !== 0x06054b50) end--;
	if (end < 0) throw broken();
	try {
		let at = view.getUint32(end + 16, true);
		for (let left = view.getUint16(end + 10, true); left > 0; left--) {
			if (view.getUint32(at, true) !== 0x02014b50) throw broken();
			const nameLength = view.getUint16(at + 28, true);
			if (names.decode(bytes.subarray(at + 46, at + 46 + nameLength)) === 'word/document.xml') {
				const method = view.getUint16(at + 10, true), size = view.getUint32(at + 20, true), local = view.getUint32(at + 42, true);
				const from = local + 30 + view.getUint16(local + 26, true) + view.getUint16(local + 28, true);
				return xmlText(await unpack(bytes.subarray(from, from + size), method));
			}
			at += 46 + nameLength + view.getUint16(at + 30, true) + view.getUint16(at + 32, true);
		}
	} catch (err) {
		throw err instanceof Problem ? err : broken();
	}
	throw new Problem('Only PDF, Word (.docx) and plain text files can be read. You can also paste the text.');
}

// A small file can unpack to a huge one, so this stops early.
async function unpack(packed, method) {
	if (method !== 0 && method !== 8) throw new Error('unknown packing');
	const stream = new Blob([packed]).stream();
	const reader = (method === 8 ? stream.pipeThrough(new DecompressionStream('deflate-raw')) : stream).getReader();
	const decoder = new TextDecoder();
	let text = '', size = 0;
	for (;;) {
		const { done, value } = await reader.read();
		if (done) return text + decoder.decode();
		size += value.length;
		if (size > maxUnpacked) {
			reader.cancel().catch(() => {});
			throw new Problem('This Word file is too large. Paste the text instead.');
		}
		text += decoder.decode(value, { stream: true });
	}
}

function xmlText(xml) {
	const marks = { lt: '<', gt: '>', quot: '"', apos: "'", amp: '&' };
	let text = '', inText = false;
	for (const part of xml.split('<')) { // Each part is a tag, then what follows it.
		const close = part.indexOf('>'), tag = part.slice(0, close).split(/[\s/]/)[part[0] === '/' ? 1 : 0];
		if (tag === 'w:t') inText = part[0] !== '/' && part[close - 1] !== '/';
		else if (tag === 'w:p' && part[0] === '/' || tag === 'w:br' || tag === 'w:cr') text += '\n';
		else if (tag === 'w:tab') text += '\t';
		if (inText) text += part.slice(close + 1);
		if (text.length > maxText) break;
	}
	return text.replace(/&(?:#(\d{1,7})|#x([\da-f]{1,6})|(lt|gt|quot|apos|amp));/gi, (all, decimal, hex, name) => {
		if (name) return marks[name.toLowerCase()];
		const code = decimal ? Number(decimal) : parseInt(hex, 16);
		return code <= 0x10ffff ? String.fromCodePoint(code) : '';
	});
}

// --- Skills, by the same rules as skillsIn in internal/utils/skills.go ---

const skillWord = /\.?[\p{L}\p{N}][\p{L}\p{N}+#&]*(?:\.[\p{L}\p{N}][\p{L}\p{N}+#]*)*/gu;
const languageHint = /\b(?:programming|languages?|coding|code in|scripting|written in|proficien\w+|fluen\w+|developer|frameworks?|required|a plus)\b/i;
const listBefore = /^$|[,/(:;|•]\s*$|\b(?:and|or|of|in|with|as|using|like|e\.g\.,?|knows?|modern)\s*$/i;
const listAfter = /^\s*(?:[,/):;|.•]|$|\(|(?:and|or|programming|language|languages|developer|development|code|experience|for|scripting|preferred|required|is|are|skills)\b)/i;

const skillsByWords = new Map();
let longestSkill = 1;
for (const names of skillNames) {
	let written = names.split('|'), name = written[0];
	if (name.includes('>')) [written[0], name] = name.split('>');
	for (const words of written.map(text => text.toLowerCase().match(skillWord))) {
		skillsByWords.set(words.join(' '), name);
		longestSkill = Math.max(longestSkill, words.length);
	}
}

export const skillsIn = line => hitsIn(line).map(hit => hit.name);

function hitsIn(line) {
	const words = [...line.matchAll(skillWord)].map(found => ({ text: found[0], from: found.index, to: found.index + found[0].length }));
	const joined = (from, to) => words.slice(from + 1, to).every((word, i) => [' ', '-', '/'].includes(line.slice(words[from + i].to, word.from)));
	let sure = [], unsure = [];
	for (let i = 0; i < words.length; i++) {
		const { text, from, to } = words[i];
		let found = false;
		for (let n = Math.min(longestSkill, words.length - i); n > 0 && !found; n--) {
			const name = joined(i, i + n) && skillsByWords.get(words.slice(i, i + n).map(word => word.text.toLowerCase()).join(' '));
			if (name) {
				sure.push({ word: i, name, from, text: line.slice(from, words[i + n - 1].to) });
				i += n - 1;
				found = true;
			}
		}
		if (!found && Object.hasOwn(wordSkills, text) && listBefore.test(line.slice(Math.max(0, from - 40), from)) && listAfter.test(line.slice(to, to + 40))) unsure.push({ word: i, name: wordSkills[text], from, text });
	}
	if (unsure.length && (sure.length || unsure.length > 1 || languageHint.test(line))) sure = sure.concat(unsure).sort((a, b) => a.word - b.word);
	return sure;
}

// Written like this, these are skills. They are also words or short names from
// other work ("CAD" is a heart disease too), so they need technical company.
const doubtful = /^(?:SOAR|dbt|DBT|Workday|Rails|ROS|ROS2|CAD|PCI|ELT|Wiz|Hive|Looker|Envoy|RAG|JAX|Amplitude|Burp|Agile|Git)$/;
const anyCase = new RegExp(doubtful.source, 'i');
// These are employers too, and a line with a year on it is probably a job's.
const employers = /^(?:Salesforce|Snowflake|Databricks|CrowdStrike|Splunk|Okta|Datadog|Cloudflare|ServiceNow|Oracle|SAP|MongoDB|Elastic|GitHub|GitLab|HashiCorp|Workday|Wiz|Tableau|Palantir)$/i;
const denied = /\b(?:no|without|limited|little)\s+(?:[\w-]+\s+){0,2}(?:experience|knowledge|exposure|background)\b[^.;\n]*/gi;

function skillsOf(text) {
	const found = new Map(), ordinary = new Set(Object.values(wordSkills)); // Name to whether it is certain.
	const lines = text.replace(denied, ' ').split('\n').map(line => line.replace(/\s+/g, ' ').trim()).filter(Boolean);
	const add = hit => {
		const odd = anyCase.test(hit.text);
		if (!odd) found.set(hit.name, true);
		else if (doubtful.test(hit.text) && !found.has(hit.name)) found.set(hit.name, false);
	};
	lines.forEach((line, i) => {
		const job = /\b(?:19|20)\d\d\b/.test(line);
		hitsIn(line).filter(hit => !job || !employers.test(hit.text)).forEach(add);
		// A name of several words can start on one line and end on the next.
		const end = line.split(' ').slice(-longestSkill).join(' '), next = (lines[i + 1] || '').split(' ').slice(0, longestSkill).join(' ');
		if (next) hitsIn(end + ' ' + next).filter(hit => hit.from < end.length && hit.from + hit.text.length > end.length && !ordinary.has(hit.name)).forEach(add);
	});
	const certain = [...found.values()].filter(Boolean).length;
	return [...found].filter(([, sure]) => sure || certain > 1).map(([name]) => name);
}

// --- Where each skill is, for advice on the resume itself ---

const skillHeading = /^(?:skills?|skillset|technologies|tools|toolset|competenc(?:y|ies)|expertise|proficienc(?:y|ies))$/;
const besideSkills = /^(?:technical|core|key|professional|relevant|additional|other|hard|soft|computer|it|security|software|programming|languages|frameworks|platforms|areas|tech|stack|set|and|of|summary)$/;
const notUse = /\b(?:educat\w+|academics?|schooling|training|coursework|certificat\w+|licen\w+|memberships?|affiliations|interests|hobbies|qualifications|references|awards|honou?rs|credentials|degrees)\b/i;
const bullet = /^(?:[•●▪◦‣⁃∙·*➢➤►▸■□○✓✔§\u{e000}-\u{f8ff}–—-]|o(?= ))\s*/u;

function listsSkills(line) {
	const words = line.split(':')[0].toLowerCase().split(/[^\p{L}]+/u).filter(Boolean);
	return words.length < 7 && /^\W*\p{Lu}/u.test(line) && words.some(word => skillHeading.test(word)) && words.every(word => skillHeading.test(word) || besideSkills.test(word))
		&& (line.includes(':') ? words.some(word => /^skills?/.test(word)) : !/[.,]$/.test(line));
}

const headingHere = line => headingOf(line) || (/^(?:work|mixed)$/.exec(headingOf(line.replace(/[\s(|,-]*\b(?:19|20)\d\d\b.*$/, ''))) || [''])[0];

// Whether each line is about work: true, false, or null when that isn't clear.
// A heading can stand inside a job, or beside one in two columns. So a part that
// also holds dates from and to, or whole sentences in points, isn't clear.
function aboutWork(lines) {
	const parts = [{ work: false, lines: [] }];
	let headed = false;
	for (const line of lines) {
		const kind = headingHere(line), last = parts[parts.length - 1];
		const inside = last.work && /^[^:]+:\s*\S/.test(line); // "Skills: Python" under a job is about that job.
		if (kind === 'work' || kind === 'mixed') { headed = true; parts.push({ work: true, lines: [] }); }
		else if (kind && !inside) parts.push({ work: kind === 'other' && !notUse.test(line), lines: [] });
		else if (listsSkills(line) && !inside) parts.push({ work: false, lines: [] });
		parts[parts.length - 1].lines.push(line);
	}
	const sentence = line => bullet.test(line) && !line.includes(':') && line.split(',').length < 3 && line.split(' ').length > 5;
	return parts.flatMap(part => {
		const unclear = !part.work && part.lines.some(line => sentence(line) || plainDates(line.slice(0, 400)).search(dates) >= 0);
		return part.lines.map(() => !headed || unclear ? null : part.work);
	});
}

// The whole point a line belongs to, when it clearly runs on.
function pointAt(lines, i) {
	let from = i, to = i;
	const apart = line => headingHere(line) || listsSkills(line) || /\b(?:19|20)\d\d\b/.test(line);
	const split = at => hitsIn(lines[at].slice(-60) + ' ' + lines[at + 1].slice(0, 60)).some(hit => hit.from < lines[at].slice(-60).length && hit.from + hit.text.length > lines[at].slice(-60).length);
	const joins = at => !/[.!?]$/.test(lines[at]) && !bullet.test(lines[at + 1]) && !apart(lines[at]) && !apart(lines[at + 1])
		&& (/^\p{Ll}/u.test(lines[at + 1]) || /(?:[,&(\/-]|\b(?:and|or|with|in|of|for|to|the|an?|using|by|on|from|via))$/i.test(lines[at]) || split(at));
	while (from > 0 && i - from < 3 && joins(from - 1)) from--;
	while (to + 1 < lines.length && to - from < 4 && joins(to)) to++;
	return lines.slice(from, to + 1).join(' ');
}

// Each skill's ways of writing, how far down it first is (0 to 1), and the line
// that shows it at work. "used" is null when that isn't clear. "unsure" marks a
// word that may only look like a skill, so that nobody is told it is missing.
export function mentionsOf(text, skills, wraps = true) {
	const whole = text.split('\n').map(line => line.replace(/\s+/g, ' ').trim()).filter(Boolean), lines = whole.slice(0, 3000).map(line => line.slice(0, 3000));
	// No resume is this long. Nothing is claimed about one that is.
	const cut = whole.length > 3000 || whole.some(line => line.length > 3000), work = cut ? lines.map(() => null) : aboutWork(lines), points = new Map();
	const known = new Map(skills.map(name => [name, { name, written: [], at: 1, used: false, line: '' }])), unsure = new Map();
	const quote = i => {
		if (!points.has(i)) points.set(i, withoutContacts(wraps ? pointAt(lines, i) : lines[i]).replace(/(?:\d[ ().-]{0,3}){9,}/g, '').replace(bullet, '').trim());
		return points.get(i);
	};
	lines.forEach((line, i) => {
		const dated = /\b(?:19|20)\d\d\b/.test(line), next = (lines[i + 1] || '').split(' ').slice(0, longestSkill).join(' ');
		const says = line.replace(denied, all => ' '.repeat(all.length)), hits = hitsIn(says + (next ? ' ' + next : '')).filter(hit => hit.from < line.length);
		for (const { 0: word, index } of says.matchAll(skillWord)) {
			if (!Object.hasOwn(wordSkills, word) || hits.some(hit => index >= hit.from && index < hit.from + hit.text.length)) continue;
			// "Python and Go tooling" is enough once the resume is known to name Go.
			const alone = says[index - 1] !== '-' && says[index + word.length] !== '-' && !/^ to\b/.test(says.slice(index + word.length));
			hits.push({ name: wordSkills[word], text: word, from: index, weak: !alone || index === 0 || !listBefore.test(says.slice(Math.max(0, index - 40), index)) });
		}
		for (const hit of hits) {
			const found = known.get(hit.name), employer = dated && employers.test(hit.text);
			if (!found) {
				if (!unsure.has(hit.name)) unsure.set(hit.name, { name: hit.name, written: [hit.text], at: i / lines.length, used: null, line: '', unsure: true });
				continue;
			}
			if (!hit.weak && !employer) {
				if (found.written.length < 5 && !found.written.includes(hit.text)) found.written.push(hit.text);
				found.at = Math.min(found.at, i / lines.length);
			}
			if (work[i] === false || headingHere(line) === 'work') continue;
			const point = work[i] && !hit.weak && !employer ? quote(i) : '';
			if (!point.includes(hit.text)) { if (!found.used) found.used = null; continue; }
			// A line with a number in it usually says what came of the work.
			if (!found.used || /\d/.test(point) && !/\d/.test(found.line)) found.line = point.length > 220 ? point.slice(0, 220).replace(/\s\S*$/, '') + '…' : point;
			found.used = true;
		}
	});
	return [...known.values()].map(found => found.written.length ? found : { ...found, used: null, line: '', unsure: true }).concat([...unsure.values()]);
}

// --- Years of work. Too many would hide jobs, so what isn't clearly work is left out ---

const monthNames = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec'];
const year = '((?:19|20)\\d\\d)', month = '(?:(' + monthNames.join('|') + ')[a-z]{0,6}\\.?,?\\s+|(0?[1-9]|1[0-2])\\s?[/.]\\s?)?', until = '\\s*(?:-|to|until|through)\\s*', still = '(present|current|now|today|ongoing)';
const dates = new RegExp('(?<![\\d/.-])' + month + year + until + '(?:' + month + year + '(?!\\d)|' + still + ')', 'gi');

// Writes every date the way "dates" reads them: a month and four numbers.
function plainDates(text) {
	const monthOnly = '(0?[1-9]|1[0-2])', short = '[\'’](\\d\\d)(?!\\d)', century = two => (Number(two) > 50 ? '19' : '20') + two;
	return text.replace(/[‐‑‒–—―−-]+/g, '-')
		.replace(new RegExp('(?<!\\d)' + year + '-(0[1-9]|1[0-2])(' + until + ')(?:' + year + '-(0[1-9]|1[0-2])(?!\\d)|' + still + ')', 'gi'), (all, y1, m1, to, y2, m2, now) => m1 + '/' + y1 + to + (now || m2 + '/' + y2))
		.replace(new RegExp('(?<!\\d)' + monthOnly + '/\\d{1,2}/' + year, 'g'), '$1/$2')
		.replace(new RegExp('(?<!\\d)\\d{1,2}/' + monthOnly + '/' + year, 'g'), '$1/$2')
		.replace(new RegExp('\\b(' + monthNames.join('|') + ')([a-z]{0,6}\\.?)\\s*' + short, 'gi'), (all, name, rest, two) => name + rest + ' ' + century(two))
		.replace(new RegExp('(?<![\\d/])' + monthOnly + '/(\\d\\d)(' + until + ')(?:' + monthOnly + '/(\\d\\d)(?![\\d/])|' + still + ')', 'gi'), (all, m1, y1, to, m2, y2, now) => m1 + '/' + century(y1) + to + (now || m2 + '/' + century(y2)));
}

const otherPart = /^(?:education|educational|academics?|schooling|training|coursework|certifications?|certificates|credentials|licen[sc]es|licensure|volunteer|volunteering|community|charity|extracurriculars?|activities|leadership|projects|publications|presentations|talks|speaking|patents|awards|honou?rs|references|memberships?|affiliations|interests|hobbies|qualifications)$/;
const alongside = /^(?:and|of|or|the|history|background|continuing|side|personal|professional|academic|other|additional|relevant|open|source|involvement|engagement|service|work|experience|development|studies|degrees|roles|positions)$/;
const summaryPart = /^(?:(?:professional|career|executive|personal)\s+)?(?:summary|profile|objective|overview|about(?: me)?)$/;
const workPart = /^(?:(?!of\b|with\b|in\b|no\b|years?\b|and\b)[\p{L}-]+ (?:(?:and|&) )?){0,3}(?:experience|employment|internships)(?: history| record)?$|^(?:(?:work|career|job|employment) history|employment|work|career|professional (?:background|history)|military service|positions held)$/u;

// What a heading starts: 'work', 'mixed' (work and school), 'summary', 'other',
// or '' for a line that is no heading, or one inside a job, like "Key Projects".
function headingOf(line) {
	const start = /^\W*education\s*:/i.test(line) ? 'education' : line;
	const plain = start.replace(/[^\p{L}& -]+/gu, ' ').replace(/\s+/g, ' ').trim(), words = plain.toLowerCase().split(/[ &]+/).filter(Boolean);
	if (!words.length || words.length > 6 || /\d/.test(start) || !/^(?:\p{Lu}|education$)/u.test(plain)) return '';
	const lower = plain.toLowerCase();
	if (words.some(word => otherPart.test(word)) && words.every(word => otherPart.test(word) || alongside.test(word))) {
		return /\b(?:experience|employment|work history)\b/.test(lower) && /\beducation\b/.test(lower) ? 'mixed' : 'other';
	}
	if (/^professional (?:service|development)$/.test(lower)) return 'other';
	return summaryPart.test(lower) ? 'summary' : workPart.test(lower) ? 'work' : '';
}

const school = /\b(?:b\.?\s?[as]|b\.?sc|bsn|b\.?eng|m\.?\s?[as]|m\.?sc|mba|ph\.?\s?d|bachelor\S*|master'?s|associate'?s|degree|diploma|ged|gpa|university|college|school|institute of technology|U)\b(?!\+)/i;
const elsewhere = /\b(?:teams?|combined|collective|collectively|coached|mentored|hired|trained|recruited|supervised|firm|company|agency|whose|clients?|customers?)\b/i;
const statedIn = /\bwith\s+(?:over\s+|more than\s+|nearly\s+|almost\s+)?(\d{1,2})\s*\+?\s*(?:years?|yrs?)\s+in\b()/gi; // "Leader with 13+ years in security".
const stated = /\b(\d{1,2})\s*\+?\s*(?:years?|yrs?)['’]?\s+(?:of\s+)?((?:[\w/&,-]+\s+){0,5}?)experience\b/gi;

export function yearsOf(text, now = new Date()) {
	const thisMonth = now.getFullYear() * 12 + now.getMonth();
	const parts = [{ kind: 'top', lines: [] }]; // Split at the headings.
	for (const line of plainDates(text.replace(/[^\S\n]{4,}/g, '   ').replace(/\n\s*\n/g, '\n')).split('\n')) {
		const kind = headingOf(line);
		if (kind) parts.push({ kind, lines: [] });
		else parts[parts.length - 1].lines.push(line);
	}
	const headed = parts.some(part => part.kind === 'work' || part.kind === 'mixed'), worked = new Set();
	for (const { kind, lines } of parts) {
		if (headed ? kind !== 'work' && kind !== 'mixed' : kind !== 'top') continue;
		const body = lines.join('\n'), dated = line => line.slice(0, 400).search(dates) >= 0;
		const starts = [];
		lines.reduce((at, line) => (starts.push(at), at + line.length + 1), 0);
		let i = 0;
		for (const found of body.matchAll(dates)) {
			while (i + 1 < lines.length && starts[i + 1] <= found.index) i++;
			// Two columns can share a line, with a wide gap between them.
			const at = found.index - starts[i], line = lines[i].slice(Math.max(0, at - 200), at + 200), before = line.slice(0, Math.min(at, 200)), column = before.split(/\s{3,}|\t/).pop(), later = column !== before;
			const around = [column + found[0]].concat(kind === 'work' ? [] : (/\p{L}{3}/u.test(line.replace(found[0], '')) ? [lines[i - 1]] : [lines[i - 1], lines[i + 1]]).filter(near => near && !dated(near)).map(near => near.slice(0, 400)));
			if ((kind !== 'work' || later) && around.some(near => school.test(near))) continue;
			// "Analyzed data from 1995 to 2015" is no job, but "worked there from" is.
			if (/\b(?:from|between|during|covering|spanning)\s+$/i.test(before) && !/^\W*(?:i\s+)?(?:worked|employed|served)\b/i.test(before)) continue;
			const [, nameFrom, numberFrom, yearFrom, nameTo, numberTo, yearTo] = found;
			const monthOf = (name, number) => name ? monthNames.indexOf(name.toLowerCase()) : number ? number - 1 : -1;
			const from = yearFrom * 12 + Math.max(0, monthOf(nameFrom, numberFrom));
			// Without a month, 2016 to 2019 is taken as three years.
			const to = yearTo ? yearTo * 12 + monthOf(nameTo, numberTo) + 1 : thisMonth + 1;
			if (from <= thisMonth && to - from <= 50 * 12) for (let m = from; m < Math.min(to, thisMonth + 1); m++) worked.add(m); // Jobs at the same time count once.
		}
	}
	let years = Math.floor(worked.size / 12), from = worked.size ? 'dates' : '';
	// People sum up their own years at the top. Further down, it is often someone else's.
	const top = parts.filter(part => part.kind === 'top' || part.kind === 'summary').map(part => part.lines.slice(0, 15).join(' ')).join('. ');
	for (const sentence of top.split(/[.!?;•]\s/)) {
		for (const found of [...sentence.matchAll(stated), ...sentence.matchAll(statedIn)]) {
			const others = elsewhere.test(sentence.slice(0, found.index) + ' ' + found[2]) || /^\s+(?:across|among|between)\b/i.test(sentence.slice(found.index + found[0].length));
			if (!others && Number(found[1]) > years && Number(found[1]) <= 60) { years = Number(found[1]); from = 'words'; }
		}
	}
	return from ? { years, from } : {};
}

// The text for feedback, if someone asks for it, without what says how to reach
// them. resume_feedback.go does the same again.
export function withoutContacts(text) {
	return text.slice(0, 20000).replace(/[‐-―−]/g, '-')
		.replace(/[^\s@|,;<>()]{1,64}@[^\s@|,;<>()]{1,190}\.[^\s@|,;<>()]{1,63}/g, '')
		.replace(/\b(?:https?:\/\/|www\.)\S+/gi, '')
		.replace(/\b[a-z0-9-]{1,63}(?:\.[a-z0-9-]{1,63}){0,4}\.[a-z]{2,10}\/\S*/gi, '')
		.replace(/(?:\+?1[ .-]?)?(?:\(\d{3}\)|\b\d{3})[ ./-]{0,3}\d{3}[ ./-]{0,3}\d{4}\b/g, '')
		.replace(/\+\d[\d ().-]{7,18}\d/g, '')
		.replace(/[^\S\n]+/g, ' ').replace(/\s*\n\s*/g, '\n').trim().slice(0, 12000);
}

export async function readResume({ file, text }) {
	const wraps = !file || !/\.docx$/i.test(file.name || ''); // In Word, a line is a whole paragraph.
	text = (file ? await textOf(file) : String(text)).normalize('NFKC').replace(/\r\n?/g, '\n').slice(0, maxText).replace(/[^\S\n]{4,}/g, '   ');
	const { years, from } = yearsOf(text);
	const skills = skillsOf(text);
	return { skills, years, from, text: withoutContacts(text), mentions: mentionsOf(text, skills, wraps) };
}

if (typeof WorkerGlobalScope !== 'undefined') {
	addEventListener('message', event => {
		if (!event.data || !event.data.resume) return;
		readResume(event.data.resume).then(found => postMessage({ found }), err => {
			postMessage({ problem: err instanceof Problem ? err.message : 'This file could not be read. Try pasting the text instead.' });
		});
	}, { once: true });
}
