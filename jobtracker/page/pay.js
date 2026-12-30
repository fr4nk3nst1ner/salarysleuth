// --- Typical pay --- (pay_history.go records the same figures; change both.)

var minPayRoles = 5; // Fewer say more about one employer than about the job.
var minPayCompanies = 3; // One employer posting everywhere isn't a market.
var payBy = 'category';

function median(numbers) {
	var sorted = numbers.slice().sort(function(a, b) { return a - b; }), middle = sorted.length >> 1;
	return sorted.length % 2 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2;
}

// Yearly pay in US dollars; other currencies can't be compared with it.
function dollarPay(j) {
	return !j.job.international && j.tags.pay_low > 0 && j.tags.pay_high > 0 && !/[£€]|\b(?:CA|C|AU|A)\$|\b(?:CAD|AUD|EUR|GBP|CHF|SGD)\b/.test(j.job.salary_range);
}

// Each role counts once in a row, however many places list it.
function payRows(groups, keysOf) {
	var rows = {};
	groups.forEach(function(group) {
		var counted = {};
		group.jobs.filter(dollarPay).forEach(function(j) {
			keysOf(j).forEach(function(key) {
				if (Object.prototype.hasOwnProperty.call(counted, key)) return;
				counted[key] = true;
				if (!Object.prototype.hasOwnProperty.call(rows, key)) rows[key] = { key: key, low: [], high: [], employers: {} };
				rows[key].low.push(j.tags.pay_low);
				rows[key].high.push(j.tags.pay_high);
				rows[key].employers['=' + String(j.job.company).trim().toLowerCase()] = true;
			});
		});
	});
	return Object.keys(rows).map(function(key) {
		var row = rows[key];
		return { key: key, roles: row.low.length, employers: Object.keys(row.employers).length, low: median(row.low), high: median(row.high) };
	});
}

function shortPay(amount) { return '$' + Math.round(amount / 1000) + 'k'; }

function payGroups() {
	var name = function(kind, id) {
		var found = ((appConfig.Filters || {})[kind] || {})[id];
		return found && found.DisplayName || id;
	};
	return {
		category: { field: 'filter-category', keys: function(j) { return j.tags.categories || []; }, name: function(id) { return name('Categories', id); } },
		level: { field: 'filter-level', keys: function(j) { return j.tags.level ? [j.tags.level] : []; }, name: function(id) { return name('Levels', id); } },
		state: { field: 'filter-place', keys: function(j) { return j.tags.states || []; }, name: function(code) {
			var full = Object.keys(stateNames).find(function(n) { return stateNames[n] === code && n.length > 2; }) || code;
			return full.replace(/\b(?!of\b)[a-z]/g, function(letter) { return letter.toUpperCase(); });
		} },
		company: { field: 'search-input', keys: function(j) { return j.job.company ? [j.job.company.trim()] : []; }, name: function(company) { return company; } }
	};
}

function togglePay() {
	var hidden = document.getElementById('pay-panel').classList.toggle('hidden');
	document.getElementById('pay-btn').setAttribute('aria-expanded', !hidden);
	if (!hidden) applyFilters();
}

function showPayBy(by) {
	payBy = by;
	applyFilters();
}

function renderPay(jobs, filter) {
	if (document.getElementById('pay-panel').classList.contains('hidden')) return;
	// Leaving out lower pay would make typical pay look higher than it is.
	var all = Object.assign({}, filter, { pay: 0, salary: false });
	var groups = groupJobs(jobs.filter(function(j) { return matchesFilters(j, all); }));
	var by = viewingSearchResults && payBy === 'category' ? 'level' : payBy;
	document.querySelectorAll('#pay-by button').forEach(function(button) {
		button.classList.toggle('hidden', viewingSearchResults && button.dataset.id === 'category');
		button.setAttribute('aria-pressed', button.dataset.id === by);
	});
	renderSkillDemand(groups);
	var total = payRows(groups, function() { return ['all']; })[0];
	var summary = document.getElementById('pay-summary'), table = document.getElementById('pay-table');
	if (!total || total.roles < minPayRoles) {
		summary.textContent = 'Too few of these jobs post pay to say what is typical. Try fewer filters.';
		table.innerHTML = '';
		return;
	}
	summary.innerHTML = '<strong>' + shortPay(total.low) + ' to ' + shortPay(total.high) + '</strong> is the typical posted range, from ' + total.roles + ' of ' + groups.length + ' US jobs in this list.'
		+ (filter.pay || filter.salary ? ' Your pay filters are left out here.' : '');

	var group = payGroups()[by];
	var rows = payRows(groups, group.keys).filter(function(row) { return row.roles >= minPayRoles && (by === 'company' || row.employers >= minPayCompanies); });
	rows.sort(function(a, b) { return b.low + b.high - a.low - a.high; });
	if (!rows.length) { table.innerHTML = '<p class="auth-hint">No group has ' + minPayRoles + ' jobs with pay from ' + minPayCompanies + ' employers.</p>'; return; }
	var step = 50000;
	var from = Math.floor(Math.min.apply(null, rows.map(function(r) { return r.low; })) / step) * step;
	var to = Math.max(from + step, Math.ceil(Math.max.apply(null, rows.map(function(r) { return r.high; })) / step) * step);
	var at = function(amount) { return (amount - from) / (to - from) * 100; };
	var tickStep = step * Math.ceil((to - from) / step / 5), ticks = '', lines = '';
	for (var tick = from; tick <= to; tick += tickStep) {
		ticks += '<span style="left:' + at(tick) + '%">' + shortPay(tick) + '</span>';
		lines += '<i style="left:' + at(tick) + '%"></i>';
	}
	table.innerHTML = '<table class="pay-table"><thead><tr><th scope="col">' + escapeHtml({ category: 'Specialty', level: 'Level', state: 'State', company: 'Company' }[by]) + '</th>'
		+ '<th scope="col" class="pay-scale" aria-label="Range"><div>' + ticks + '</div></th><th scope="col">Typical range</th><th scope="col">Jobs</th>' + (by === 'company' ? '' : '<th scope="col" class="pay-employers">Employers</th>') + '</tr></thead><tbody>'
		+ rows.map(function(row) {
			var name = escapeHtml(group.name(row.key)), range = shortPay(row.low) + ' - ' + shortPay(row.high);
			return '<tr><th scope="row"><button data-action="pay-filter" data-id="' + escapeHtml(row.key) + '" title="Show only these jobs">' + name + '</button></th>'
				+ '<td class="pay-bar" title="' + name + ': ' + range + ', ' + row.roles + ' jobs"><div>' + lines + '<b style="left:' + at(row.low) + '%;width:' + Math.max(at(row.high) - at(row.low), 1) + '%"></b></div></td>'
				+ '<td>' + range + '</td><td>' + row.roles + '</td>' + (by === 'company' ? '' : '<td class="pay-employers">' + row.employers + '</td>') + '</tr>';
		}).join('') + '</tbody></table>';
}

// The skills these jobs ask for most, of those that name any.
function renderSkillDemand(groups) {
	var naming = groups.map(function(group) { return group.jobs.find(function(j) { return ((j.job.details || {}).skills || []).length; }); }).filter(Boolean);
	var top = naming.length < 20 ? [] : skillCounts(naming).slice(0, 12);
	document.getElementById('pay-skills').innerHTML = !top.length ? '' : '<h3>Most asked-for skills</h3><div class="job-tags">' + top.map(function(skill) {
		return '<button class="badge badge-skill" data-action="skill" data-id="' + escapeHtml(skill.name) + '" title="Show only these jobs">' + escapeHtml(skill.name) + ' ' + Math.round(skill.count / naming.length * 100) + '%</button>';
	}).join('') + '</div><p class="pay-note">Share of the ' + naming.length + ' jobs here whose description names skills.</p>';
}

function filterByPayRow(key) {
	var by = document.querySelector('#pay-by [aria-pressed=true]').dataset.id, group = payGroups()[by];
	document.getElementById(group.field).value = by === 'state' ? group.name(key) : key;
	// The chosen group would be the only row, so compare something else in it.
	payBy = by === 'level' ? 'state' : 'level';
	userApplyFilters();
}
