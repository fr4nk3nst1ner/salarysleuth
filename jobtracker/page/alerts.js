// --- Alerts & Schedules ---

function toggleAlertsPanel() {
	var panel = document.getElementById('alerts-panel');
	if (panel.classList.contains('hidden')) {
		revealPanel(panel);
		if (emailAlertsOn) loadEmailAlerts();
		if (alertsAllowed) loadAlertsConfig();
	} else {
		panel.classList.add('hidden');
	}
}

// Alerts cover the lists that are scanned daily; a search is not.
function showEmailAlertButton() {
	document.getElementById('email-alert-btn').classList.toggle('hidden', !isAuthenticated || !emailAlertsOn || (viewingSearchResults && !readyList));
}

function callEmailAlerts(method, body) {
	return fetch('/api/alerts/email', {
		method: method,
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: body ? JSON.stringify(body) : undefined
	}).then(alertReply).then(function(data) { renderEmailAlerts(data); return data; });
}

function loadEmailAlerts() {
	callEmailAlerts('GET').catch(function(err) { showLoadFailure('email-alerts-list', err); });
}

function addEmailAlert() {
	callEmailAlerts('POST', { filter: readFilters(), list: viewingSearchResults ? readyList : '' }).then(function(data) {
		if (data.email && data.address || data.channels.length) { showToast('success', 'Alert added', 'New matches are sent at most once a day.'); return; }
		revealPanel(document.getElementById('alerts-panel'));
		if (alertsAllowed) loadAlertsConfig();
		showToast('info', 'Alert added', 'Choose where to get it to start.');
	}).catch(function(err) { alertFailed('Alert not added', err); });
}

function addDiscord() {
	var field = document.getElementById('discord-webhook');
	callEmailAlerts('POST', { discord: field.value.trim() || 'none' }).then(function() {
		field.value = '';
		showToast('success', 'Discord added', 'A test message is in your channel.');
	}).catch(function(err) { alertFailed('Discord not added', err); });
}

function pushSupported() { return 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window; }

function keyBytes(text) {
	var raw = atob(text.replace(/-/g, '+').replace(/_/g, '/'));
	return Uint8Array.from(raw, function(c) { return c.charCodeAt(0); });
}

function sameBytes(a, b) {
	a = new Uint8Array(a || []);
	return a.length === b.length && a.every(function(byte, i) { return byte === b[i]; });
}

function addBrowserAlerts() {
	if (!pushSupported()) {
		showToast('info', 'Not available here', 'This browser has no notifications for websites. On an iPhone, add this site to your home screen and open it from there.');
		return;
	}
	Notification.requestPermission().then(function(answer) {
		if (answer !== 'granted') throw new Error('Notifications are blocked for this site in your browser settings.');
		return navigator.serviceWorker.register('/worker.js');
	}).then(function() { return navigator.serviceWorker.ready; }).then(function(worker) {
		var key = keyBytes(pushPublicKey);
		return worker.pushManager.getSubscription().then(function(old) {
			// Another account may use it here too, so only one this site can't use anymore is replaced.
			if (old && sameBytes(old.options.applicationServerKey, key)) return { push: old.endpoint };
			return Promise.resolve(old && old.unsubscribe()).then(function() {
				return worker.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
			}).then(function(added) { return { push: added.endpoint, replaces: old ? old.endpoint : '' }; });
		});
	}).then(function(body) {
		return callEmailAlerts('POST', body);
	}).then(function() {
		showToast('success', 'Browser added', 'Your alerts will show up here.');
	}).catch(function(err) { alertFailed('Browser not added', err); });
}

function deleteChannel(id) {
	callEmailAlerts('DELETE', { channel: id }).catch(function(err) { alertFailed('Not removed', err); });
}

function sendEmailCode() {
	callEmailAlerts('POST', { address: document.getElementById('email-address').value.trim() }).then(function(data) {
		document.getElementById('email-code').focus();
		showToast('info', 'Code sent', 'Enter the code sent to ' + data.pending + '.');
	}).catch(function(err) { alertFailed('Code not sent', err); });
}

function confirmEmailCode() {
	var code = document.getElementById('email-code').value.trim();
	if (!code) { showToast('warning', 'No code', 'Enter the code from the email.'); return; }
	callEmailAlerts('POST', { code: code }).then(function(data) {
		document.getElementById('email-code').value = '';
		document.getElementById('email-address').value = '';
		showToast('success', 'Address confirmed', 'Alerts go to ' + data.address + '.');
	}).catch(function(err) { alertFailed('Address not confirmed', err); });
}

function deleteEmailAlert(id) {
	callEmailAlerts('DELETE', { id: id }).catch(function(err) { alertFailed('Alert not removed', err); });
}

var pushPublicKey = '';

function renderEmailAlerts(data) {
	var alerts = data.alerts || [], channels = data.channels || [];
	pushPublicKey = data.push_key || '';
	document.getElementById('email-status').textContent = !alerts.length ? 'Get new jobs that match your filters, at most once a day.'
		: data.email && data.address || channels.length ? 'New matches are sent at most once a day.' : 'Your alerts start once you choose where to get them.';
	document.getElementById('email-setup').classList.toggle('hidden', !data.email);
	document.getElementById('push-btn').classList.toggle('hidden', !pushPublicKey);
	document.getElementById('email-code-row').classList.toggle('hidden', !data.pending);
	document.getElementById('email-code').setAttribute('aria-label', 'Code sent to ' + (data.pending || 'your address'));
	document.getElementById('email-address').placeholder = data.address ? 'Change address' : 'you@example.com';
	document.getElementById('channels-list').innerHTML = (data.address ? '<div class="email-alert"><span>Email to ' + escapeHtml(data.address) + '</span></div>' : '') + channels.map(function(channel) {
		var added = new Date(channel.created_at).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
		return '<div class="email-alert"><span>' + (channel.kind === 'discord' ? 'Discord channel' : 'Browser') + ', added ' + escapeHtml(added) + (channel.failing ? ' (last message failed)' : '') + '</span>' +
			'<button class="btn-sm btn-danger" data-action="delete-channel" data-id="' + escapeHtml(channel.id) + '">Remove</button></div>';
	}).join('');
	document.getElementById('email-alerts-list').innerHTML = alerts.map(function(alert) {
		return '<div class="email-alert"><span>' + escapeHtml(alert.name) + '</span>' +
			'<button class="btn-sm btn-danger" data-action="delete-email-alert" data-id="' + escapeHtml(alert.id) + '">Remove</button></div>';
	}).join('') || '<p style="color:var(--text-secondary);font-size:0.85rem">No alerts yet. Set the filters above a list, then choose Alert me to new ones.</p>';
}

function loadAlertsConfig() {
	fetch('/api/alerts/config', { credentials: 'same-origin' })
		.then(function(res) { return res.json().then(function(data) {
			if (!res.ok || data.error) { throw new Error(data.error || 'Cannot load alert settings'); }
			return data;
		}); })
		.then(function(data) {
			var tg = data.telegram || {};
			var status = document.getElementById('tg-status');
			if (tg.verified) {
				status.textContent = '✅ Verified & Active';
				status.style.color = 'var(--accent-primary)';
			} else if (tg.has_token) {
				status.textContent = '⚠️ Not verified — send a test message';
				status.style.color = 'var(--warning)';
			} else {
				status.textContent = '';
			}
			if (tg.has_token) {
				document.getElementById('tg-bot-token').placeholder = '••••••• (saved — enter new to change)';
			}
			if (tg.has_chatid) {
				document.getElementById('tg-chat-id').placeholder = '••••••• (saved — enter new to change)';
			}
			renderSchedules(data.schedules || []);
		})
		.catch(function(err) {
			document.getElementById('tg-status').textContent = err.message || 'Cannot load alert settings';
			showToast('error', 'Settings unavailable', err.message || 'Cannot load alert settings');
		});
}

function saveTelegramConfig() {
	var token = document.getElementById('tg-bot-token').value.trim();
	var chatId = document.getElementById('tg-chat-id').value.trim();
	if (!token && !chatId) {
		showToast('warning', 'Missing Info', 'Enter at least a bot token or chat ID');
		return;
	}
	var body = { enabled: true };
	if (token) body.bot_token = token;
	if (chatId) body.chat_id = chatId;
	fetch('/api/alerts/config', {
		method: 'POST', credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(body)
	})
	.then(function(res) { return res.json(); })
	.then(function(data) {
		if (data.success) {
			showToast('success', 'Saved', 'Telegram config saved. Send a test message to verify.');
			document.getElementById('tg-bot-token').value = '';
			document.getElementById('tg-chat-id').value = '';
			loadAlertsConfig();
		} else {
			showToast('error', 'Error', data.error || 'Failed to save');
		}
	});
}

function testTelegram() {
	var status = document.getElementById('tg-status');
	status.textContent = 'Sending test...';
	status.style.color = 'var(--text-secondary)';
	fetch('/api/alerts/telegram/test', {
		method: 'POST', credentials: 'same-origin'
	})
	.then(function(res) { return res.json(); })
	.then(function(data) {
		if (data.success) {
			showToast('success', 'Test Sent', data.message);
			loadAlertsConfig();
		} else {
			showToast('error', 'Test Failed', data.error);
			status.textContent = '❌ ' + (data.error || 'Test failed');
			status.style.color = 'var(--danger)';
		}
	});
}

function onSchedTypeChange() {
	var type = document.getElementById('sched-type').value;
	document.getElementById('sched-query').style.display = type === 'custom' ? '' : 'none';
}

function onSchedFreqChange() {
	var freq = document.getElementById('sched-frequency').value;
	document.getElementById('sched-custom-days').style.display = freq === 'custom' ? 'flex' : 'none';
}

function alertReply(res) {
	return res.json().catch(function() { return {}; }).then(function(data) {
		if (!res.ok || (data && data.error)) { throw new Error((data && data.error) || 'Request failed'); }
		return data;
	});
}

function showLoadFailure(id, err) {
	document.getElementById(id).innerHTML = '<div class="history-empty">' + escapeHtml((err && err.message) || 'Failed to load') + '</div>';
}

function alertFailed(title, err) {
	showToast('error', title, (err && err.message) || 'Request failed');
}

function addSchedule() {
	var name = document.getElementById('sched-name').value.trim();
	var type = document.getElementById('sched-type').value;
	var query = document.getElementById('sched-query').value.trim();
	var freq = document.getElementById('sched-frequency').value;
	var timeParts = document.getElementById('sched-time').value.split(':');
	var hour = parseInt(timeParts[0], 10), minute = parseInt(timeParts[1], 10); // Midnight is 0.
	var notifyEmpty = document.getElementById('sched-notify-empty').checked;

	if (!name) { showToast('warning', 'Missing', 'Enter a schedule name'); return; }
	if (type === 'custom' && !query) { showToast('warning', 'Missing', 'Enter a search query'); return; }
	if (isNaN(hour) || isNaN(minute)) { showToast('warning', 'Missing', 'Enter a time'); return; }

	var days = [];
	if (freq === 'custom') {
		var cbs = document.querySelectorAll('.sched-day-cb:checked');
		cbs.forEach(function(cb) { days.push(parseInt(cb.value)); });
		if (days.length === 0) { showToast('warning', 'Missing', 'Select at least one day'); return; }
	}

	var body = {
		name: name,
		type: type,
		query: type === 'custom' ? query : '',
		schedule: freq,
		days: days,
		hour: hour,
		minute: minute,
		enabled: true,
		notify_empty: notifyEmpty
	};

	fetch('/api/alerts/schedules', {
		method: 'POST', credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(body)
	})
	.then(alertReply)
	.then(function(data) {
		showToast('success', 'Added', 'Schedule created');
		document.getElementById('sched-name').value = '';
		document.getElementById('sched-query').value = '';
		renderSchedules(data.schedules || []);
	})
	.catch(function(err) { alertFailed('Schedule not added', err); });
}

function renderSchedules(schedules) {
	var container = document.getElementById('schedules-list');
	if (!schedules || schedules.length === 0) {
		container.innerHTML = '<p style="color:var(--text-secondary);font-size:0.85rem;font-style:italic">No schedules yet. Add one below.</p>';
		return;
	}
	var dayNames = ['Sun','Mon','Tue','Wed','Thu','Fri','Sat'];
	var html = '';
	schedules.forEach(function(s) {
		var timeStr = (s.hour < 10 ? '0' : '') + s.hour + ':' + (s.minute < 10 ? '0' : '') + s.minute;
		var freqStr = s.schedule;
		if (s.schedule === 'custom' && s.days) {
			freqStr = s.days.map(function(d) { return dayNames[d]; }).join(', ');
		} else if (s.schedule === 'weekly') {
			freqStr = 'Mondays';
		}
		var typeLabel = s.type === 'default' ? '🛡️ OffSec' : '🔍 ' + escapeHtml(s.query);
		var statusIcon = s.enabled ? '🟢' : '🔴';
		var lastInfo = '';
		if (s.last_run) {
			var ago = formatHistoryTime(s.last_run);
			lastInfo = '<span style="font-size:0.75rem;color:var(--text-secondary)">Last: ' + ago + (s.last_result ? ' — ' + escapeHtml(s.last_result) : '') + '</span>';
		}

		html += '<div style="display:flex;justify-content:space-between;align-items:center;padding:0.6rem 0.75rem;background:var(--bg-card);border:1px solid var(--border-color);border-radius:6px;margin-bottom:0.5rem">';
		html += '<div style="flex:1">';
		html += '<div style="font-weight:600;font-size:0.9rem;color:var(--text-primary)">' + statusIcon + ' ' + escapeHtml(s.name) + '</div>';
		html += '<div style="font-size:0.8rem;color:var(--text-secondary)">' + typeLabel + ' · ' + escapeHtml(freqStr) + ' at ' + escapeHtml(timeStr) + '</div>';
		if (lastInfo) html += '<div>' + lastInfo + '</div>';
		html += '</div>';
		html += '<div style="display:flex;gap:0.4rem">';
		html += '<button data-action="toggle-schedule" data-id="' + escapeHtml(s.id) + '" data-enabled="' + !s.enabled + '" class="btn-login" style="padding:0.2rem 0.5rem;font-size:0.75rem">' + (s.enabled ? 'Disable' : 'Enable') + '</button>';
		html += '<button data-action="delete-schedule" data-id="' + escapeHtml(s.id) + '" class="btn-login" style="padding:0.2rem 0.5rem;font-size:0.75rem;border-color:var(--danger);color:var(--danger)">Delete</button>';
		html += '</div>';
		html += '</div>';
	});
	container.innerHTML = html;
}

function toggleSchedule(id, enabled) {
	fetch('/api/alerts/schedules', { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(schedules) {
			var sched = null;
			(schedules || []).forEach(function(s) { if (s.id === id) sched = s; });
			if (!sched) throw new Error('Schedule not found; reload the page');
			sched.enabled = enabled;
			return fetch('/api/alerts/schedules', {
				method: 'POST', credentials: 'same-origin',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(sched)
			});
		})
		.then(alertReply)
		.then(function(data) {
			renderSchedules(data.schedules || []);
			showToast('success', 'Updated', 'Schedule ' + (enabled ? 'enabled' : 'disabled'));
		})
		.catch(function(err) { alertFailed('Schedule not ' + (enabled ? 'enabled' : 'disabled'), err); });
}

function deleteSchedule(id) {
	if (!confirm('Delete this schedule?')) return;
	fetch('/api/alerts/schedules/delete', {
		method: 'POST', credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ id: id })
	})
	.then(alertReply)
	.then(function(data) {
		renderSchedules(data.schedules || []);
		showToast('success', 'Deleted', 'Schedule removed');
	})
	.catch(function(err) { alertFailed('Schedule not deleted', err); });
}
