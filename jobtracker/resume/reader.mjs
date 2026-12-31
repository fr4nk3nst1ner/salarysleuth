// Reads a resume in the visitor's browser, in a worker of its own. The server
// sends it with rules that allow no network access, and a worker has no page or
// cookies, so a harmful file has nothing to reach. Only skills from our own list
// and a number of years come back, never the text.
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

export function skillsIn(line) {
	const words = [...line.matchAll(skillWord)].map(found => ({ text: found[0], from: found.index, to: found.index + found[0].length }));
	const joined = (from, to) => words.slice(from + 1, to).every((word, i) => [' ', '-', '/'].includes(line.slice(words[from + i].to, word.from)));
	let sure = [], unsure = [];
	for (let i = 0; i < words.length; i++) {
		const { text, from, to } = words[i];
		let found = false;
		for (let n = Math.min(longestSkill, words.length - i); n > 0 && !found; n--) {
			const name = joined(i, i + n) && skillsByWords.get(words.slice(i, i + n).map(word => word.text.toLowerCase()).join(' '));
			if (name) {
				sure.push({ word: i, name });
				i += n - 1;
				found = true;
			}
		}
		if (!found && Object.hasOwn(wordSkills, text) && listBefore.test(line.slice(Math.max(0, from - 40), from)) && listAfter.test(line.slice(to, to + 40))) unsure.push({ word: i, name: wordSkills[text] });
	}
	if (unsure.length && (sure.length || unsure.length > 1 || languageHint.test(line))) sure = sure.concat(unsure).sort((a, b) => a.word - b.word);
	return sure.map(hit => hit.name);
}

function skillsOf(text) {
	const found = new Set(), lines = text.split('\n').map(line => line.replace(/\s+/g, ' ').trim()).filter(Boolean);
	const ordinary = new Set(Object.values(wordSkills));
	lines.forEach((line, i) => {
		skillsIn(line).forEach(name => found.add(name));
		// A name of several words can start on one line and end on the next.
		const words = 60, next = (lines[i + 1] || '').slice(0, words);
		if (next) skillsIn(line.slice(-words) + ' ' + next).filter(name => !ordinary.has(name)).forEach(name => found.add(name));
	});
	return [...found];
}

// --- Years of work ---

const month = '(?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]{0,6}\\.?,?\\s+|(0?[1-9]|1[0-2])\\s?[/.]\\s?)?';
const dates = new RegExp('(?<![\\d/.-])' + month + '((?:19|20)\\d\\d)\\s*(?:-|–|—|−|to|until|through)\\s*(?:' + month + '((?:19|20)\\d\\d)(?!\\d)|(present|current|now|today|ongoing))', 'gi');
const workHeading = /^(?:(?:work|professional|relevant|related|career|industry|technical|selected|security|military|other|additional|previous|prior|earlier)\s+(?:(?:work|professional|industry)\s+)?)?(?:experience|employment|history|employment history|work history|career history|service)$|^(?:employment|work|career|professional background)$/i;
const otherHeading = /^(?:(?:professional|technical|core|key|relevant|academic|personal|community|open source|selected|additional)\s+)?(?:education|skills|projects?|certifications?|certificates|licenses(?: (?:and|&) certifications?)?|certifications? (?:and|&) \w+|training|volunteer(?:ing)?(?: \w+)?|activities|leadership|publications|awards?|honors|interests|hobbies|references|summary|profile|objective|about(?: me)?|languages|competencies|expertise|tools|coursework|memberships?|affiliations|education (?:and|&) \w+|skills (?:and|&) \w+|talks|speaking|patents|research)$/i;
const stated = /\b(\d{1,2})\s*\+?\s*(?:years?|yrs?)['’]?\s+(?:of\s+)?((?:[\w/&,-]+\s+){0,5}?)experience\b/gi;

export function yearsOf(text, now = new Date()) {
	const months = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'oct', 'nov', 'dec'];
	const thisMonth = now.getFullYear() * 12 + now.getMonth();
	const parts = [{ kind: 'top', text: '' }]; // Split at the headings.
	for (const line of text.split('\n')) {
		const plain = line.replace(/[^\p{L}& ]+/gu, ' ').replace(/\s+/g, ' ').trim();
		const kind = plain.length > 45 || /\d/.test(line) ? '' : workHeading.test(plain) ? 'work' : otherHeading.test(plain) ? 'other' : '';
		if (kind) parts.push({ kind, text: '' });
		else parts[parts.length - 1].text += line + '\n';
	}
	const headed = parts.some(part => part.kind === 'work'), worked = new Set();
	for (const part of parts) {
		if (part.kind !== (headed ? 'work' : 'top')) continue;
		for (const [, nameFrom, numberFrom, yearFrom, nameTo, numberTo, yearTo] of part.text.matchAll(dates)) {
			const monthOf = (name, number) => name ? months.indexOf(name.toLowerCase()) : number ? number - 1 : -1;
			const from = yearFrom * 12 + Math.max(0, monthOf(nameFrom, numberFrom));
			// Without a month, 2016 to 2019 is taken as three years.
			const to = yearTo ? yearTo * 12 + monthOf(nameTo, numberTo) + 1 : thisMonth + 1;
			if (from <= thisMonth && to - from <= 50 * 12) for (let m = from; m < Math.min(to, thisMonth + 1); m++) worked.add(m); // Jobs at the same time count once.
		}
	}
	let years = Math.floor(worked.size / 12), from = worked.size ? 'dates' : '';
	for (const [, count, what] of text.matchAll(stated)) {
		if (!/\b(?:combined|collective|team)\b/i.test(what) && Number(count) > years && Number(count) <= 60) { years = Number(count); from = 'words'; }
	}
	return from ? { years, from } : {};
}

export async function readResume({ file, text }) {
	text = (file ? await textOf(file) : String(text)).normalize('NFKC').replace(/\r\n?/g, '\n').slice(0, maxText);
	const { years, from } = yearsOf(text);
	return { skills: skillsOf(text), years, from };
}

if (typeof WorkerGlobalScope !== 'undefined') {
	addEventListener('message', event => {
		if (!event.data || !event.data.resume) return;
		readResume(event.data.resume).then(found => postMessage({ found }), err => {
			postMessage({ problem: err instanceof Problem ? err.message : 'This file could not be read. Try pasting the text instead.' });
		});
	}, { once: true });
}
