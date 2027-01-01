// --- Admin Panel ---

function toggleAdminPanel() {
	var panel = document.getElementById('admin-panel');
	if (panel.classList.contains('hidden')) {
		revealPanel(panel);
		loadAdminData();
	} else {
		panel.classList.add('hidden');
	}
}

function generateToken() {
	var role = document.getElementById('token-role').value;
	var expiry = parseInt(document.getElementById('token-expiry').value);
	fetch('/api/admin/tokens', {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ role: role, expires_in_hours: expiry })
	})
	.then(function(res) { return res.json(); })
	.then(function(data) {
		if (data.token) {
			document.getElementById('token-value').textContent = data.token;
			document.getElementById('generated-token').classList.remove('hidden');
			showToast('success', 'Token Generated', 'Registration token created for ' + role + ' role');
			loadAdminData();
		} else {
			showToast('error', 'Error', data.error || 'Failed to generate token');
		}
	});
}

function copyToken() {
	var t = document.getElementById('token-value').textContent;
	navigator.clipboard.writeText(t).then(function() {
		showToast('success', 'Copied', 'Token copied to clipboard');
	});
}

function loadAdminData() {
	loadSourceHealth();
	fetch('/api/admin/usage', { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(usage) { renderUsage(usage.days || {}, usage.today); renderClaude(usage.claude); renderOllama(usage.ollama); })
		.catch(function(err) { showLoadFailure('usage-list', err); });
	fetch('/api/admin/tokens', { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(tokens) { renderTokens(tokens || []); })
		.catch(function(err) { showLoadFailure('tokens-list', err); });
	fetch('/api/admin/users', { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(users) { renderUsers(users || []); })
		.catch(function(err) { showLoadFailure('users-list', err); });
}

var usageColumns = [['visits', 'Visits'], ['pages', 'Company and pay pages'], ['searches', 'Searches'], ['lists', 'Lists opened'], ['opened', 'Jobs opened'], ['saved', 'Jobs saved'], ['profiles', 'Profiles saved'], ['signups', 'Sign-ups']];

// The last two weeks a day a row, and the last 30 days together.
function renderClaude(claude) {
	document.getElementById('claude-spend').textContent = !claude ? '' : claude.problem ? claude.problem
		: 'Claude this month: $' + Number(claude.spent).toFixed(2) + ' of $' + Number(claude.limit).toFixed(2) + ', ' + Number(claude.calls) + (claude.calls === 1 ? ' request.' : ' requests.');
}

function renderOllama(use) {
	document.getElementById('ollama-use').textContent = !use ? '' : use.problem ? use.problem
		: 'Resume feedback this month: ' + Number(use.requests) + ' of ' + Number(use.limit) + ' requests to Ollama.';
}

function renderUsage(days, today) { // The server's day, as in the totals.
	var c = document.getElementById('usage-list');
	var recent = function(count) {
		var oldest = new Date(Date.parse(today) - count * 86400000).toISOString().slice(0, 10);
		return Object.keys(days).filter(function(day) { return day > oldest; }).sort().reverse();
	};
	var month = recent(30);
	if (!month.length) { c.innerHTML = '<p class="auth-hint">Nothing counted yet.</p>'; return; }
	var row = function(name, counts) {
		return '<tr><td>' + escapeHtml(name) + '</td>' + usageColumns.map(function(column) { return '<td>' + (Number(counts[column[0]]) || 0).toLocaleString() + '</td>'; }).join('') + '</tr>';
	};
	var total = {}, from = {};
	month.forEach(function(day) {
		Object.keys(days[day].counts || {}).forEach(function(name) { total[name] = (total[name] || 0) + days[day].counts[name]; });
		Object.keys(days[day].from || {}).forEach(function(name) { from[name] = (from[name] || 0) + days[day].from[name]; });
	});
	var names = { direct: 'Typed or bookmarked', other: 'Other sites', google: 'Google', bing: 'Bing', duckduckgo: 'DuckDuckGo', yahoo: 'Yahoo', ecosia: 'Ecosia', kagi: 'Kagi', startpage: 'Startpage', qwant: 'Qwant', brave: 'Brave Search' };
	var sources = Object.keys(from).sort(function(a, b) { return from[b] - from[a]; }).map(function(name) { return escapeHtml(names[name] || name) + ' ' + Number(from[name]).toLocaleString(); });
	c.innerHTML = '<table class="admin-table"><thead><tr><th>Day</th>' + usageColumns.map(function(column) { return '<th>' + column[1] + '</th>'; }).join('') + '</tr></thead><tbody>'
		+ row('Last 30 days', total) + recent(14).map(function(day) { return row(day, days[day].counts || {}); }).join('') + '</tbody></table>'
		+ (sources.length ? '<p class="auth-hint">Visits and page views came from: ' + sources.join(', ') + '</p>' : '');
}

function renderTokens(tokens) {
	var c = document.getElementById('tokens-list');
	if (!tokens.length) { c.innerHTML = '<p class="auth-hint">No registration tokens</p>'; return; }
	var h = '<table class="admin-table"><thead><tr><th>Token</th><th>Role</th><th>Created By</th><th>Expires</th><th>Status</th><th></th></tr></thead><tbody>';
	tokens.forEach(function(t) {
		var st = t.used ? '<span class="badge-status-used">Used' + (t.used_by ? ' by ' + escapeHtml(t.used_by) : '') + '</span>'
			: t.expired ? '<span class="badge-status-expired">Expired</span>'
			: '<span class="badge-status-active">Active</span>';
		var rc = t.role === 'admin' ? 'badge-role-admin' : 'badge-role-user';
		h += '<tr><td><code>' + escapeHtml(t.token.substring(0,12)) + '...</code></td>'
			+ '<td><span class="' + rc + '">' + escapeHtml(t.role) + '</span></td>'
			+ '<td>' + escapeHtml(t.created_by) + '</td>'
			+ '<td>' + new Date(t.expires_at).toLocaleDateString() + '</td>'
			+ '<td>' + st + '</td>'
			+ '<td><button class="btn-sm btn-danger" data-action="delete-token" data-id="' + escapeHtml(t.token) + '">Del</button></td></tr>';
	});
	c.innerHTML = h + '</tbody></table>';
}

function renderUsers(users) {
	var c = document.getElementById('users-list');
	if (!users.length) { c.innerHTML = '<p class="auth-hint">No users</p>'; return; }
	var h = '<table class="admin-table"><thead><tr><th>Username</th><th>Role</th><th>Created</th><th>By</th><th></th></tr></thead><tbody>';
	users.forEach(function(u) {
		var rc = u.role === 'admin' ? 'badge-role-admin' : 'badge-role-user';
		var del = u.username === currentUser ? '' : '<button class="btn-sm btn-danger" data-action="delete-user" data-id="' + escapeHtml(u.username) + '">Del</button>';
		var reset = u.role === 'admin' ? '' : '<button class="btn-sm" data-action="reset-user" data-id="' + escapeHtml(u.username) + '">Reset password</button> ';
		h += '<tr><td>' + escapeHtml(u.username) + '</td>'
			+ '<td><span class="' + rc + '">' + escapeHtml(u.role) + '</span></td>'
			+ '<td>' + new Date(u.created_at).toLocaleDateString() + '</td>'
			+ '<td>' + escapeHtml(u.created_by) + '</td>'
			+ '<td>' + reset + del + '</td></tr>';
	});
	c.innerHTML = h + '</tbody></table>';
}

function deleteToken(token) {
	if (!confirm('Delete this registration token?')) return;
	fetch('/api/admin/tokens', { method: 'DELETE', credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ token: token })
	}).then(alertReply).then(function() { showToast('success', 'Deleted', 'Token removed'); loadAdminData(); })
	.catch(function(err) { alertFailed('Token not deleted', err); });
}

function resetUser(username) {
	if (!confirm('Create a password reset link for "' + username + '"? It works once, for 24 hours.')) return;
	fetch('/api/admin/users', { method: 'POST', credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username: username })
	}).then(alertReply).then(function(data) {
		var link = location.origin + '/login?reset=1#' + new URLSearchParams({ user: data.username, reset: data.code });
		var box = document.getElementById('reset-link');
		box.textContent = link;
		box.classList.remove('hidden');
		navigator.clipboard.writeText(link).then(function() { showToast('success', 'Link copied', 'Send it to ' + username + ' privately.'); }).catch(function() {});
	}).catch(function(err) { alertFailed('No link created', err); });
}

function deleteUser(username) {
	if (!confirm('Delete user "' + username + '"?')) return;
	fetch('/api/admin/users', { method: 'DELETE', credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username: username })
	}).then(function(res) { return res.json(); }).then(function(data) {
		if (data.error) { showToast('error', 'Error', data.error); }
		else { showToast('success', 'Deleted', 'User removed'); loadAdminData(); }
	});
}
