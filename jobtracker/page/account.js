var isAuthenticated = false;
var publicSearch = false, openSignup = false, alertsAllowed = true, emailAlertsOn = false;
var currentUser = null;
var currentRole = null;
var viewingSearchResults = false;
var currentSearchResults = [];
var currentSearchQuery = '';
var resultsCleared = false;
var lastPartialShown = '';
var searchPollingInterval = null;
var activeSearchRunID = null;
var latestSearchRunID = null; // Kept when a newer search fails to start.
var searchRequestSequence = 0;

function checkAuth() {
	fetch('/api/auth/check', { credentials: 'same-origin' })
		.then(function(res) { return res.json(); })
		.then(function(data) {
			isAuthenticated = data.authenticated;
			publicSearch = !!data.public_search;
			openSignup = !!data.open_signup;
			alertsAllowed = data.alerts !== false;
			emailAlertsOn = !!data.email_alerts;
			currentUser = data.username || null;
			currentRole = data.role || null;
			updateAuthUI();
		})
		.catch(function() {
			isAuthenticated = false;
			currentUser = null;
			currentRole = null;
			updateAuthUI();
		});
}

function updateAuthUI() {
	var customSearchPanel = document.getElementById('custom-search-panel');
	var refreshBtn = document.getElementById('refresh-btn');
	var adminPanelBtn = document.getElementById('admin-panel-btn');
	var adminHistoryBtn = document.getElementById('admin-history-btn');
	var historyBtn = document.getElementById('history-btn');
	var savedJobsBtn = document.getElementById('saved-jobs-btn');
	var alertsBtn = document.getElementById('alerts-btn');
	var userInfo = document.getElementById('user-info');
	var userDisplay = document.getElementById('user-display');
	var anonActions = document.getElementById('anon-actions');

	var clearResultsBtn = document.getElementById('clear-results-btn');
	var restoreResultsBtn = document.getElementById('restore-results-btn');
	if (isAuthenticated) {
		customSearchPanel.classList.remove('hidden');
		historyBtn.classList.remove('hidden');
		savedJobsBtn.classList.remove('hidden');
		alertsBtn.classList.toggle('hidden', !alertsAllowed && !emailAlertsOn);
		document.getElementById('telegram-alerts').classList.toggle('hidden', !alertsAllowed);
		document.getElementById('email-alerts').classList.toggle('hidden', !emailAlertsOn);
		showEmailAlertButton();
		if (!resultsCleared) clearResultsBtn.classList.remove('hidden');
		userInfo.style.display = '';
		userDisplay.textContent = currentUser + ' (' + currentRole + ')';
		anonActions.style.display = 'none';
		document.getElementById('anon-search-hint').style.display = 'none';
		loadSavedJobIDs();
		checkActiveSearch();

		if (currentRole === 'admin') {
			refreshBtn.classList.remove('hidden');
			adminPanelBtn.classList.remove('hidden');
			adminHistoryBtn.classList.remove('hidden');
			checkRefreshStatus();
		} else {
			refreshBtn.classList.add('hidden');
			adminPanelBtn.classList.add('hidden');
			adminHistoryBtn.classList.add('hidden');
		}
	} else {
		customSearchPanel.classList.toggle('hidden', !publicSearch);
		document.getElementById('anon-search-text').textContent = (openSignup ? 'or create a free account ' : '')
			+ (publicSearch ? 'to save jobs, keep your searches and run more of them.' : 'to search any job. The security list below is open to everyone.');
		if (publicSearch) checkActiveSearch();
		refreshBtn.classList.add('hidden');
		adminPanelBtn.classList.add('hidden');
		adminHistoryBtn.classList.add('hidden');
		historyBtn.classList.add('hidden');
		savedJobsBtn.classList.add('hidden');
		alertsBtn.classList.add('hidden');
		showEmailAlertButton();
		clearResultsBtn.classList.add('hidden');
		restoreResultsBtn.classList.add('hidden');
		userInfo.style.display = 'none';
		anonActions.style.display = '';
		document.getElementById('anon-search-hint').style.display = '';
	}
}

function login() { window.location.href = '/login'; }

function logout() {
	window.location.href = '/logout';
}
