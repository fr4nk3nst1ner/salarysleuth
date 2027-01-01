// --- How strong matches change over time ---

// Raise this when what counts as a strong match changes, so that the change isn't
// taken for one in the jobs.
var matchRule = 2;
var matchDays = []; // The account's daily counts, oldest first, from profile_matches.go.
var matchesSent = '';

function roleName(group) { var job = mainListing(group.jobs).job; return String(job.title).trim() + ' at ' + String(job.company).trim(); }

// The strong matches as they were at the last visit, in this browser. A visit starts
// when startVisit says so, like the other "since your last visit" figures. A match that
// leaves the list during a visit is kept until the next one, which then tells of it.
function matchVisit(kept, who, strong, groups, began) {
	if (!kept || kept.who !== who || !Array.isArray(kept.now)) kept = { who: who, began: began, before: null, now: [] };
	else if (kept.began !== began) kept = { who: who, began: began, before: kept.now, now: [] };
	var here = {};
	groups.forEach(function(group) { here['=' + group.key] = true; });
	kept.now = strong.map(function(group) { return [group.key, roleName(group).slice(0, 200)]; })
		.concat(kept.now.filter(function(role) { return Array.isArray(role) && !here['=' + role[0]]; })).slice(0, 500);
	return kept;
}

// Roles that were strong matches then, and have left the list since.
function goneMatches(before, groups) {
	var here = {};
	groups.forEach(function(group) { here['=' + group.key] = true; });
	return (before || []).filter(function(role) { return Array.isArray(role) && !here['=' + role[0]]; }).map(function(role) { return String(role[1]); });
}

var matchesKept = { found: null, gone: [] };

function matchChanges() {
	var none = { fresh: [], gone: [] };
	if (viewingSearchResults || !listReady || !profile) return none;
	var found = insightsFor(profile);
	if (matchesKept.found !== found || matchesKept.began !== visitBegan) {
		var visit = null, groups = groupJobs(allJobs);
		try {
			visit = matchVisit(JSON.parse(localStorage.getItem('strong-matches') || 'null'), currentUser || '', found.matches, groups, visitBegan);
			localStorage.setItem('strong-matches', JSON.stringify(visit));
		} catch (err) {}
		matchesKept = { found: found, began: visitBegan, gone: visit ? goneMatches(visit.before, groups) : [] };
	}
	return { fresh: found.matches.filter(isNewGroup), gone: matchesKept.gone };
}

function forgetMatches() {
	matchDays = [];
	matchesSent = '';
	matchesKept = { found: null, gone: [] };
	try { localStorage.removeItem('strong-matches'); } catch (err) {}
}

function localDay(time) {
	var date = new Date(time), two = function(number) { return (number < 10 ? '0' : '') + number; };
	return date.getFullYear() + '-' + two(date.getMonth() + 1) + '-' + two(date.getDate());
}

var loadedDay = localDay(Date.now()); // A page left open past midnight still shows that day's list.

// Keeps today's count with the account: two numbers, and nothing about the jobs.
function recordMatches() {
	if (!isAuthenticated || !profile || profileState !== 'ready' || viewingSearchResults || !listReady || document.getElementById('include-international').checked) return;
	var found = insightsFor(profile), last = matchDays[matchDays.length - 1];
	if (!found.compared || localDay(Date.now()) !== loadedDay) return;
	var today = { day: localDay(Date.now()), strong: found.good, compared: found.compared, rule: matchRule }, body = JSON.stringify(today);
	if (body === matchesSent) return;
	if (matchesSent !== 'edited' && last && last.day === today.day && last.strong === today.strong && last.compared === today.compared && last.rule === today.rule) return;
	matchesSent = body;
	var whose = profile;
	fetch('/api/profile/matches', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: body })
		.then(alertReply).then(function(data) { if (profile === whose) { matchDays = data.matches || []; showInsights(); } })
		.catch(function() {}); // Tried again on the next visit.
}

function dayText(day) { return new Date(day + 'T12:00:00').toLocaleDateString([], { month: 'short', day: 'numeric' }); }

// A line over the days that were counted, broken where the details changed.
function renderMatchDays(days) {
	days = days.slice(-90);
	if (!days.length) return '';
	var first = days[0], last = days[days.length - 1];
	if (days.length === 1) return '<p class="pay-note">Counted each day you visit, since ' + escapeHtml(dayText(first.day)) + '. A chart starts with the second day.</p>';
	var time = function(day) { return Date.parse(day.day + 'T12:00:00Z'); };
	var counts = days.map(function(day) { return Number(day.strong); }), low = Math.min.apply(null, counts), high = Math.max.apply(null, counts);
	// At least a fifth of the count from top to bottom, so a small change looks small.
	var span = Math.max(high - low, Math.ceil(high / 5), 2), from = Math.max(0, Math.floor((low + high - span) / 2)), to = Math.max(high, from + span);
	var x = function(day) { return ((time(day) - time(first)) / (time(last) - time(first)) * 100).toFixed(2); }, y = function(day) { return (100 - (Number(day.strong) - from) / (to - from) * 100).toFixed(2); };
	var path = days.map(function(day, i) { return (i && !day.changed ? 'L' : 'M') + x(day) + ' ' + y(day); }).join(' ');
	return '<p>Strong matches on the days you visited</p><div class="match-chart"><div class="match-scale" aria-hidden="true"><span>' + to + '</span><span>' + from + '</span></div><div class="match-plot" role="img" aria-label="Strong matches went from ' + counts[0] + ' on ' + escapeHtml(dayText(first.day)) + ' to ' + counts[counts.length - 1] + ' on ' + escapeHtml(dayText(last.day)) + '">'
		+ '<svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true"><path d="' + path + '"/></svg>'
		+ days.map(function(day) { return '<i' + (day.changed ? ' class="changed"' : '') + ' style="left:' + x(day) + '%;top:' + y(day) + '%" title="' + escapeHtml(dayText(day.day)) + ': ' + Number(day.strong) + ' of ' + Number(day.compared) + (day.changed ? ', after your details or the matching changed' : '') + '"></i>'; }).join('')
		+ '</div><div class="match-dates" aria-hidden="true"><span>' + escapeHtml(dayText(first.day)) + '</span><span>' + escapeHtml(dayText(last.day)) + '</span></div></div>'
		+ (days.slice(1).some(function(day) { return day.changed; }) ? '<p class="pay-note">A hollow dot is where your details or the way we match changed, so the step there isn\'t from the jobs.</p>' : '');
}

function renderChanges(changes, days, sinceKnown) {
	var names = function(list) {
		return '<ul class="match-names">' + list.slice(0, 5).map(function(name) { return '<li>' + escapeHtml(name) + '</li>'; }).join('') + '</ul>' + (list.length > 5 ? '<p class="pay-note">And ' + (list.length - 5) + ' more.</p>' : '');
	};
	var parts = '';
	if (sinceKnown) {
		parts += changes.fresh.length ? '<p><strong>' + plural(changes.fresh.length, 'new strong match', 'new strong matches') + '</strong> since your last visit. <button type="button" class="link-btn" data-action="new-fits">Show ' + (changes.fresh.length === 1 ? 'it' : 'them') + '</button></p>' + names(changes.fresh.map(roleName))
			: '<p>No new strong matches since your last visit.</p>';
	}
	if (changes.gone.length) parts += '<p><strong>' + changes.gone.length + '</strong> that matched then ' + (changes.gone.length === 1 ? 'is' : 'are') + ' no longer in the list.</p>' + names(changes.gone);
	parts += renderMatchDays(days);
	return parts && '<section class="match-changes"><h3>What changed</h3>' + parts + '</section>';
}
