function showToast(type, title, message, duration) {
	duration = duration || 5000;
	var container = document.getElementById('toast-container');
	var toast = document.createElement('div');
	toast.className = 'toast ' + type;

	var icons = {
		success: '✓',
		error: '✕',
		warning: '⚠',
		info: 'ℹ'
	};

	toast.innerHTML =
		'<span class="toast-icon">' + icons[type] + '</span>' +
		'<div class="toast-content">' +
			'<div class="toast-title">' + escapeHtml(title) + '</div>' +
			'<div class="toast-message">' + escapeHtml(message) + '</div>' +
		'</div>' +
		'<button class="toast-close" data-action="close-toast">&times;</button>';

	container.appendChild(toast);

	if (duration > 0) {
		setTimeout(function() { closeToast(toast); }, duration);
	}

	return toast;
}

function closeToast(toast) {
	if (!toast || toast.classList.contains('hiding')) return;
	toast.classList.add('hiding');
	setTimeout(function() { toast.remove(); }, 300);
}
