// --- Custom Search ---

function checkActiveSearch() {
	var sequence = searchRequestSequence;
	fetch('/api/search/status', { credentials: 'same-origin' })
		.then(function(res) { return res.json(); })
		.then(function(data) {
			if (sequence !== searchRequestSequence || (readyList && !data.is_searching)) {
				if (sequence === searchRequestSequence) latestSearchRunID = data.run_id || null;
				return;
			}
			if (data.is_searching) {
				readyList = '';
				listRequest++;
			}
			activeSearchRunID = latestSearchRunID = data.run_id || null;
			if (data.is_searching) {
				rememberClosedSearch(null); // It is open again.
				var btn = document.getElementById('custom-search-btn');
				var btnText = document.getElementById('custom-search-btn-text');
				var cancelBtn = document.getElementById('cancel-search-btn');
				var statusMsg = document.getElementById('search-status-msg');
				var input = document.getElementById('custom-search-input');
				btn.disabled = true;
				btn.classList.add('refreshing');
				btnText.textContent = 'Searching...';
				cancelBtn.classList.remove('hidden');
				statusMsg.style.display = 'block';
				statusMsg.textContent = data.message || ('Searching for: ' + data.query + '...');
				if (data.query) input.value = data.query;
				if (data.international) document.getElementById('include-international').checked = true;

				var partials = data.results || [];
				if (partials.length > 0) {
					showSearchResults(partials, data.query);
				} else {
					var container = document.getElementById('jobs-container');
					container.innerHTML = '<div class="empty-state"><div class="searching-spinner"></div><h2>Searching for "' + escapeHtml(data.query) + '"</h2><p>Search in progress. This page reconnected to the running search.</p></div>';
					document.getElementById('stat-showing').textContent = '0';
					viewingSearchResults = true;
					currentSearchQuery = data.query || '';
					document.getElementById('close-search-results').classList.remove('hidden');
					document.getElementById('filter-exact-match-group').style.display = '';
					toggleSearchFilters(true);
				}

				if (!searchPollingInterval) {
					searchPollingInterval = setInterval(pollSearchStatus, 4000);
				}
			} else if (data.query && !wasSearchClosed(data.run_id)) {
				showSearchCompletion(data, false);
			}
		})
		.catch(function() {});
}

// Lists the daily scan keeps ready open at once. Without one, search instead.
function openReadyList(id, query) {
	if (document.getElementById('custom-search-btn').disabled) {
		showToast('info', 'Search Running', 'Cancel the current search before opening another list.');
		return;
	}
	var request = ++listRequest;
	fetch('/api/lists/' + id, { credentials: 'same-origin' })
		.then(function(res) { return res.ok ? res.json() : { missing: res.status === 404 }; })
		.catch(function() { return {}; })
		.then(function(data) {
			if (request !== listRequest) return;
			if (!data.jobs) {
				// Searches are limited, so a passing problem doesn't start one.
				if (query && data.missing) runPreset(query);
				else { applyFilters(); showToast('info', 'List Unavailable', 'That list is not available right now. Try again in a minute.'); }
				return;
			}
			// A link's own salary filter stays on; a new list otherwise starts without it.
			if (!query && salaryOnlyBeforeSearch === null) salaryOnlyBeforeSearch = false;
			readyList = id;
			countUse('lists');
			linkedSearch = '';
			if (latestSearchRunID) rememberClosedSearch(latestSearchRunID);
			activeSearchRunID = null;
			document.getElementById('custom-search-input').value = data.query;
			document.getElementById('search-status-msg').style.display = 'none';
			document.getElementById('filter-exact-match').checked = false;
			showSearchResults(data.jobs, data.query);
			document.getElementById('results-title').textContent = data.name + ' jobs';
			showInsights(); // It names the list.
			var updated = document.getElementById('results-updated');
			updated.textContent = ' \u00b7 Updated ' + new Date(data.last_updated).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
			updated.style.display = '';
			document.getElementById('filter-exact-match-group').style.display = 'none';
		});
}

function runPreset(query) {
	listRequest++;
	if (!query) {
		document.getElementById('custom-search-input').value = '';
		if (viewingSearchResults) closeSearchResults();
		return;
	}
	if (!document.getElementById('custom-search-btn').disabled) document.getElementById('custom-search-input').value = query;
	runCustomSearch();
}

function runCustomSearch() {
	if (document.getElementById('custom-search-btn').disabled) {
		showToast('info', 'Search Running', 'Cancel the current search before starting another.');
		return;
	}
	var input = document.getElementById('custom-search-input');
	var query = input.value.trim();
	if (query.length < 3) {
		showToast('warning', 'Too Short', 'Search query must be at least 3 characters');
		return;
	}
	linkedSearch = readyList = '';
	listRequest++;
	var sequence = ++searchRequestSequence;
	activeSearchRunID = null;
	if (searchPollingInterval) { clearInterval(searchPollingInterval); searchPollingInterval = null; }
	var btn = document.getElementById('custom-search-btn');
	var btnText = document.getElementById('custom-search-btn-text');
	var cancelBtn = document.getElementById('cancel-search-btn');
	var statusMsg = document.getElementById('search-status-msg');
	btn.disabled = true;
	btn.classList.add('refreshing');
	btnText.textContent = 'Searching...';
	cancelBtn.classList.remove('hidden');
	statusMsg.style.display = 'block';
	statusMsg.textContent = 'Searching for: ' + query + '...';

	var container = document.getElementById('jobs-container');
	container.innerHTML = '<div class="empty-state"><div class="searching-spinner"></div><h2>Searching for "' + escapeHtml(query) + '"</h2><p>Scanning LinkedIn, Greenhouse, Lever and Ashby. This may take a few minutes (5 min timeout).</p></div>';
	document.getElementById('stat-showing').textContent = '0';
	viewingSearchResults = true;
	currentSearchResults = [];
	currentSearchQuery = query;
	lastPartialShown = '';
	showResumeStrip();
	showInsights();
	document.getElementById('close-search-results').classList.remove('hidden');
	document.getElementById('filter-exact-match-group').style.display = '';
	toggleSearchFilters(true);

	fetch('/api/search', {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ query: query, international: document.getElementById('include-international').checked })
	})
	.then(function(res) { return res.json().then(function(d) { return { status: res.status, data: d }; }); })
	.then(function(result) {
		if (sequence !== searchRequestSequence) {
			if (!viewingSearchResults && result.data.run_id) { // Closed while starting.
				latestSearchRunID = result.data.run_id;
				rememberClosedSearch(latestSearchRunID);
			}
			return;
		}
		if (result.data.success && result.data.run_id) {
			activeSearchRunID = latestSearchRunID = result.data.run_id;
			if (!searchPollingInterval) {
				searchPollingInterval = setInterval(pollSearchStatus, 4000);
			}
			if (result.data.cached) setTimeout(pollSearchStatus, 300); // Recent results are ready at once.
		} else {
			searchRefused(result.data.error || result.data.message || 'Search failed');
		}
	})
	.catch(function() {
		if (sequence !== searchRequestSequence) return;
		searchRefused('Connection error. Please try again.');
	});
}

// Go back to the default list and say why, instead of waiting for nothing.
function searchRefused(reason) {
	closeSearchResults();
	var statusMsg = document.getElementById('search-status-msg');
	statusMsg.textContent = reason;
	statusMsg.style.display = 'block';
}

function cancelSearch() {
	var runID = activeSearchRunID, sequence = searchRequestSequence;
	if (!runID) return;
	fetch('/api/search/cancel', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ run_id: runID }) })
		.then(function(res) { return res.json(); })
		.then(function(data) {
			if (sequence !== searchRequestSequence || runID !== activeSearchRunID) return;
			document.getElementById('search-status-msg').textContent = data.success ? 'Canceling search; keeping useful results...' : (data.error || data.message);
			if (!searchPollingInterval) searchPollingInterval = setInterval(pollSearchStatus, 4000);
			pollSearchStatus();
		})
		.catch(function() { showToast('error', 'Error', 'Failed to cancel search'); });
}

function resetSearchUI() {
	var btn = document.getElementById('custom-search-btn');
	var btnText = document.getElementById('custom-search-btn-text');
	var cancelBtn = document.getElementById('cancel-search-btn');
	btn.disabled = false;
	btn.classList.remove('refreshing');
	btnText.textContent = 'Search';
	cancelBtn.classList.add('hidden');
}

// Remember a closed search, so reloading doesn't bring its results back.
function rememberClosedSearch(runID) {
	try { localStorage.setItem('closedSearch', runID || ''); } catch (err) {}
}
function wasSearchClosed(runID) {
	try { return !!runID && localStorage.getItem('closedSearch') === runID; } catch (err) { return false; }
}

function loadSourceHealth() {
	return fetch('/api/admin/sources', { credentials: 'same-origin' })
		.then(alertReply)
		.then(renderSourceHealth)
		.catch(function(err) { showLoadFailure('sources-list', err); });
}

function renderSourceHealth(sources) {
	var labels = { success: 'OK', partial: 'Incomplete', failed: 'Failed', canceled: 'Canceled' };
	var names = Object.keys(sources || {}).sort();
	document.getElementById('sources-list').innerHTML = names.map(function(name) {
		var source = sources[name];
		var ok = source.status === 'success';
		var last = new Date(source.last_success);
		var text = '<strong>' + escapeHtml(name) + '</strong>: <span class="' + (ok ? 'source-ok' : 'source-problem') + '">' + escapeHtml(labels[source.status] || 'Unknown') + '</span>';
		text += last.getFullYear() > 1 ? ', last complete scan ' + escapeHtml(last.toLocaleString()) : ', no complete scan yet';
		if (!ok) text += '. Its saved jobs are kept and may be out of date.';
		var boards = function(removed) {
			return (source.warnings || []).filter(function(w) { return (w.code === 'board_removed') === removed; }).map(function(w) { return w.board; });
		};
		var list = function(title, found) {
			return found.length ? '<details><summary>' + title + ' (' + found.length + ')</summary>' + escapeHtml(found.join(', ')) + '</details>' : '';
		};
		return '<div class="source-row">' + text + list('Company boards not found', boards(false)) + list('Companies no longer scanned, saved jobs kept', boards(true)) + '</div>';
	}).join('') || '<p class="auth-hint">No scan recorded yet.</p>';
}

function scanPresentation(data, kind) {
	var status = data.status || 'unknown';
	var labels = { success: 'Complete', partial: 'Partial', failed: 'Failed', canceled: 'Canceled', unknown: 'Outcome Unavailable' };
	return {
		title: kind + ' ' + (labels[status] || 'Incomplete'),
		type: status === 'success' ? 'success' : (status === 'failed' ? 'error' : 'info'),
		message: data.message || data.source_summary || 'Coverage could not be confirmed; saved jobs retained.'
	};
}

// notify is false when a page load finds a search that had already ended.
function showSearchCompletion(data, notify) {
	if (data.international && !notify) document.getElementById('include-international').checked = true;
	var results = data.results || [];
	var outcome = scanPresentation(data, 'Search');
	var statusMsg = document.getElementById('search-status-msg');
	statusMsg.style.display = 'block';
	statusMsg.textContent = outcome.title + ': ' + results.length + (results.length === 1 ? ' job' : ' jobs') + ' for "' + data.query + '".' + (data.status === 'success' ? '' : ' ' + (data.source_summary || data.error || outcome.message));
	if (data.limited) statusMsg.textContent += ' Showing the first ' + data.limited + ' per site; try a more exact title.';
	if (results.length > 0) {
		showSearchResults(results, data.query);
	} else if (!notify) {
		rememberClosedSearch(data.run_id); // Leave the default jobs in place and say this once.
	} else {
		var title = data.status === 'success' ? 'No results' : outcome.title;
		document.getElementById('jobs-container').innerHTML = '<div class="empty-state"><h2>' + escapeHtml(title) + '</h2><p>' + escapeHtml(data.error || outcome.message) + '</p><p>Try another search or return to default jobs.</p></div>';
	}
	if (notify) showToast(outcome.type, outcome.title, statusMsg.textContent);
}

function pollSearchStatus() {
	var runID = activeSearchRunID, sequence = searchRequestSequence;
	if (!runID) return;
	fetch('/api/search/status?run_id=' + encodeURIComponent(runID), { credentials: 'same-origin' })
		.then(function(res) { return res.json(); })
		.then(function(data) {
			if (sequence !== searchRequestSequence || runID !== activeSearchRunID) return;
			if (data.error && !data.run_id) {
				clearInterval(searchPollingInterval); searchPollingInterval = null;
				resetSearchUI();
				document.getElementById('search-status-msg').textContent = data.error;
				return;
			}
			if (data.run_id !== runID) return;
			var statusMsg = document.getElementById('search-status-msg');
			if (data.is_searching) {
				var failed = Object.keys(data.sources || {}).filter(function(name) { return data.sources[name].status !== 'success'; });
				statusMsg.textContent = data.message + failed.map(function(name) { return ' ' + name + ': ' + data.sources[name].status + '.'; }).join('');
				var partialResults = data.results || [];
				var pc = partialResults.length;
				var shown = pc + '/' + partialResults.filter(function(j) { return postedPay(j.job); }).length;
				if (pc > 0 && shown !== lastPartialShown) {
					lastPartialShown = shown;
					showSearchResults(partialResults, data.query);
				}
				return;
			}
			clearInterval(searchPollingInterval);
			searchPollingInterval = null;
			resetSearchUI();
			showSearchCompletion(data, true);
		})
		.catch(function() {});
}

function showSearchResults(results, query) {
	viewingSearchResults = true;
	currentSearchResults = results;
	currentSearchQuery = query || '';
	document.getElementById('close-search-results').classList.remove('hidden');
	document.getElementById('filter-exact-match-group').style.display = '';
	toggleSearchFilters(true);
	applyFiltersInPlace();
}

function closeSearchResults() {
	listRequest++;
	linkedSearch = readyList = '';
	rememberClosedSearch(latestSearchRunID);
	searchRequestSequence++;
	activeSearchRunID = null;
	if (searchPollingInterval) { clearInterval(searchPollingInterval); searchPollingInterval = null; }
	resetSearchUI();
	viewingSearchResults = false;
	currentSearchResults = [];
	currentSearchQuery = '';
	document.getElementById('close-search-results').classList.add('hidden');
	document.getElementById('search-status-msg').style.display = 'none';
	document.getElementById('filter-exact-match').checked = false;
	document.getElementById('filter-exact-match-group').style.display = 'none';
	toggleSearchFilters(false);
	document.getElementById('filter-category').value = '';
	document.getElementById('filter-cert').value = '';
	applyFilters();
}

var salaryOnlyBeforeSearch = null;
var mainListUpdated = '';

// Category, certification and exclude rules only describe the security list.
function toggleSearchFilters(isSearch) {
	['filter-category', 'filter-cert', 'filter-show-excluded'].forEach(function(id) {
		document.getElementById(id).parentElement.style.display = isSearch ? 'none' : '';
	});
	var salaryOnly = document.getElementById('filter-salary-only');
	if (isSearch && salaryOnlyBeforeSearch === null) {
		// Many postings list no salary, so a new search starts by showing them all.
		salaryOnlyBeforeSearch = salaryOnly.checked;
		salaryOnly.checked = false;
	} else if (!isSearch && salaryOnlyBeforeSearch !== null) {
		salaryOnly.checked = salaryOnlyBeforeSearch;
		salaryOnlyBeforeSearch = null;
	}
	document.getElementById('results-title').textContent = isSearch ? 'Results for "' + currentSearchQuery + '"' : 'Security jobs';
	var updated = document.getElementById('results-updated');
	if (!mainListUpdated) mainListUpdated = updated.textContent;
	updated.textContent = mainListUpdated;
	updated.style.display = isSearch ? 'none' : '';
	showEmailAlertButton();
	document.querySelectorAll('.preset[data-query]').forEach(function(button) {
		button.classList.toggle('active', isSearch ? button.dataset.query.toLowerCase() === currentSearchQuery.toLowerCase() : !button.dataset.query);
	});
}

function clearResultsForUser() {
	resultsCleared = true;
	var container = document.getElementById('jobs-container');
	container.innerHTML = '<div class="empty-state"><h2>List cleared</h2><p>Search for any job above, or choose Restore list to bring these back.</p></div>';
	document.getElementById('stat-showing').textContent = '0';
	document.getElementById('clear-results-btn').classList.add('hidden');
	var restoreBtn = document.getElementById('restore-results-btn');
	if (restoreBtn) restoreBtn.classList.remove('hidden');
}

function restoreResults() {
	resultsCleared = false;
	document.getElementById('clear-results-btn').classList.remove('hidden');
	var restoreBtn = document.getElementById('restore-results-btn');
	if (restoreBtn) restoreBtn.classList.add('hidden');
	applyFilters();
}
