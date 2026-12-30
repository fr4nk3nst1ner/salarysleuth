// --- Search History ---

var lastSavedFilterKey = '';

var historyFailureShown = false;

function saveFilterHistory(resultCount) {
	if (!isAuthenticated) return;
	var filters = {
		category: document.getElementById('filter-category').value,
		level: document.getElementById('filter-level').value,
		certification: document.getElementById('filter-cert').value,
		sort: document.getElementById('filter-sort').value,
		remote_only: document.getElementById('filter-remote').checked,
		show_excluded: document.getElementById('filter-show-excluded').checked,
		salary_only: document.getElementById('filter-salary-only').checked,
		exclude_words: document.getElementById('filter-exclude-words').value.trim(),
		source: document.getElementById('filter-source').value,
		min_pay: document.getElementById('filter-min-pay').value,
		place: document.getElementById('filter-place').value.trim(),
		posted_days: document.getElementById('filter-posted').value,
		max_years: document.getElementById('filter-years').value,
		clearance: document.getElementById('filter-clearance').value,
		visa: document.getElementById('filter-visa').value,
		skills: document.getElementById('filter-skills').value,
		search_text: document.getElementById('search-input') ? document.getElementById('search-input').value.trim() : ''
	};

	var key = JSON.stringify(filters);
	if (key === lastSavedFilterKey) return;
	lastSavedFilterKey = key;

	fetch('/api/history', {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({
			type: 'filter',
			filters: filters,
			result_count: resultCount
		})
	}).then(alertReply).catch(function(err) {
		// Filters change often, so say this once per visit.
		if (historyFailureShown) return;
		historyFailureShown = true;
		alertFailed('Search history not saved', err);
	});
}

function saveCustomSearchHistory(query, resultCount) {
	if (!isAuthenticated) return;
	fetch('/api/history', {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({
			type: 'custom_search',
			query: query,
			result_count: resultCount
		})
	}).catch(function() {});
}

function toggleHistoryPanel() {
	var panel = document.getElementById('history-panel');
	if (panel.classList.contains('hidden')) {
		revealPanel(panel);
		loadHistory();
	} else {
		panel.classList.add('hidden');
	}
}

function toggleAdminHistoryPanel() {
	var panel = document.getElementById('admin-history-panel');
	if (panel.classList.contains('hidden')) {
		revealPanel(panel);
		loadAdminHistoryData();
	} else {
		panel.classList.add('hidden');
	}
}

function loadHistory() {
	fetch('/api/history', { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(data) {
			renderHistory(data.entries || [], 'history-list', false);
		})
		.catch(function(err) {
			showLoadFailure('history-list', err);
		});
}

function loadAdminHistoryData() {
	fetch('/api/admin/history', { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(data) {
			renderAdminHistory(data);
		})
		.catch(function(err) {
			showLoadFailure('admin-history-list', err);
		});
}

function renderHistory(entries, containerId, showUsername) {
	var container = document.getElementById(containerId);
	if (!entries || entries.length === 0) {
		container.innerHTML = '<div class="history-empty">No search history yet. Your searches will appear here.</div>';
		return;
	}

	var html = '';
	entries.forEach(function(entry) {
		html += renderHistoryEntry(entry, showUsername);
	});
	container.innerHTML = html;
}

function renderAdminHistory(allHistory) {
	var container = document.getElementById('admin-history-list');
	if (!allHistory || Object.keys(allHistory).length === 0) {
		container.innerHTML = '<div class="history-empty">No search history from any users.</div>';
		return;
	}

	var html = '';
	Object.keys(allHistory).sort().forEach(function(username) {
		var entries = allHistory[username];
		if (!entries) {
			html += '<div class="admin-history-user">' + escapeHtml(username) + '</div><div class="history-empty">This history file is damaged or unreadable. It was left unchanged.</div>';
			return;
		}
		html += '<div class="admin-history-user">' + escapeHtml(username) + ' (' + entries.length + ' entries)</div>';
		entries.forEach(function(entry) {
			html += renderHistoryEntry(entry, false);
		});
	});
	container.innerHTML = html;
}

function renderHistoryEntry(entry, showUsername) {
	var isCustomSearch = entry.type === 'custom_search';
	var iconClass = isCustomSearch ? 'search-type' : 'filter-type';
	var iconChar = isCustomSearch ? '&#128269;' : '&#9881;';

	var summary = '';
	if (isCustomSearch) {
		summary = 'Searched: <strong>' + escapeHtml(entry.query) + '</strong>';
	} else {
		var parts = [];
		var f = entry.filters || {};
		if (f.category) {
			var catConf = appConfig.Filters && appConfig.Filters.Categories && appConfig.Filters.Categories[f.category];
			parts.push(escapeHtml(catConf && catConf.DisplayName ? catConf.DisplayName : f.category));
		}
		if (f.level) {
			var lvlConf = appConfig.Filters && appConfig.Filters.Levels && appConfig.Filters.Levels[f.level];
			parts.push(escapeHtml(lvlConf && lvlConf.DisplayName ? lvlConf.DisplayName : f.level));
		}
		if (f.certification) {
			var certConf = appConfig.Filters && appConfig.Filters.Certifications && appConfig.Filters.Certifications[f.certification];
			parts.push(escapeHtml(certConf && certConf.DisplayName ? certConf.DisplayName : f.certification));
		}
		if (f.search_text) {
			parts.push('"' + escapeHtml(f.search_text) + '"');
		}
		if (f.place) parts.push(escapeHtml(f.place));
		if (f.min_pay) parts.push('$' + Math.round(Number(f.min_pay) / 1000) + 'k or more');
		if (f.posted_days) parts.push('posted in the last ' + escapeHtml(f.posted_days) + ' days');
		if (f.max_years) parts.push(escapeHtml(f.max_years) + ' years or less');
		if (f.clearance) parts.push(f.clearance === 'only' ? 'Needs a clearance' : 'No clearance needed');
		if (f.skills) parts.push(escapeHtml(f.skills.split(',').join(' and ')));
		if (f.visa) parts.push(f.visa === 'yes' ? 'Sponsors visas' : 'Open to visa holders');
		if (f.source) parts.push(escapeHtml(f.source));
		if (f.exclude_words) parts.push('without ' + escapeHtml(f.exclude_words));
		if (f.remote_only) parts.push('Remote');
		if (f.salary_only) parts.push('With Salary');
		if (f.show_excluded) parts.push('Inc. Excluded');
		summary = parts.length > 0 ? 'Filtered: ' + parts.join(', ') : 'Applied filters';
	}

	var timeStr = formatHistoryTime(entry.timestamp);
	var hasResults = isCustomSearch && entry.results_file && entry.result_count > 0;
	var clickable = hasResults ? ' history-clickable' : '';
	var action = hasResults ? ' data-action="history" data-id="' + escapeHtml(entry.id) + '" data-query="' + escapeHtml(entry.query) + '"' : '';

	return '<div class="history-entry' + clickable + '"' + action + '>' +
		'<div class="history-icon ' + iconClass + '">' + iconChar + '</div>' +
		'<div class="history-details">' +
			'<div class="history-summary">' + summary + '</div>' +
			'<div class="history-meta">' +
				'<span>' + timeStr + '</span>' +
				(hasResults ? '<span class="history-view-hint">Click to view results</span>' : '') +
			'</div>' +
		'</div>' +
		'<div class="history-result-count">' + escapeHtml(entry.result_count) + ' results</div>' +
		(isCustomSearch ? '' : '<button class="history-replay" data-action="replay" data-filters="' + escapeHtml(JSON.stringify(entry.filters || {})) + '">Replay</button>') +
	'</div>';
}

function formatHistoryTime(ts) {
	var d = new Date(ts);
	var now = new Date();
	var diffMs = now - d;
	var diffMins = Math.floor(diffMs / 60000);
	if (diffMins < 1) return 'Just now';
	if (diffMins < 60) return diffMins + 'm ago';
	var diffHrs = Math.floor(diffMins / 60);
	if (diffHrs < 24) return diffHrs + 'h ago';
	var diffDays = Math.floor(diffHrs / 24);
	if (diffDays < 7) return diffDays + 'd ago';
	return d.toLocaleDateString();
}

function replayFilter(filtersJson) {
	var f = JSON.parse(filtersJson);
	document.getElementById('filter-category').value = f.category || '';
	document.getElementById('filter-level').value = f.level || '';
	document.getElementById('filter-cert').value = f.certification || '';
	document.getElementById('filter-sort').value = f.sort || 'newest';
	document.getElementById('filter-remote').checked = !!f.remote_only;
	document.getElementById('filter-show-excluded').checked = !!f.show_excluded;
	document.getElementById('filter-salary-only').checked = !!f.salary_only;
	document.getElementById('filter-exclude-words').value = f.exclude_words || '';
	document.getElementById('filter-source').value = f.source || '';
	document.getElementById('filter-min-pay').value = f.min_pay || '';
	document.getElementById('filter-place').value = f.place || '';
	document.getElementById('filter-posted').value = f.posted_days || '';
	document.getElementById('filter-years').value = f.max_years || '';
	document.getElementById('filter-clearance').value = f.clearance || '';
	document.getElementById('filter-visa').value = f.visa || '';
	document.getElementById('filter-skills').value = f.skills || '';
	document.getElementById('filter-new').checked = false;
	document.getElementById('filter-fit').checked = false;
	checkFitSort();
	var searchInput = document.getElementById('search-input');
	if (searchInput) searchInput.value = f.search_text || '';
	if (viewingSearchResults) closeSearchResults();
	applyFilters();
	document.getElementById('history-panel').classList.add('hidden');
	showToast('success', 'Filters Applied', 'Replayed your saved search filters');
}

function clearHistory() {
	if (!confirm('Clear all your search history?')) return;
	fetch('/api/history/clear', {
		method: 'POST',
		credentials: 'same-origin'
	})
	.then(alertReply)
	.then(function(data) {
		document.getElementById('history-list').innerHTML = '<div class="history-empty">No search history yet. Your searches will appear here.</div>';
		showToast('success', 'History Cleared', 'Your search history has been cleared');
	})
	.catch(function(err) { alertFailed('History not cleared', err); });
}

function loadHistoryResults(entryId, query) {
	showToast('info', 'Loading', 'Loading results for "' + query + '"...');
	fetch('/api/history/results/' + entryId, { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(data) {
			var results = data.results || [];
			if (results.length === 0) {
				showToast('warning', 'No Results', 'No stored results found for this search');
				return;
			}
			document.getElementById('history-panel').classList.add('hidden');
			var statusMsg = document.getElementById('search-status-msg');
			statusMsg.style.display = 'block';
			statusMsg.textContent = 'Showing ' + results.length + ' saved results for "' + query + '" (from history)';
			readyList = '';
			listRequest++;
			showSearchResults(results, query);
			showToast('success', 'Loaded', 'Showing ' + results.length + ' results for "' + query + '"');
		})
		.catch(function(err) { alertFailed('Results not loaded', err); });
}
