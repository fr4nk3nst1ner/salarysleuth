// --- What the visitor brings, compared with what each job asks for ---

var profile = null; // As in profile.go. Signed out, it stays in this browser.

function readyProfile(data) {
	if (!data) return null;
	var skills = {};
	(data.skills || []).forEach(function(skill) { skills['=' + plainSkill(skill)] = true; });
	return Object.assign({}, data, { skillSet: skills });
}

// "k8s" is Kubernetes, and "Spark" is Apache Spark.
function plainSkill(name) {
	name = String(name).trim().toLowerCase();
	if (Object.prototype.hasOwnProperty.call(skillNicknames, name)) name = skillNicknames[name];
	return name.replace(/^(?:apache|microsoft|hashicorp) /, '');
}

// How a job compares: only with what it says, and nothing it leaves open counts
// against anyone. A stop is something the person can't meet at all.
function fitOf(taggedJob, details, p) {
	var met = 0, named = 0, missing = [], gaps = [], stops = [], score = 0;
	var check = function(ok, stop) {
		named++;
		if (ok) met++; else stops.push(stop);
	};
	var skills = details.skills || [];
	if ((p.skills || []).length && skills.length) {
		missing = skills.filter(function(skill) { return !p.skillSet['=' + plainSkill(skill)]; });
		named += skills.length;
		met += skills.length - missing.length;
		score += 60 * (skills.length - missing.length + 0.5) / (skills.length + 1); // 7 of 8 says more than 1 of 1.
	} else score += 20;
	if (details.years && p.years !== undefined && p.years !== null) {
		named++;
		if (p.years >= details.years) { met++; score += 15; }
		else { gaps.push('Asks for ' + details.years + '+ years'); score -= Math.min(30, 10 * (details.years - p.years)); }
	}
	if (details.clearance === 'active' && p.clearance) check(p.clearance === 'active', 'Needs a clearance now');
	if (details.clearance === 'helpful' && p.clearance === 'active') score += 5;
	if (p.permission) {
		if (details.clearance === 'obtain') check(p.permission === 'citizen' || p.clearance === 'active', 'Needs someone who can get a clearance');
		if (details.citizen === 'citizen') check(p.permission === 'citizen', 'US citizens only');
		if (details.citizen === 'person') check(p.permission !== 'visa', 'US citizens and green card holders only');
		if (p.permission === 'visa' && details.visa) check(details.visa === 'yes', 'No visa sponsorship');
	}
	if ((p.places || []).length || p.remote) {
		if (p.remote && taggedJob.tags.is_remote || (p.places || []).some(function(place) { return inPlace(taggedJob, place); })) score += 15;
		else { gaps.push('Not in your places'); score -= 30; }
	}
	if (p.pay && taggedJob.tags.pay_high && !taggedJob.job.international) {
		if (taggedJob.tags.pay_high >= p.pay) score += 10;
		else { gaps.push('Pays less than you want'); score -= 25; }
	}
	return {
		met: met, named: named, missing: missing, gaps: gaps, stops: stops, score: score - 1000 * stops.length,
		good: named > 0 && !stops.length && !gaps.length && met * 2 >= named
	};
}

// A role fits as well as its best listing. Listings can leave the description to
// another one, as the card does.
function fitOfRole(jobs, p) {
	var described = jobs.find(function(j) { return j.job.details; });
	return jobs.map(function(j) { return fitOf(j, j.job.details || (described ? described.job.details : {}), p); })
		.reduce(function(best, fit) { return fit.score > best.score ? fit : best; });
}

function renderFit(fit) {
	if (!fit) return '';
	var parts = fit.stops.concat(fit.gaps);
	if (fit.missing.length) parts.push('Missing: ' + fit.missing.slice(0, 4).join(', ') + (fit.missing.length > 4 ? ' and ' + (fit.missing.length - 4) + ' more' : ''));
	if (!fit.named && !parts.length) return '';
	return '<p class="job-fit' + (fit.good ? ' good' : '') + '">' + (fit.named ? '<strong>You match ' + Number(fit.met) + ' of ' + Number(fit.named) + '</strong> ' + (fit.named === 1 ? 'thing' : 'things') + ' it names. ' : '') + escapeHtml(parts.join('. ')) + (parts.length ? '.' : '') + '</p>';
}

function useProfile(data, chosen) {
	profile = readyProfile(data);
	var sort = document.getElementById('filter-sort'), option = sort.querySelector('[value=fit]');
	option.hidden = option.disabled = !profile;
	document.getElementById('filter-fit-group').style.display = profile ? '' : 'none';
	if (!profile) document.getElementById('filter-fit').checked = false;
	if (profile && (chosen || !new URLSearchParams(location.hash.slice(1)).get('sort') && keptSort() === 'fit')) sort.value = 'fit';
	else if (!profile && (sort.value === 'fit' || sort.selectedIndex < 0)) sort.value = 'salary_high';
	document.getElementById('profile-btn').textContent = profile ? 'Your profile' : 'Find what fits me';
	applyFilters();
}

function keptSort() { try { return localStorage.getItem('sort'); } catch (err) { return ''; } }

function keepSort() {
	try { localStorage.setItem('sort', document.getElementById('filter-sort').value); } catch (err) {}
}

function localProfile(data) {
	try {
		if (data === undefined) return JSON.parse(localStorage.getItem('profile') || 'null');
		if (data) localStorage.setItem('profile', JSON.stringify(data)); else localStorage.removeItem('profile');
	} catch (err) {}
	return null;
}

function loadProfile() {
	if (!isAuthenticated) { var kept = localProfile(); if (kept) useProfile(kept); return; }
	fetch('/api/profile', { credentials: 'same-origin' }).then(alertReply).then(function(data) {
		var found = data.profile || localProfile(); // One made before signing up still works.
		if (found) useProfile(found);
	}).catch(function(err) { alertFailed('Your profile is unavailable', err); });
}

function toggleProfile() {
	var panel = document.getElementById('profile-panel');
	if (!panel.classList.contains('hidden')) { panel.classList.add('hidden'); return; }
	var p = profile || {};
	document.getElementById('profile-years').value = p.years === undefined || p.years === null ? '' : p.years;
	document.getElementById('profile-skills').value = (p.skills || []).join(', ');
	document.getElementById('profile-clearance').value = p.clearance || '';
	document.getElementById('profile-permission').value = p.permission || '';
	document.getElementById('profile-places').value = (p.places || []).join('; ');
	document.getElementById('profile-remote').checked = !!p.remote;
	document.getElementById('profile-pay').value = p.pay ? p.pay.toLocaleString('en-US') : '';
	document.getElementById('profile-where').textContent = isAuthenticated ? 'Saved to your account. Only you can see it.' : 'Saved in this browser only, and never sent to us. Sign in to keep it with your account.';
	document.getElementById('profile-delete').classList.toggle('hidden', !profile);
	revealPanel(panel);
}

function readProfileForm() {
	var value = function(id) { return document.getElementById('profile-' + id).value.trim(); };
	var list = function(text, breaks) { return text.split(breaks).map(function(part) { return part.trim(); }).filter(Boolean); };
	var years = value('years'), pay = readAmount(value('pay'));
	if (years && !(/^\d+$/.test(years) && years <= 60)) return { problem: 'Write years of experience as a whole number.' };
	if (isNaN(pay) || pay && pay < 1000) return { problem: 'Write the pay as a yearly amount, e.g. 150k.' };
	var made = {
		skills: list(value('skills'), /[,;\n]/).slice(0, 60), clearance: value('clearance'), permission: value('permission'),
		places: list(value('places'), /[;\n]/).slice(0, 10), remote: document.getElementById('profile-remote').checked, pay: pay
	};
	if (years) made.years = Number(years);
	if (!years && !made.skills.length && !made.clearance && !made.permission && !made.places.length && !made.remote && !pay) return { problem: 'Fill in at least one thing.' };
	return { profile: made };
}

function saveProfile() {
	var read = readProfileForm();
	if (read.problem) { showToast('error', 'Profile not saved', read.problem); return; }
	var done = function(saved) {
		document.getElementById('profile-panel').classList.add('hidden');
		useProfile(saved, true);
		keepSort();
		showToast('success', 'Profile saved', 'Jobs that fit best now come first.');
	};
	if (!isAuthenticated) { localProfile(read.profile); done(read.profile); return; }
	fetch('/api/profile', {
		method: 'PUT', credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(read.profile)
	}).then(alertReply).then(function(data) { localProfile(null); done(data.profile); })
		.catch(function(err) { alertFailed('Profile not saved', err); });
}

function deleteProfile() {
	var done = function() {
		localProfile(null);
		document.getElementById('profile-panel').classList.add('hidden');
		useProfile(null);
		showToast('info', 'Profile deleted', 'Jobs are in their usual order again.');
	};
	if (!isAuthenticated) { done(); return; }
	fetch('/api/profile', { method: 'DELETE', credentials: 'same-origin' }).then(alertReply).then(done)
		.catch(function(err) { alertFailed('Profile not deleted', err); });
}
