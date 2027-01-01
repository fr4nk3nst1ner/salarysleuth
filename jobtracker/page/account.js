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
var listRequest = 0; // Opening anything else drops a ready-made list still loading.

function checkAuth() {
	fetch('/api/auth/check', { credentials: 'same-origin' })
		.then(function(res) { return res.json(); })
		.then(function(data) {
			isAuthenticated = data.authenticated;
			publicSearch = !!data.public_search;
			openSignup = !!data.open_signup;
			alertsAllowed = data.alerts !== false;
			emailAlertsOn = !!data.email_alerts;
			claudeOn = !!data.claude;
			feedbackOn = !!data.feedback;
			currentUser = data.username || null;
			currentRole = data.role || null;
			updateAuthUI();
			loadProfile();
		})
		.catch(function() {
			isAuthenticated = false;
			currentUser = null;
			currentRole = null;
			updateAuthUI();
			loadProfile();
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
	forgetFeedback();
	forgetMatches();
	keepResumeText(''); // The Back button can bring this page back as it was.
	window.location.href = '/logout';
}

function toggleAccountPanel() {
	var panel = document.getElementById('account-panel');
	document.getElementById('account-code').classList.add('hidden');
	document.getElementById('account-password').value = document.getElementById('account-new').value = '';
	if (!panel.classList.contains('hidden')) { panel.classList.add('hidden'); return; }
	revealPanel(panel);
	fetch('/api/account', { credentials: 'same-origin' }).then(alertReply).then(function(account) {
		document.getElementById('account-recovery').textContent = account.has_recovery_code
			? 'You have a recovery code. A new one replaces it.'
			: 'You have no recovery code yet. Without one, only an admin can help you if you lose your password.';
	}).catch(function(err) { document.getElementById('account-recovery').textContent = err.message; });
}

function changeAccount(action) {
	if (action === 'delete' && !confirm('Delete your account, with its saved jobs, notes, profile, history and alerts? This can\'t be undone.')) return;
	fetch('/api/account', {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ action: action, password: document.getElementById('account-password').value, new_password: document.getElementById('account-new').value })
	}).then(alertReply).then(function(data) {
		if (action === 'delete') { forgetFeedback(); forgetMatches(); keepResumeText(''); window.location.href = '/'; return; }
		document.getElementById('account-password').value = document.getElementById('account-new').value = '';
		if (data.recovery_code) {
			document.getElementById('account-recovery').textContent = 'Save this code somewhere safe. It is shown once, and any earlier code has stopped working.';
			document.getElementById('account-code').textContent = data.recovery_code;
			document.getElementById('account-code').classList.remove('hidden');
		}
		if (action === 'password') showToast('success', 'Password changed', 'Other devices were signed out. Save your new recovery code.');
	}).catch(function(err) { alertFailed('Nothing was changed', err); });
}
