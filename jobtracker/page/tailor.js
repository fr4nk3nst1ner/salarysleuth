// --- What to change in a resume for a group of jobs ---
// Worked out here from where the resume names each skill. It only points at what
// is there or missing, and never writes a line for anyone.

var resumeMentions = null; // From resume/reader.mjs, until the page is left.

// The reader's answer comes from someone's file, so only what is expected is kept.
function readMentions(list) {
	if (!Array.isArray(list)) return null;
	return list.slice(0, 300).filter(function(m) { return m && typeof m.name === 'string' && Array.isArray(m.written); }).map(function(m) {
		return { name: m.name.slice(0, 60), written: m.written.slice(0, 5).map(function(text) { return String(text).slice(0, 60); }), at: Number(m.at) || 0, used: m.used === null ? null : !!m.used, line: String(m.line || '').slice(0, 230), unsure: !!m.unsure };
	});
}

// The groups of jobs someone can choose, out of those that name skills.
function tailorGroups(wants, kind) {
	var good = wants.filter(function(job) { return job.good; }), kinds = {}, groups = [];
	if (good.length >= 5) groups.push({ id: 'good', name: 'your strong matches', jobs: good });
	if (wants.length >= 5) groups.push({ id: 'all', name: 'every job in this list', jobs: wants });
	wants.forEach(function(job) {
		job.kinds.forEach(function(key) { (kinds['=' + key] = kinds['=' + key] || { id: '=' + key, name: kind.name(key), jobs: [], good: 0 }).jobs.push(job); if (job.good) kinds['=' + key].good++; });
	});
	return groups.concat(Object.keys(kinds).map(function(id) { return kinds[id]; }).filter(function(group) { return group.jobs.length >= 5 && group.jobs.length < wants.length; })
		.sort(function(a, b) { return b.good - a.good || b.jobs.length - a.jobs.length; }).slice(0, 10));
}

// Held, not used, so nobody is asked to show one at work.
var certificates = /^(?:OSCP|CISSP|PMP|Six Sigma|CPA|CFA|SHRM|PHR|BLS|ACLS|PALS|CPR|First aid|CNA|EMT|ServSafe|CDL|OSHA [13]0|EPA 608|Bar admission|Paralegal certificate|Medical assistant certification|(?:RN|LPN|Teaching|Electrician) license)$/;

function tailoring(jobs, mentions, p) {
	var asked = {}, inResume = {}, claimed = {};
	jobs.forEach(function(job) {
		var counted = {};
		job.skills.forEach(function(name) {
			var key = '=' + plainSkill(name);
			if (counted[key]) return;
			counted[key] = true;
			(asked[key] = asked[key] || { name: name, count: 0 }).count++;
		});
	});
	var often = Math.max(2, jobs.length * 0.05), count = function(key) { return asked[key] ? asked[key].count : 0; };
	var byDemand = function(a, b) { return b.count - a.count; };
	var found = mentions.map(function(m) {
		var key = '=' + plainSkill(m.name);
		inResume[key] = true;
		return Object.assign({ key: key, count: count(key) }, m, certificates.test(m.name) ? { used: null, line: '' } : {});
	}).filter(function(m) { return !m.unsure; }).sort(byDemand);
	var wanted = found.filter(function(m) { return m.count >= often; });
	// "LLM" and "LLMs" are as good as each other, and "k8s" and "Kubernetes" are not.
	// Nobody searches for "RN license", which is only our name for it.
	var plain = function(text) { return text.toLowerCase().replace(/[^\p{L}\p{N}+#]/gu, ''); };
	var otherName = function(m) {
		return m.written.length && !/ license$/.test(m.name) && !m.written.some(function(text) {
			var a = plain(text), b = plain(m.name);
			return a.indexOf(b) !== -1 || b.indexOf(a) !== -1 && a.length > 2;
		});
	};
	var mine = [];
	(p && p.skills || []).forEach(function(name) {
		var key = '=' + plainSkill(name);
		if (claimed[key]) return;
		claimed[key] = true;
		if (!inResume[key] && count(key) >= often) mine.push({ name: name, count: count(key) });
	});
	return {
		jobs: jobs.length,
		lead: wanted.filter(function(m) { return m.used !== false; }).slice(0, 6),
		listed: wanted.filter(function(m) { return m.used === false; }).slice(0, 6),
		words: wanted.filter(otherName).slice(0, 6),
		mine: mine.sort(byDemand).slice(0, 6),
		missing: Object.keys(asked).filter(function(key) { return !inResume[key] && !claimed[key] && asked[key].count >= often; }).map(function(key) { return asked[key]; }).sort(byDemand).slice(0, 6),
		quiet: jobs.length < 20 ? [] : found.filter(function(m) { return !m.count; }).slice(0, 10)
	};
}

// The advice as headings and points, for the page and for copying.
function tailorParts(advice) {
	var share = function(item) { return percent(item.count, advice.jobs) + ' ask for it'; };
	var part = function(title, hint, items, more) {
		return { title: title, hint: hint, points: items.map(function(item) { return Object.assign({ name: item.name, share: share(item) }, more ? more(item) : {}); }) };
	};
	var quoted = {};
	return [
		part('Put these first', 'What these jobs ask for most, out of what your resume shows. Name them near the top, and move the lines that show them up within their job.', advice.lead, function(m) {
			if (certificates.test(m.name)) return { note: 'A certificate or license. Put it in your summary or next to your name.' };
			var late = m.at > 0.5 ? 'First named in the lower half of your resume.' : '', first = m.line && quoted['=' + m.line];
			if (first) return { note: ['In the same line as ' + first + '.', late].filter(Boolean).join(' ') };
			quoted['=' + m.line] = m.name;
			return { quote: m.line, note: late };
		}),
		part('Show where you used these', 'Your resume names these, but we didn\'t see them in any line about your work. If you used them in a job, say so there.', advice.listed),
		part('Use the usual name too', 'Some employers search resumes by word. Add the usual name where it is true for you.', advice.words, function(m) { return { note: 'You wrote: ' + m.written.join(', ') }; }),
		part('In your details, not in your resume', 'You told us you have these, but we didn\'t find them in your resume.', advice.mine),
		part('Asked for, and not in your resume', 'Add one only if you have really done it. You will be asked about it.', advice.missing),
		{ title: 'Could take less space', hint: 'We didn\'t see these among the main skills these jobs ask for. Shorten them if you need the room.', points: advice.quiet.map(function(m) { return { name: m.name }; }) }
	].filter(function(part) { return part.points.length; });
}

function renderTailoring(parts) {
	if (!parts.length) return '<p class="auth-hint">These jobs and your resume have too little in common to compare. Try another group.</p>';
	return '<div class="insight-parts">' + parts.map(function(part) {
		var short = part.points.every(function(point) { return !point.share; });
		return '<section><h4>' + escapeHtml(part.title) + '</h4><p class="auth-hint">' + escapeHtml(part.hint) + '</p>' + (short ? '<p class="pay-note">' + escapeHtml(part.points.map(function(point) { return point.name; }).join(', ')) + '</p>'
			: '<ul class="tailor-rows">' + part.points.map(function(point) {
				return '<li><strong>' + escapeHtml(point.name) + '</strong> <span>' + escapeHtml(point.share) + '</span>' + (point.quote ? '<q>' + escapeHtml(point.quote) + '</q>' : '') + (point.note ? '<small>' + escapeHtml(point.note) + '</small>' : '') + '</li>';
			}).join('') + '</ul>') + '</section>';
	}).join('') + '</div>';
}

var tailorShown = null, tailorDrawn = ''; // What is on the page, for copying, and its HTML.

function showTailoring() {
	var box = document.getElementById('tailor'), select = document.getElementById('tailor-for'), p = shownProfile();
	var ready = !document.getElementById('profile-panel').classList.contains('hidden') && p && listsReady();
	box.classList.toggle('hidden', !ready);
	tailorShown = null;
	if (!ready) return;
	var groups = resumeMentions ? tailorGroups(insightsFor(p).wants, insightKind()) : [], html;
	document.getElementById('tailor-choice').classList.toggle('hidden', !groups.length);
	if (!resumeMentions) html = '<p class="auth-hint">Choose your resume above to see this. We don\'t keep it, so it has to be read again on each visit.</p>';
	else if (!groups.length) html = '<p class="auth-hint">Too few jobs in this list name skills. Try another list.</p>';
	else {
		var chosen = groups.find(function(group) { return group.id === select.value; }) || groups[0];
		var options = groups.map(function(group) { return '<option value="' + escapeHtml(group.id) + '">' + escapeHtml(group.name + ' (' + group.jobs.length.toLocaleString('en-US') + ')') + '</option>'; }).join('');
		if (select.dataset.drawn !== options) { select.innerHTML = options; select.dataset.drawn = options; }
		select.value = chosen.id;
		var parts = tailorParts(tailoring(chosen.jobs, resumeMentions, p));
		tailorShown = { name: chosen.name, parts: parts };
		html = renderTailoring(parts);
	}
	document.getElementById('tailor-copy').classList.toggle('hidden', !tailorShown || !tailorShown.parts.length);
	if (html !== tailorDrawn) document.getElementById('tailor-advice').innerHTML = tailorDrawn = html;
}

function tailorText(shown) {
	return 'Resume changes for ' + shown.name + '\n' + shown.parts.map(function(part) {
		return '\n' + part.title + '\n' + part.hint + '\n' + part.points.map(function(point) {
			return '[ ] ' + point.name + (point.share ? ' (' + point.share + ')' : '') + (point.quote ? '\n    "' + point.quote + '"' : '') + (point.note ? '\n    ' + point.note : '');
		}).join('\n');
	}).join('\n') + '\n';
}

function copyTailoring() {
	if (!tailorShown) return;
	var failed = function() { showToast('info', 'Not copied', 'This browser did not allow it. Select the text instead.'); };
	if (!navigator.clipboard) { failed(); return; }
	navigator.clipboard.writeText(tailorText(tailorShown)).then(function() { showToast('success', 'Checklist copied', 'Paste it next to your resume.'); }, failed);
}
