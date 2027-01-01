// --- What someone's details say about the jobs in a list ---
// All worked out here in the browser. Nothing is sent anywhere.

// A list as it comes, without the filters, so the figures don't move with them.
function insightJobs() {
	var all = { international: document.getElementById('include-international').checked, excluded: viewingSearchResults };
	return (viewingSearchResults ? currentSearchResults : allJobs).filter(function(j) { return matchesFilters(j, all); });
}

// The usual posted pay of some roles, or null when too few say.
function typicalPay(roles) {
	var row = payRows(roles.map(function(role) { return role.group; }), function() { return ['all']; })[0];
	return row && row.roles >= minPayRoles && row.employers >= minPayCompanies ? { low: row.low, high: row.high } : null;
}

function resumeInsights(jobs, p, keysOf) {
	var has = Object.prototype.hasOwnProperty;
	var roles = groupJobs(jobs).map(function(group) {
		var described = describedListing(group.jobs);
		return { group: group, asks: described ? described.job.details : {}, fit: fitOfRole(group.jobs, p), shown: mainListing(group.jobs) };
	});
	var good = roles.filter(function(role) { return role.fit.good; });
	var naming = roles.filter(function(role) { return (role.asks.skills || []).length; });
	var asked = {}, missing = {}, askedFor = 0, have = 0;
	naming.forEach(function(role) {
		var counted = {};
		role.asks.skills.forEach(function(name) {
			var key = '=' + plainSkill(name);
			if (counted[key]) return;
			counted[key] = true;
			askedFor++;
			asked[key] = (asked[key] || 0) + 1;
			if (p.skillSet[key]) have++;
		});
	});
	// Listings of one role can ask for different things, and any of them may fit.
	roles.forEach(function(role) {
		var counted = {};
		role.group.jobs.forEach(function(j) {
			((j.job.details || {}).skills || []).forEach(function(name) {
				var key = '=' + plainSkill(name);
				if (counted[key] || p.skillSet[key]) return;
				counted[key] = true;
				if (!has.call(missing, key)) missing[key] = { name: name, key: key, roles: [] };
				missing[key].roles.push(role);
			});
		});
	});
	var seen = {}, yours = [];
	(p.skills || []).forEach(function(name) {
		var key = '=' + plainSkill(name);
		if (seen[key]) return;
		seen[key] = true;
		yours.push({ name: name, count: asked[key] || 0 });
	});
	yours.sort(function(a, b) { return b.count - a.count; });
	// What each skill would add, found by adding it. With fewer than three skills, one
	// more also raises what a strong match takes, so every role is compared again.
	var few = Object.keys(p.skillSet).length < 3, gaps = [];
	if ((p.skills || []).length) gaps = Object.keys(missing).map(function(key) { return missing[key]; }).sort(function(a, b) { return b.roles.length - a.roles.length; }).slice(0, 40);
	gaps.forEach(function(gap) {
		var then = Object.assign({}, p, { skills: p.skills.concat(gap.name), skillSet: Object.assign({}, p.skillSet) });
		then.skillSet[gap.key] = true;
		gap.opens = 0;
		(few ? roles : gap.roles).forEach(function(role) { gap.opens += (fitOfRole(role.group.jobs, then).good ? 1 : 0) - (role.fit.good ? 1 : 0); });
	});
	gaps.sort(function(a, b) { return b.opens - a.opens || b.roles.length - a.roles.length; });

	var tally = function(keys) {
		var rows = {};
		roles.forEach(function(role) {
			keys(role.shown).forEach(function(key) {
				if (!has.call(rows, key)) rows[key] = { key: key, good: [], all: 0 };
				rows[key].all++;
				if (role.fit.good) rows[key].good.push(role);
			});
		});
		return Object.keys(rows).map(function(key) { return rows[key]; }).filter(function(row) { return row.good.length; })
			.sort(function(a, b) { return b.good.length - a.good.length || a.all - b.all; });
	};
	var years = p.years === undefined || p.years === null ? [] : roles.filter(function(role) { return role.asks.years > 0; });
	return {
		roles: roles.length, compared: roles.filter(function(role) { return role.fit.named; }).length, good: good.length,
		matches: good.map(function(role) { return role.group; }),
		pay: typicalPay(good), usualPay: typicalPay(roles),
		years: years.length, yearsMet: years.filter(function(role) { return role.asks.years <= p.years; }).length,
		wants: naming.map(function(role) { return { good: role.fit.good, kinds: keysOf(role.shown), skills: role.asks.skills }; }),
		naming: naming.length, skillsAsked: askedFor, skillsHad: have, yours: yours,
		gaps: gaps.filter(function(gap) { return gap.opens > 0; }).slice(0, 6).map(function(gap) { return { name: gap.name, opens: gap.opens, asked: gap.roles.length, pay: typicalPay(gap.roles) }; }),
		kinds: tally(keysOf).slice(0, 6).map(function(row) { return { key: row.key, good: row.good.length, all: row.all, pay: typicalPay(row.good) }; }),
		companies: tally(function(j) { return j.job.company ? [j.job.company.trim()] : []; }).slice(0, 8).map(function(row) { return { key: row.key, good: row.good.length }; })
	};
}

function payText(pay) { return shortPay(pay.low) + ' to ' + shortPay(pay.high); }
function percent(part, whole) { return Math.round(part / whole * 100) + '%'; }
function plural(count, one, many) { return Number(count).toLocaleString('en-US') + ' ' + (count === 1 ? one : many); }

function insightRow(label, width, value, note) {
	return '<li><span class="insight-name">' + label + '</span><span class="insight-bar" aria-hidden="true"><b style="width:' + Math.max(2, Math.round(width * 100)) + '%"></b></span><span class="insight-value">' + escapeHtml(value) + '</span>'
		+ (note ? '<small>' + escapeHtml(note) + '</small>' : '') + '</li>';
}

function renderInsights(found, kind, listName, changes) {
	var tile = function(value, label, note) { return '<div><strong>' + escapeHtml(value) + '</strong><span>' + escapeHtml(label) + '</span>' + (note ? '<small>' + escapeHtml(note) + '</small>' : '') + '</div>'; };
	if (!found.compared) return '<p class="auth-hint">No job in this list says enough to compare with your details. Add skills or years of experience, or open another list.</p>';
	var tiles = tile(found.good.toLocaleString('en-US'), found.good === 1 ? 'strong match' : 'strong matches', 'of ' + found.compared.toLocaleString('en-US') + ' we could compare');
	if (found.pay) tiles += tile(payText(found.pay), 'typical pay of your strong matches', found.usualPay ? 'all jobs here: ' + payText(found.usualPay) : '');
	if (found.skillsAsked && found.yours.length) tiles += tile(percent(found.skillsHad, found.skillsAsked), 'of the skills they ask for, you have', 'across ' + plural(found.naming, 'job', 'jobs'));
	if (found.years) tiles += tile(percent(found.yearsMet, found.years), 'ask for no more years than you have', 'of ' + plural(found.years, 'job that says', 'jobs that say'));
	var parts = changes || '';
	if (found.gaps.length && found.yours.length) {
		var most = found.gaps[0].opens;
		parts += '<section><h3>Skills that would open more jobs</h3><p class="auth-hint">How many more strong matches this one skill would give you. If you already have it, add it.</p><ul class="insight-rows with-action">' + found.gaps.map(function(gap) {
			return insightRow(escapeHtml(gap.name), gap.opens / most, '+' + plural(gap.opens, 'job', 'jobs'), 'Asked for by ' + gap.asked + (gap.pay ? ', which typically pay ' + payText(gap.pay) : ''))
				.replace('</li>', '<button type="button" class="btn-sm" data-action="have-skill" data-id="' + escapeHtml(gap.name) + '" aria-label="I have ' + escapeHtml(gap.name) + '">I have it</button></li>');
		}).join('') + '</ul></section>';
	}
	var wanted = found.yours.filter(function(skill) { return skill.count; });
	if (wanted.length) {
		var rare = found.yours.filter(function(skill) { return skill.count / found.naming < 0.01; }).slice(0, 8);
		parts += '<section><h3>Your skills, by demand</h3><p class="auth-hint">Share of the ' + found.naming.toLocaleString('en-US') + ' jobs naming skills that ask for each. Lead your resume with the top ones.</p><ul class="insight-rows">' + wanted.slice(0, 8).map(function(skill) {
			return insightRow('<button type="button" class="link-btn" data-action="fit-skill" data-id="' + escapeHtml(skill.name) + '">' + escapeHtml(skill.name) + '</button>', skill.count / wanted[0].count, percent(skill.count, found.naming));
		}).join('') + '</ul>' + (rare.length ? '<p class="pay-note">Rarely asked for here: ' + escapeHtml(rare.map(function(skill) { return skill.name; }).join(', ')) + '.</p>' : '') + '</section>';
	}
	if (found.kinds.length > 1) {
		parts += '<section><h3>Where you fit best</h3><p class="auth-hint">Strong matches out of all jobs, by ' + escapeHtml(kind.label) + '.</p><ul class="insight-rows">' + found.kinds.map(function(row) {
			return insightRow('<button type="button" class="link-btn" data-action="fit-kind" data-id="' + escapeHtml(row.key) + '">' + escapeHtml(kind.name(row.key)) + '</button>', row.good / found.kinds[0].good, row.good + ' of ' + row.all, row.pay ? 'Typically pay ' + payText(row.pay) : '');
		}).join('') + '</ul></section>';
	}
	if (found.companies.length) {
		parts += '<section><h3>Companies with the most strong matches</h3><div class="job-tags">' + found.companies.map(function(row) {
			return '<button type="button" class="badge badge-skill" data-action="fit-company" data-id="' + escapeHtml(row.key) + '">' + escapeHtml(row.key) + ' ' + row.good + '</button>';
		}).join('') + '</div></section>';
	}
	return '<p class="insight-scope">Compared with the ' + escapeHtml(listName) + ' list, ' + plural(found.roles, 'job', 'jobs') + '. In a strong match you have three quarters of what the job names, at least three skills among them, and nothing rules you out.</p>'
		+ '<div class="insight-tiles">' + tiles + '</div><div class="insight-parts">' + parts + '</div>';
}

function insightKind() {
	var by = viewingSearchResults ? 'level' : 'category', group = payGroups()[by];
	return { by: by, label: viewingSearchResults ? 'level' : 'specialty', keys: group.keys, name: group.name, field: group.field };
}

var insightsKept = {}; // The last figures, since every filter change draws the page again.

function insightsFor(p) {
	var list = viewingSearchResults ? currentSearchResults : allJobs, international = document.getElementById('include-international').checked;
	if (insightsKept.p !== p || insightsKept.list !== list || insightsKept.international !== international) {
		insightsKept = { p: p, list: list, international: international, found: resumeInsights(insightJobs(), p, insightKind().keys) };
	}
	return insightsKept.found;
}

function listsReady() { return viewingSearchResults || listReady; }

// What the form says now, saved or not.
var draftKept = {}; // The same one until the form changes, so the figures are worked out once.

function shownProfile() {
	if (!profileDraft) return profile;
	var read = readProfileForm().profile || null, key = JSON.stringify(read);
	if (draftKept.key !== key) draftKept = { key: key, profile: readyProfile(read) };
	return draftKept.profile;
}

var insightsDrawn = '';

function showInsights() {
	var box = document.getElementById('insights');
	if (document.getElementById('profile-panel').classList.contains('hidden')) return;
	var p = shownProfile();
	box.classList.toggle('hidden', !p);
	showTailoring();
	if (!p) { box.innerHTML = ''; return; }
	var html = (profileDraft ? '<div class="insight-draft"><span>A preview. Check your details below, and save to keep them and sort your jobs.</span><button type="button" class="btn-sm" onclick="saveProfile()">Save</button></div>' : '')
		+ (listsReady() ? renderInsights(insightsFor(p), insightKind(), document.getElementById('results-title').textContent.replace(/ jobs$/i, ''), profileDraft || viewingSearchResults ? '' : renderChanges(matchChanges(), matchDays, seenBefore > 0)) : '<p class="auth-hint">Loading the jobs...</p>');
	if (html === insightsDrawn && box.innerHTML) return; // Keeps the place of someone using the keyboard.
	insightsDrawn = html;
	box.innerHTML = html;
}

var draftTimer = 0;

function draftChanged() {
	profileDraft = true;
	clearTimeout(draftTimer);
	draftTimer = setTimeout(showInsights, 400);
}

// The line at the top of the page that leads here.
function showResumeStrip() {
	var strip = document.getElementById('resume-strip');
	if (profileState !== 'ready' && profileState !== 'failed') return; // Not here yet.
	var text = '<strong>See which jobs fit you.</strong> Add your resume and the best matches come first. The file is read in your browser and never leaves it.', button = 'Add your resume', more = '';
	if (foundProfile) { text = '<strong>There are details in this browser from before you signed in.</strong>'; button = 'Look at them'; }
	else if (profile && !listsReady()) { text = '<strong>Comparing the jobs with your resume...</strong>'; button = 'Open my resume'; }
	else if (profile && viewingSearchResults && !currentSearchResults.length) { text = '<strong>No jobs in this list to compare with your resume yet.</strong>'; button = 'Open my resume'; }
	else if (profile) {
		var found = insightsFor(profile), fresh = matchChanges().fresh.length;
		text = '<strong>' + plural(found.good, 'job in this list is a strong match', 'jobs in this list are strong matches') + ' for you' + (fresh ? ', ' + fresh + ' new since your last visit' : '') + '.</strong>' + (found.pay ? ' They typically pay ' + payText(found.pay) + '.' : '');
		button = 'My resume and insights';
		if (found.good) more = '<button type="button" class="btn-reset" data-action="show-fits">' + (fresh ? 'Show all' : 'Show them') + '</button>';
		if (fresh) more = '<button type="button" class="btn-reset" data-action="new-fits">Show new</button>' + more;
	}
	strip.innerHTML = '<p>' + text + '</p><div>' + more + '<button type="button" class="btn-sm" data-action="open-resume">' + button + '</button></div>';
}

// Leaves the panel for the jobs behind a figure.
function showFits(field, value, onlyNew) {
	if (profileDraft || !profile) { showToast('info', 'Save your details first', 'Then the list can show these jobs.'); return; }
	if (!document.getElementById('profile-panel').classList.contains('hidden')) closeProfile();
	resetFilters(); // The figures leave the filters out, so the list has to as well.
	document.getElementById('filter-fit').checked = true;
	document.getElementById('filter-new').checked = !!onlyNew;
	if (field) document.getElementById(field).value = value;
	userApplyFilters();
	document.querySelector('.results-bar').scrollIntoView({ block: 'start' });
}

function showFitSkill(name) {
	var found = findSkill(name) || skillCounts(insightJobs()).map(function(skill) { return skill.name; }).find(function(other) { return plainSkill(other) === plainSkill(name); });
	showFits('filter-skills', found || name);
}

function haveSkill(name) {
	var field = document.getElementById('profile-skills'), skills = field.value.split(/[,;\n]/).map(function(skill) { return skill.trim(); }).filter(Boolean);
	if (skills.length >= 60) { showToast('info', 'The list holds 60 skills', 'Remove one from your details to add ' + name + '.'); return; }
	field.value = skills.concat(name).join(', ');
	profileDraft = true;
	document.getElementById('profile-details').open = true;
	showInsights();
	document.querySelector('.insight-draft button').focus({ preventScroll: true }); // The button pressed is gone.
	showToast('info', name + ' added', 'Save your details to keep it.');
}
