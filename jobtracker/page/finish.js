checkAuth();

setInterval(function() {
	// Not while a panel is open: a note or a form could be half written.
	var busy = document.querySelector('.history-panel:not(.hidden), .admin-panel:not(.hidden)');
	if (!searchPollingInterval && !viewingSearchResults && !busy) {
		try { sessionStorage.setItem('reloading', '1'); } catch (err) {}
		location.reload();
	}
}, 5 * 60 * 1000);
