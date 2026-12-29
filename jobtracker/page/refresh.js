var refreshPollingInterval = null;

function checkRefreshStatus() {
	fetch('/api/refresh/status', { credentials: 'same-origin' })
		.then(function(res) { return res.json(); })
		.then(function(data) {
			var btn = document.getElementById('refresh-btn');
			var btnText = document.getElementById('refresh-btn-text');

			if (data.is_refreshing) {
				btn.disabled = true;
				btn.classList.add('refreshing');
				btnText.textContent = 'Refreshing...';
				if (!refreshPollingInterval) {
					refreshPollingInterval = setInterval(pollRefreshStatus, 5000);
				}
			} else {
				btn.classList.remove('refreshing');
				if (data.can_refresh) {
					btn.disabled = false;
					btnText.textContent = 'Refresh Jobs';
				} else {
					btn.disabled = true;
					btnText.textContent = 'Updated Today';
				}
				if (refreshPollingInterval) {
					clearInterval(refreshPollingInterval);
					refreshPollingInterval = null;
				}
			}
		})
		.catch(function(err) {
			console.error('Error checking refresh status:', err);
		});
}

function pollRefreshStatus() {
	fetch('/api/refresh/status', { credentials: 'same-origin' })
		.then(function(res) { return res.json(); })
		.then(function(data) {
			if (!data.is_refreshing) {
				clearInterval(refreshPollingInterval);
				refreshPollingInterval = null;
				loadSourceHealth();
				var outcome = scanPresentation(data, 'Refresh');
				showToast(outcome.type, outcome.title, outcome.message, 6000);
				if (data.status === 'success') {
					setTimeout(function() { location.reload(); }, 2000);
				} else {
					checkRefreshStatus();
				}
			}
		})
		.catch(function(err) {
			console.error('Error polling refresh status:', err);
		});
}

function refreshJobs() {
	var btn = document.getElementById('refresh-btn');
	var btnText = document.getElementById('refresh-btn-text');

	btn.disabled = true;
	btn.classList.add('refreshing');
	btnText.textContent = 'Starting...';

	fetch('/api/refresh', { method: 'POST', credentials: 'same-origin' })
		.then(function(res) { return res.json().then(function(data) { return { status: res.status, data: data }; }); })
		.then(function(result) {
			var status = result.status;
			var data = result.data;

			if (status === 429) {
				btn.classList.remove('refreshing');
				btn.disabled = true;
				btnText.textContent = 'Updated Today';
				showToast('warning', 'Already Updated', data.message, 6000);
			} else if (status === 409) {
				btnText.textContent = 'Refreshing...';
				showToast('info', 'In Progress', data.message, 4000);
				refreshPollingInterval = setInterval(pollRefreshStatus, 5000);
			} else if (data.success) {
				btnText.textContent = 'Refreshing...';
				showToast('info', 'Refresh Started', data.message, 0);
				refreshPollingInterval = setInterval(pollRefreshStatus, 5000);
			} else {
				btn.classList.remove('refreshing');
				btn.disabled = false;
				btnText.textContent = 'Refresh Jobs';
				showToast('error', 'Error', data.message || 'Failed to start refresh', 5000);
			}
		})
		.catch(function(err) {
			btn.classList.remove('refreshing');
			btn.disabled = false;
			btnText.textContent = 'Refresh Jobs';
			showToast('error', 'Connection Error', 'Could not connect to server. Please try again.', 5000);
		});
}
