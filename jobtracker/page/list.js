// The page comes with the roles it shows first; loadMainList gets the rest.
const firstList = {{FIRST_LIST}};
var allJobs = firstList.jobs, listReady = false, listFailed = false;
const appConfig = {{APP_CONFIG}};

function initFilters() {
	const categorySelect = document.getElementById('filter-category');
	const levelSelect = document.getElementById('filter-level');
	const certSelect = document.getElementById('filter-cert');

	if (appConfig.Filters && appConfig.Filters.Categories) {
		Object.entries(appConfig.Filters.Categories).forEach(function(entry) {
			var id = entry[0], cat = entry[1];
			var opt = document.createElement('option');
			opt.value = id;
			opt.textContent = cat.DisplayName || id;
			categorySelect.appendChild(opt);
		});
	}

	if (appConfig.Filters && appConfig.Filters.Levels) {
		Object.entries(appConfig.Filters.Levels).forEach(function(entry) {
			var id = entry[0], level = entry[1];
			var opt = document.createElement('option');
			opt.value = id;
			opt.textContent = level.DisplayName || id;
			levelSelect.appendChild(opt);
		});
	}

	if (appConfig.Filters && appConfig.Filters.Certifications) {
		Object.entries(appConfig.Filters.Certifications).forEach(function(entry) {
			var id = entry[0], cert = entry[1];
			var opt = document.createElement('option');
			opt.value = id;
			opt.textContent = cert.DisplayName || id;
			certSelect.appendChild(opt);
		});
	}

	var sourceSelect = document.getElementById('filter-source');
	firstList.sources.forEach(function(src) {
		var opt = document.createElement('option');
		opt.value = src;
		opt.textContent = src.charAt(0).toUpperCase() + src.slice(1);
		sourceSelect.appendChild(opt);
	});

	// Best paid first. Jobs that post no pay follow instead of being hidden.
	document.getElementById('filter-sort').value = 'salary_high';
}

function loadMainList(triesLeft) {
	listFailed = false;
	fetch(firstList.address, { credentials: 'same-origin' })
		.then(function(res) { if (!res.ok) throw new Error('HTTP ' + res.status); return res.json(); })
		.then(function(jobs) {
			allJobs = jobs;
			listReady = true;
			listPlaces();
			seenBefore = startVisit(allJobs, Date.now(), cameBackItself);
			if (viewingSearchResults || resultsCleared) return;
			applyFiltersInPlace();
			if (filteredEarly) recordFilters();
		})
		.catch(function(err) {
			if (listReady) throw err; // Not about loading.
			if (triesLeft > 0) { setTimeout(function() { loadMainList(triesLeft - 1); }, 2000); return; }
			listFailed = true;
			if (!viewingSearchResults && !resultsCleared) applyFilters();
		});
}

// Until the whole list is here, only the unfiltered list can be shown.
function showFirstJobs() {
	updateFilterCount();
	rememberFilters();
	listSkills(allJobs);
	document.getElementById('pay-summary').textContent = listFailed ? 'Only part of the list loaded.' : 'Loading jobs...';
	var plain = !filterLink() && !profile && !document.getElementById('filter-new').checked;
	document.getElementById('stat-total').textContent = firstList.total;
	document.getElementById('stat-showing').textContent = plain ? firstList.showing : '\u2026';
	var again = '<p>Only part of the list loaded. <button class="link-btn" data-action="load-list">Try again</button></p>';
	if (plain) renderJobs(groupJobs(allJobs));
	else document.getElementById('jobs-container').innerHTML = '<div class="empty-state">' + (listFailed ? again : '<div class="searching-spinner"></div><h2>Loading jobs...</h2>') + '</div>';
	if (plain && listFailed) document.getElementById('jobs-container').insertAdjacentHTML('beforeend', '<div class="empty-state">' + again + '</div>');
}

// Reloading or going back returns to the same place in the same list. The
// browser can't do that by itself while most of the list is still to come. The
// place is counted from the top of the list, as what is above it can grow.
var movedAlready = false;
['wheel', 'touchmove', 'keydown', 'pointerdown'].forEach(function(name) { window.addEventListener(name, function() { movedAlready = true; }, { passive: true }); });
window.addEventListener('pagehide', function() {
	try { sessionStorage.setItem('place', JSON.stringify({ link: location.hash, list: shownList(), y: intoList() })); } catch (err) {}
});
var leftAt = (function() {
	try {
		var left = JSON.parse(sessionStorage.getItem('place') || 'null');
		var how = performance.getEntriesByType('navigation')[0];
		return left && how && how.type !== 'navigate' && left.link === location.hash ? left : null;
	} catch (err) { return null; }
})();

function shownList() { return viewingSearchResults ? readyList || 'search' : ''; }

function intoList() { return Math.round(-document.getElementById('jobs-container').getBoundingClientRect().top); }

function placeToReturnTo() {
	if (!leftAt || leftAt.list !== shownList()) return 0; // That list may still come.
	var place = movedAlready ? 0 : leftAt.y;
	leftAt = null;
	return place;
}

function applyFiltersInPlace() {
	var place = placeToReturnTo();
	applyFilters(place > 0);
	if (place > 0) window.scrollBy(0, place - intoList());
}

function applyFilters(drawAll) {
	if (!viewingSearchResults && !listReady) { showFirstJobs(); return; }
	var filter = readFilters();
	var sortBy = document.getElementById('filter-sort').value;
	var exactMatch = document.getElementById('filter-exact-match').checked;
	var newOnly = document.getElementById('filter-new').checked && !viewingSearchResults;

	var baseJobs = viewingSearchResults ? currentSearchResults : allJobs;

	baseJobs = baseJobs.filter(function(j) { return filter.international || !j.job.international; });
	document.getElementById('stat-total').textContent = groupJobs(baseJobs).length;
	var filtered = baseJobs.filter(function(j) {
		if (exactMatch && viewingSearchResults && currentSearchQuery) {
			var titleLower = (j.job.title || '').toLowerCase();
			if (titleLower.indexOf(currentSearchQuery.toLowerCase()) === -1) return false;
		}
		return matchesFilters(j, filter);
	});

	filtered.sort(function(a, b) {
		switch(sortBy) {
			case 'salary_high':
				return (b.tags.pay_high || 0) - (a.tags.pay_high || 0) || (b.tags.pay_low || 0) - (a.tags.pay_low || 0);
			case 'salary_low':
				return (a.tags.pay_low || Infinity) - (b.tags.pay_low || Infinity) || 0;
			case 'company':
				return a.job.company.localeCompare(b.job.company);
			default:
				return 0; // Below, by role.
		}
	});

	var groups = groupJobs(filtered);
	if (newOnly) groups = groups.filter(isNewGroup);
	if (profile) {
		groups.forEach(function(group) { group.fit = fitOfRole(group.jobs, profile); });
		try { sessionStorage.setItem('good-fits', document.getElementById('filter-fit').checked ? '1' : ''); } catch (err) {}
		if (document.getElementById('filter-fit').checked) groups = groups.filter(function(group) { return group.fit.good; });
		var top = function(group) { return Math.max.apply(null, group.jobs.map(function(j) { return j.tags.pay_high || 0; })); };
		if (sortBy === 'fit') groups.sort(function(a, b) { return b.fit.score - a.fit.score || top(b) - top(a); });
	}
	if (sortBy === 'newest') {
		// A role is as old as its oldest listing, so a new city doesn't make it new.
		groups.sort(function(a, b) { return (b.posted || dayOf(b.firstSeen)) - (a.posted || dayOf(a.firstSeen)) || b.firstSeen - a.firstSeen; });
	}

	listSkills(baseJobs);
	updateFilterCount();
	showNewCount();
	rememberFilters();
	renderJobs(groups, drawAll === true);
	renderPay(baseJobs, filter);
	showResumeStrip();
	showInsights();
	recordMatches();
	document.getElementById('stat-showing').textContent = groups.length;
}

function updateFilterCount() {
	var on = ['filter-category', 'filter-level', 'filter-cert', 'filter-source', 'filter-min-pay', 'filter-place', 'filter-posted', 'filter-years', 'filter-clearance', 'filter-visa', 'filter-skills', 'filter-exclude-words'].filter(function(id) { return document.getElementById(id).value; }).length
		+ ['filter-remote', 'filter-new', 'filter-salary-only', 'filter-show-excluded', 'filter-exact-match', 'filter-fit'].filter(function(id) { return document.getElementById(id).checked; }).length;
	document.getElementById('filters-toggle').textContent = on ? 'Filters (' + on + ')' : 'Filters';
}

function toggleFilters() {
	var open = document.getElementById('filters-body').classList.toggle('open');
	document.getElementById('filters-toggle').setAttribute('aria-expanded', open);
}

var filterHistoryTimer = null;

var filteredEarly = false; // Before the whole list was here to count.

function userApplyFilters() {
	applyFilters();
	if (viewingSearchResults) return;
	if (listReady) recordFilters(); else filteredEarly = true;
}

function recordFilters() {
	filteredEarly = false;
	var showing = document.getElementById('stat-showing').textContent;
	// Wait until typing stops, so history gets the filter and not every letter.
	clearTimeout(filterHistoryTimer);
	filterHistoryTimer = setTimeout(function() { saveFilterHistory(parseInt(showing) || 0); }, 1000);
}

function postedPay(job) {
	return job.salary_range && job.salary_range !== 'Not Available' ? job.salary_range : '';
}

function internationalChanged() {
	applyFilters();
	if (viewingSearchResults && !document.getElementById('custom-search-btn').disabled && document.getElementById('include-international').checked) {
		var statusMsg = document.getElementById('search-status-msg');
		statusMsg.textContent = 'Press Search to look outside the United States too.';
		statusMsg.style.display = 'block';
	}
}

// Every skill the jobs name, most common first.
function skillCounts(jobs) {
	var counts = {};
	jobs.forEach(function(j) { ((j.job.details || {}).skills || []).forEach(function(skill) { counts[skill] = (counts[skill] || 0) + 1; }); });
	return Object.keys(counts).map(function(name) { return { name: name, count: counts[name] }; }).sort(function(a, b) { return b.count - a.count || a.name.localeCompare(b.name); });
}

var knownSkills = [];

function chosenSkills() {
	return document.getElementById('filter-skills').value.split(',').map(function(skill) { return skill.trim(); }).filter(Boolean);
}

function listSkills(jobs) {
	knownSkills = skillCounts(jobs).map(function(skill) { return skill.name; });
	document.getElementById('skills').innerHTML = knownSkills.map(function(name) { return '<option value="' + escapeHtml(name) + '"></option>'; }).join('');
	var chosen = chosenSkills();
	document.getElementById('skill-chips').innerHTML = chosen.map(function(name) {
		return '<button class="chip on" data-action="drop-skill" data-id="' + escapeHtml(name) + '" aria-label="Stop filtering by ' + escapeHtml(name) + '">' + escapeHtml(name) + ' &times;</button>';
	}).join('');
	document.getElementById('skill-input').parentElement.classList.toggle('hidden', !knownSkills.length && !chosen.length);
}

var maxFilterSkills = 8; // As in filters.go.
var skillNicknames = { postgres: 'postgresql', k8s: 'kubernetes', golang: 'go', node: 'node.js', js: 'javascript', ts: 'typescript', cpp: 'c++' };

// "spark" also finds Apache Spark.
function findSkill(text) {
	text = text.trim().toLowerCase();
	if (Object.prototype.hasOwnProperty.call(skillNicknames, text)) text = skillNicknames[text];
	var like = function(test) { return knownSkills.find(function(name) { return test(name.toLowerCase()); }); };
	return text && (like(function(name) { return name === text; }) || like(function(name) { return name.endsWith(' ' + text); })) || '';
}

function addSkill(text) {
	if (!text.trim()) return;
	var name = findSkill(text), chosen = chosenSkills();
	if (!name && !viewingSearchResults && !listReady) { showToast('info', 'Still loading', 'The rest of the jobs are not here yet. Try again in a moment.'); return; }
	if (!name) { showToast('info', 'Skill not found', 'No job in this list names "' + text.trim() + '".'); return; }
	document.getElementById('skill-input').value = '';
	if (chosen.some(function(skill) { return skill.toLowerCase() === name.toLowerCase(); })) return;
	if (chosen.length >= maxFilterSkills) { showToast('info', 'Enough skills', 'Remove one to add another.'); return; }
	document.getElementById('filter-skills').value = chosen.concat(name).join(',');
	userApplyFilters();
}

function dropSkill(name) {
	document.getElementById('filter-skills').value = chosenSkills().filter(function(skill) { return skill !== name; }).join(',');
	userApplyFilters();
}

// The filters as a link or an email alert keeps them.
function readFilters() {
	var value = function(id) { return document.getElementById(id).value.trim(); };
	var checked = function(id) { return document.getElementById(id).checked; };
	var filter = {
		q: value('search-input'), category: value('filter-category'), level: value('filter-level'), cert: value('filter-cert'),
		source: value('filter-source'), pay: Number(value('filter-min-pay')) || 0, place: value('filter-place'), hide: value('filter-exclude-words'),
		posted: Number(value('filter-posted')) || 0, years: Number(value('filter-years')) || 0, clearance: value('filter-clearance'), visa: value('filter-visa'), skills: value('filter-skills'),
		remote: checked('filter-remote'), salary: checked('filter-salary-only'), excluded: checked('filter-show-excluded'), international: checked('include-international')
	};
	// Category, certification and exclude rules only describe the security list.
	if (viewingSearchResults) { filter.category = filter.cert = ''; filter.excluded = true; }
	return filter;
}

// Email alerts use the same rules in filters.go; change both together.
function matchesFilters(j, f) {
	var title = (j.job.title || '').toLowerCase();
	if (j.job.international && !f.international) return false;
	if (j.tags.is_excluded && !f.excluded) return false;
	if (f.category && j.tags.categories.indexOf(f.category) === -1) return false;
	if (f.cert && j.tags.certifications.indexOf(f.cert) === -1) return false;
	if (f.level && j.tags.level !== f.level) return false;
	if (f.source && j.job.source !== f.source) return false;
	if (f.remote && !j.tags.is_remote) return false;
	if (f.salary && !postedPay(j.job)) return false;
	if (f.pay && !((j.tags.pay_high || 0) >= f.pay)) return false;
	if (f.place && !inPlace(j, f.place)) return false;
	if (f.posted && !((dayOf(Date.now()) - Date.parse(j.job.posted)) / 86400000 <= f.posted)) return false;
	var details = j.job.details || {}, needsClearance = details.clearance === 'active' || details.clearance === 'obtain';
	var skills = (details.skills || []).map(function(skill) { return skill.toLowerCase(); });
	if ((f.skills || '').toLowerCase().split(',').some(function(skill) { return skill.trim() && skills.indexOf(skill.trim()) === -1; })) return false;
	if (f.years && !(details.years > 0 && details.years <= f.years)) return false;
	if (f.clearance === 'hide' && needsClearance) return false;
	if (f.clearance === 'only' && !needsClearance) return false;
	if (f.visa === 'yes' && details.visa !== 'yes') return false;
	if (f.visa === 'hide' && (details.visa === 'no' || details.citizen === 'citizen' || details.citizen === 'person')) return false;
	var hidden = (f.hide || '').split(',').some(function(word) {
		word = word.trim().toLowerCase();
		return word && title.indexOf(word) !== -1;
	});
	if (hidden) return false;
	var text = (f.q || '').trim().toLowerCase();
	return !text || [title, (j.job.company || '').toLowerCase(), (j.job.location || '').toLowerCase()].some(function(part) { return part.indexOf(text) !== -1; });
}

// One card per role: the same company and title in other places joins it.
function groupJobs(jobs) {
	var groups = [], byRole = {};
	jobs.forEach(function(j) {
		var words = function(text) { return String(text || '').toLowerCase().replace(/[^\p{L}\p{N}+#]+/gu, ' ').trim(); };
		var key = words(j.job.company) + '|' + words(j.job.title);
		if (key === '|') key = 'id|' + j.job.id;
		var group = Object.prototype.hasOwnProperty.call(byRole, key) ? byRole[key] : null;
		if (!group) {
			group = byRole[key] = { key: key, jobs: [], firstSeen: Infinity, posted: 0 };
			groups.push(group);
		}
		group.jobs.push(j);
		group.firstSeen = Math.min(group.firstSeen, new Date(j.job.first_seen).getTime() || 0);
		var posted = Date.parse(j.job.posted) || 0;
		if (posted && (!group.posted || posted < group.posted)) group.posted = posted;
	});
	return groups;
}

// The listing whose description stands in for those without one. The same one in
// whatever order the listings come.
function describedListing(jobs) {
	return jobs.reduce(function(best, j) {
		if (!j.job.details || !Object.keys(j.job.details).length) return best;
		return !best || String(j.job.id) < String(best.job.id) ? j : best;
	}, null);
}

// The listing a card shows: one with pay, and the company's own page over LinkedIn.
function mainListing(jobs) {
	var score = function(j) { return (postedPay(j.job) ? 2 : 0) + (j.job.source !== 'linkedin' ? 1 : 0); };
	return jobs.reduce(function(best, j) { return score(j) > score(best) ? j : best; });
}

var stateNames = {{STATE_NAMES}}; // Lower-case name to code.

function stateCode(name) {
	if (Object.prototype.hasOwnProperty.call(stateNames, name)) return stateNames[name];
	return Object.keys(stateNames).some(function(n) { return stateNames[n] === name.toUpperCase(); }) ? name.toUpperCase() : '';
}

// "Texas" and "TX" mean the state. Anything else is looked for in the location.
function inPlace(taggedJob, place) {
	var text = place.trim().toLowerCase().replace(/\s+/g, ' ').replace(/d\.c\./g, 'dc');
	if (/^washington,? dc$/.test(text)) text = 'dc';
	if (!text) return true;
	var states = taggedJob.tags.states || [];
	var state = stateCode(text);
	if (state) return states.indexOf(state) !== -1;
	var location = String(taggedJob.job.location || '').toLowerCase().replace(/d\.c\./g, 'dc');
	if (location.indexOf(text) !== -1) return true;
	var parts = text.split(/\s*,\s*/); // "Austin, TX" also finds "Austin, Texas".
	state = parts.length === 2 ? stateCode(parts[1]) : '';
	return !!state && !!parts[0] && states.indexOf(state) !== -1 && location.indexOf(parts[0]) !== -1;
}

// Suggest the states in the list, then its most common cities.
function listPlaces() {
	var states = {}, cities = {};
	allJobs.forEach(function(j) {
		(j.tags.states || []).forEach(function(code) { states[code] = true; });
		if (j.job.international) return;
		(String(j.job.location || '').match(/[A-Z][A-Za-z. ]+, [A-Z]{2}(?![A-Za-z])/g) || []).forEach(function(city) {
			if ((j.tags.states || []).indexOf(city.slice(-2)) !== -1) cities[city] = (cities[city] || 0) + 1;
		});
	});
	var names = Object.keys(stateNames).filter(function(name) { return states[stateNames[name]]; }).sort().map(function(name) {
		return name.replace(/\b(?!of\b)[a-z]/g, function(letter) { return letter.toUpperCase(); });
	});
	var top = Object.keys(cities).sort(function(a, b) { return cities[b] - cities[a]; }).slice(0, 60).sort();
	document.getElementById('places').innerHTML = names.concat(top).map(function(name) { return '<option value="' + escapeHtml(name) + '"></option>'; }).join('');
}

// Newest job this browser had seen before this visit; 0 on a first visit.
var visitBegan = 0; // When this visit started.
var cameBackItself = reloadedItself();
var seenBefore = startVisit([], Date.now(), cameBackItself); // Again with the whole list, once it is here.

// The page reloads itself every few minutes; that isn't someone visiting.
function reloadedItself() {
	try {
		var itself = sessionStorage.getItem('reloading') === '1';
		sessionStorage.removeItem('reloading');
		return itself;
	} catch (err) { return false; }
}

function startVisit(jobs, now, automatic) {
	try {
		var visit = JSON.parse(localStorage.getItem('visit') || 'null') || {};
		visitBegan = visit.began || 0;
		if (automatic) return visit.since || 0;
		// Coming back within half an hour is still the same visit.
		var isNew = now - (visit.at || 0) > 30 * 60000;
		var since = isNew ? visit.latest || 0 : visit.since || 0;
		var latest = jobs.reduce(function(max, j) { return Math.max(max, new Date(j.job.first_seen).getTime() || 0); }, visit.latest || 0);
		if (isNew) visitBegan = now;
		localStorage.setItem('visit', JSON.stringify({ at: now, began: visitBegan, since: since, latest: latest }));
		if (isNew) countUse('visits', lastActive ? '' : cameFrom()); // A tab left open came from nowhere.
		return since;
	} catch (err) { return 0; }
}

// Someone returning to a tab left open starts a new visit too.
var lastActive = Date.now();
function noteActivity() {
	if (!listReady || Date.now() - lastActive < 60000) return;
	lastActive = Date.now();
	var began = visitBegan, since = startVisit(allJobs, lastActive);
	if (since === seenBefore) {
		if (began !== visitBegan) { showResumeStrip(); showInsights(); } // Jobs may have left.
		return;
	}
	seenBefore = since;
	if (!viewingSearchResults && !resultsCleared) applyFilters();
}
['pointermove', 'keydown', 'touchstart'].forEach(function(name) { document.addEventListener(name, noteActivity, { passive: true }); });

function isNewGroup(group) {
	return seenBefore > 0 && group.firstSeen > seenBefore;
}

function showNewCount() {
	var line = document.getElementById('results-new');
	var show = seenBefore > 0 && !viewingSearchResults;
	document.getElementById('filter-new-group').style.display = show ? '' : 'none';
	if (!show) { line.textContent = ''; return; }
	var international = document.getElementById('include-international').checked;
	var count = groupJobs(allJobs.filter(function(j) { return !j.tags.is_excluded && (international || !j.job.international); })).filter(isNewGroup).length;
	line.innerHTML = ' &middot; ' + (count ? '<button class="link-btn" data-action="show-new">' + count + ' new since your last visit</button>' : 'Nothing new since your last visit');
}

// Filters live after the # in the address, so a link brings them back and
// the server never sees them.
var linkFields = {
	q: 'search-input', category: 'filter-category', level: 'filter-level', cert: 'filter-cert', source: 'filter-source',
	pay: 'filter-min-pay', place: 'filter-place', hide: 'filter-exclude-words', sort: 'filter-sort',
	posted: 'filter-posted', years: 'filter-years', clearance: 'filter-clearance', visa: 'filter-visa', skills: 'filter-skills',
	remote: 'filter-remote', salary: 'filter-salary-only', excluded: 'filter-show-excluded', international: 'include-international'
};
var readyList = ''; // The ready-made list being shown, such as software.
var linkedSearch = ''; // A job title from a link, until someone searches.

function filterLink() {
	var parts = new URLSearchParams();
	var search = viewingSearchResults ? currentSearchQuery : linkedSearch;
	if (viewingSearchResults && readyList) parts.set('list', readyList);
	else if (search) parts.set('job', search);
	Object.keys(linkFields).forEach(function(name) {
		var field = document.getElementById(linkFields[name]);
		var value = field.type === 'checkbox' ? (field.checked ? '1' : '') : field.value.trim();
		if (value && !(name === 'sort' && (value === 'salary_high' || value === 'fit'))) // Fit means nothing to someone else.
			 parts.set(name, value);
	});
	return parts.toString();
}

function rememberFilters() {
	var link = filterLink();
	if (link === location.hash.slice(1)) return;
	// Browsers refuse very frequent changes; the next one catches up.
	try { history.replaceState(null, '', location.pathname + location.search + (link ? '#' + link : '')); } catch (err) {}
}

function openLink() {
	var parts = new URLSearchParams(location.hash.slice(1));
	Object.keys(linkFields).forEach(function(name) {
		var field = document.getElementById(linkFields[name]);
		var value = (parts.get(name) || '').slice(0, name === 'skills' ? 1000 : 200);
		if (field.type === 'checkbox') { field.checked = value === '1'; return; }
		field.value = value || (name === 'sort' ? 'salary_high' : '');
		if (field.tagName === 'SELECT' && field.selectedIndex < 0) field.value = name === 'sort' ? 'salary_high' : ''; // No such choice.
	});
	// Searching takes minutes and is limited, so leave starting it to the person.
	var list = parts.get('list');
	if (/^[a-z]+$/.test(list || '') && list !== readyList) setTimeout(function() { openReadyList(list, ''); }, 0); // Once the page is set up.
	linkedSearch = (parts.get('job') || '').trim().slice(0, 100);
	if (linkedSearch) {
		document.getElementById('custom-search-input').value = linkedSearch;
		var statusMsg = document.getElementById('search-status-msg');
		statusMsg.textContent = 'Press Search to look for "' + linkedSearch + '".';
		statusMsg.style.display = 'block';
	}
	if (filterLink().replace(/^job=[^&]*&?/, '')) document.getElementById('filters-body').classList.add('open');
}

function copyLink() {
	rememberFilters();
	var failed = function() { showToast('info', 'Copy the address', 'The address bar holds a link to this list.'); };
	if (!navigator.clipboard) { failed(); return; }
	navigator.clipboard.writeText(location.href).then(function() {
		showToast('success', 'Link copied', 'It opens this list with the same filters.');
	}, failed);
}

// An address a feed reader can follow for new jobs that match the filters.
function copyFeed() {
	if (viewingSearchResults && !readyList) { showToast('info', 'No feed for this search', 'Feeds follow the ready-made lists. Open one of them first.'); return; }
	var parts = new URLSearchParams(filterLink());
	['sort', 'job'].forEach(function(name) { parts.delete(name); });
	var link = location.origin + '/feed.xml' + (parts.toString() ? '?' + parts.toString() : '');
	var show = function() { showToast('info', 'Your feed address', link); };
	if (!navigator.clipboard) { show(); return; }
	navigator.clipboard.writeText(link).then(function() {
		showToast('success', 'Feed address copied', 'Add it to a feed reader to get new jobs that match these filters. It covers company job boards, not LinkedIn.');
	}, show);
}

// The first cards are drawn at once and the rest between other work, so that
// typing in a filter stays quick in a long list.
var firstCards = 24, moreCards = 80; // The first as in main_list.go.
var lastCard = null, firstDrawn = '', drawing = 0;

function renderJobs(groups, drawAll) {
	var container = document.getElementById('jobs-container');

	if (groups.length === 0) {
		container.innerHTML = '<div class="empty-state"><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1"><rect x="2" y="7" width="20" height="14" rx="2" ry="2"></rect><path d="M16 21V5a2 2 0 0 0-2-2h-4a2 2 0 0 0-2 2v16"></path></svg><h2>No jobs match your filters</h2><p>Try adjusting the filters above</p></div>';
		return;
	}

	var cards = function(from, to) { return groups.slice(from, to).map(renderJobCard).join(''); };
	// For someone further down, a shorter list would move what they are reading.
	var drawn = intoList() > 0 ? Math.max(firstCards, container.children.length) : firstCards;
	var first = cards(0, drawn);
	// The same first cards stay, with anything opened in them.
	if (first !== firstDrawn || !lastCard || lastCard !== container.lastElementChild || container.children.length > drawn) container.innerHTML = first;
	firstDrawn = first;
	lastCard = container.lastElementChild;
	var mine = ++drawing;
	var more = function(count) {
		// Something else has been drawn since, here or by a search.
		if (mine !== drawing || lastCard !== container.lastElementChild) return;
		container.insertAdjacentHTML('beforeend', cards(drawn, drawn + count));
		drawn += count;
		lastCard = container.lastElementChild;
		if (drawn < groups.length) setTimeout(function() { more(moreCards); }, 16);
	};
	if (drawAll) more(groups.length);
	else if (drawn < groups.length) setTimeout(function() { more(moreCards); }, 16);
}

var savedJobIDs = {};

// List each place of a role, with its own link, and its pay where that differs.
function renderPlaces(jobs) {
	if (jobs.length < 2) return '';
	var pays = {};
	jobs.forEach(function(j) { pays[postedPay(j.job)] = true; });
	var differs = Object.keys(pays).filter(Boolean).length > 1;
	var sorted = jobs.slice().sort(function(a, b) { return String(a.job.location).localeCompare(String(b.job.location)); });
	return '<details class="job-places"><summary>' + jobs.length + ' listings' + (differs ? ', pay varies' : '') + '</summary><ul>' + sorted.map(function(j) {
		return '<li><a ' + jobLinkAttributes(j.job.url) + ' target="_blank" rel="noopener noreferrer">' + escapeHtml(j.job.location || 'Location not listed') + '</a>' +
			(differs && postedPay(j.job) ? ' ' + escapeHtml(postedPay(j.job)) : '') + '</li>';
	}).join('') + '</ul></details>';
}

// What the description asks for, as badges and a short list.
function renderDetails(jobs, main) {
	var listing = main.job.details ? main : describedListing(jobs);
	var details = listing ? listing.job.details : {};
	var badges = [
		details.years ? details.years + '+ years' : '',
		{ active: 'Clearance required', obtain: 'Must be able to get a clearance', helpful: 'Clearance helps' }[details.clearance] || '',
		{ citizen: 'US citizens only', person: 'US citizens and green card holders', export: 'US citizen, green card or export authorization' }[details.citizen] || '',
		{ yes: 'Sponsors visas', no: 'No visa sponsorship' }[details.visa] || ''
	].filter(Boolean).map(function(text) { return '<span class="badge badge-ask">' + escapeHtml(text) + '</span>'; }).join('');
	var skills = details.skills || [], shown = 6;
	badges += skills.slice(0, shown).map(function(name) {
		return '<button class="badge badge-skill" data-action="skill" data-id="' + escapeHtml(name) + '" title="Show only jobs that name ' + escapeHtml(name) + '">' + escapeHtml(name) + '</button>';
	}).join('');
	if (skills.length > shown) badges += '<span class="badge" title="' + escapeHtml(skills.slice(shown).join(', ')) + '">+' + (skills.length - shown) + '</span>';
	var needs = (details.needs || []).map(function(need) { return '<li>' + escapeHtml(need) + '</li>'; }).join('');
	return { badges: badges, needs: needs ? '<details class="job-places job-needs"><summary>What they ask for</summary><ul>' + needs + '</ul></details>' : '' };
}

// The visitor's calendar day at a time, written like a posting date: as midnight UTC.
function dayOf(time) {
	var date = new Date(time);
	return Date.UTC(date.getFullYear(), date.getMonth(), date.getDate());
}

// How long ago a day was, roughly.
function timeAgo(day) {
	var days = Math.max(0, Math.round((dayOf(Date.now()) - day) / 86400000));
	var some = function(count, unit) { return count + ' ' + unit + (count === 1 ? '' : 's') + ' ago'; };
	if (days < 2) return days ? 'yesterday' : 'today';
	if (days < 14) return some(days, 'day');
	if (days < 60) return some(Math.floor(days / 7), 'week');
	if (days < 730) return some(Math.floor(days / 30), 'month');
	return some(Math.floor(days / 365), 'year');
}

// What earlier scans saw of the job (job_past.go).
function renderPast(past) {
	past = past || {};
	var times = function(count) { return count > 1 ? ' ' + Number(count) + ' times' : ''; };
	var badge = function(text, title) { return '<span class="badge badge-past" title="' + escapeHtml(title) + '">' + escapeHtml(text) + '</span>'; };
	var was = past.pay_was ? 'It was ' + past.pay_was + ' before the last change.' : '';
	return (past.again ? badge('Posted again' + times(past.again), 'The company took this role down and posted it anew. It was first posted on ' + past.since + '.') : '') +
		(past.raised ? badge('Pay raised' + times(past.raised), was) : '') +
		(past.lowered ? badge('Pay lowered' + times(past.lowered), was) : '');
}

// How the pay compares with US jobs of the same level (pay_rank.go).
function payContext(tags) {
	var rank = Number(tags.pay_rank);
	if (!rank) return '';
	var name = function(kind, id) { var found = ((appConfig.Filters || {})[kind] || {})[id]; return found && found.DisplayName || id; };
	var label = rank >= 90 ? 'Top 10% pay' : rank >= 75 ? 'Top 25% pay' : rank >= 25 ? 'Typical pay' : 'Lower pay than most';
	var group = name('Levels', tags.level) + (tags.pay_group ? ', ' + name('Categories', tags.pay_group) : '');
	var how = 'The middle of this range, compared with US pay posted by ' + Number(tags.pay_employers) + ' other employers (' + group + '). Pay differs a lot by place.';
	return '<span class="pay-context' + (rank >= 75 ? ' high' : '') + '" title="' + escapeHtml(how) + '">' + label + ' <small>for similar US jobs</small></span>';
}

function renderJobCard(group) {
	var taggedJob = mainListing(group.jobs);
	var job = taggedJob.job;
	var tags = taggedJob.tags;

	var days = Math.floor((Date.now() - group.firstSeen) / 86400000);
	var isNew = seenBefore ? isNewGroup(group) : !days;
	var age = [];
	if (isNew && !viewingSearchResults) age.push('New');
	if (group.posted) age.push('Posted ' + timeAgo(group.posted));
	else if (!viewingSearchResults && !isNew && days >= 0 && days < 3650) age.push('Seen ' + timeAgo(dayOf(group.firstSeen)));
	var ageHTML = age.length ? '<span class="job-age' + (age[0] === 'New' ? ' new' : '') + '">' + age.join(' · ') + '</span>' : '';
	// The exclude rules describe the security list, not a search for another job.
	var isExcluded = tags.is_excluded && !viewingSearchResults;
	// Saving any listing of a role marks its card, and the star removes that one.
	var savedListing = group.jobs.find(function(j) { return savedJobIDs[j.job.id]; });
	var isSaved = !!savedListing;
	var saveJob = (savedListing || taggedJob).job;

	var tagsHTML = '';
	tags.categories.forEach(function(cat) {
		var catConfig = appConfig.Filters && appConfig.Filters.Categories && appConfig.Filters.Categories[cat];
		tagsHTML += '<span class="badge badge-category">' + escapeHtml(catConfig && catConfig.DisplayName ? catConfig.DisplayName : cat) + '</span>';
	});

	if (tags.level) {
		var levelConfig = appConfig.Filters && appConfig.Filters.Levels && appConfig.Filters.Levels[tags.level];
		tagsHTML += '<span class="badge badge-level">' + escapeHtml(levelConfig && levelConfig.DisplayName ? levelConfig.DisplayName : tags.level) + '</span>';
	}

	tags.certifications.forEach(function(cert) {
		var certConfig = appConfig.Filters && appConfig.Filters.Certifications && appConfig.Filters.Certifications[cert];
		tagsHTML += '<span class="badge badge-cert">' + escapeHtml(certConfig && certConfig.DisplayName ? certConfig.DisplayName : cert) + '</span>';
	});

	if (tags.is_remote) {
		tagsHTML += '<span class="badge badge-remote">Remote</span>';
	}

	if (isExcluded) {
		tagsHTML += '<span class="badge badge-excluded">' + escapeHtml(tags.exclude_reason) + '</span>';
	}

	tagsHTML += renderPast(tags.past);
	var asks = renderDetails(group.jobs, taggedJob);
	tagsHTML += asks.badges;

	var salaryHTML = '';
	var posted = postedPay(job);
	salaryHTML = '<div class="salary-info">';
	if (posted) {
		salaryHTML += '<span class="salary-badge posting">' + escapeHtml(posted) + ' <small>posted</small></span>' + payContext(tags);
	}
	var levelsUrl = 'https://www.levels.fyi/companies/' + encodeURIComponent(job.company.toLowerCase().trim().replace(/\s+/g, '-')) + '/salaries/';
	var levelsLink = '<a href="' + escapeHtml(levelsUrl) + '" target="_blank" rel="noopener" class="levels-link">';
	salaryHTML += '<span class="salary-badge"><small>' + levelsLink + 'Check Levels.fyi</a></small></span>';
	salaryHTML += '</div>';

	var cardClass = 'job-card' + (isExcluded ? ' excluded' : '');

	var saveDataAttr = 'data-jobid="' + escapeHtml(saveJob.id) + '" '
		+ 'data-company="' + escapeHtml(saveJob.company) + '" '
		+ 'data-title="' + escapeHtml(saveJob.title) + '" '
		+ 'data-location="' + escapeHtml(saveJob.location) + '" '
		+ 'data-url="' + escapeHtml(safeJobURL(saveJob.url)) + '" '
		+ 'data-source="' + escapeHtml(saveJob.source) + '" '
		+ 'data-salary="' + escapeHtml(postedPay(saveJob)) + '"'
		+ (saveJob.international ? ' data-international="1"' : '');

	var saveBtn = isAuthenticated
		? '<button class="save-btn' + (isSaved ? ' saved' : '') + '" id="save-btn-' + escapeHtml(saveJob.id) + '" data-action="save" ' + saveDataAttr + '>'
			+ saveLabel(saveJob.id)
			+ '</button>'
		: '';

	return '<article class="' + cardClass + '">' +
		'<div class="job-header">' +
			'<h2 class="company-name">' + (/^\/company\/[a-z0-9-]+$/.test(tags.company_page || '') ? '<a href="' + tags.company_page + '">' + escapeHtml(job.company) + '</a>' : escapeHtml(job.company)) + '</h2>' +
			ageHTML +
		'</div>' +
		'<h3 class="job-title">' + escapeHtml(job.title) + '</h3>' +
		'<div class="job-meta">' +
			'<span><svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 10c0 7-9 13-9 13s-9-6-9-13a9 9 0 0 1 18 0z"/><circle cx="12" cy="10" r="3"/></svg> ' + escapeHtml(job.location) + '</span>' +
			'<span class="job-source"><svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg> ' + escapeHtml(job.source) + '</span>' +
		'</div>' +
		renderPlaces(group.jobs) +
		salaryHTML +
		renderFit(group.fit) +
		'<div class="job-tags">' + tagsHTML + '</div>' +
		asks.needs +
		'<div class="job-actions">' +
			'<a ' + jobLinkAttributes(job.url) + ' target="_blank" rel="noopener noreferrer" class="apply-btn">' +
				'Apply ' +
				'<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><line x1="7" y1="17" x2="17" y2="7"/><polyline points="7 7 17 7 17 17"/></svg>' +
			'</a>' +
			saveBtn +
		'</div>' +
	'</article>';
}
