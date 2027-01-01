function escapeHtml(text) {
	if (text === null || text === undefined) return '';
	return String(text).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function safeJobURL(value) {
	if (typeof value !== 'string' || !/^https?:\/\//i.test(value) || /[\u0000-\u0020\u007f]/.test(value)) return '';
	try {
		var url = new URL(value);
		if ((url.protocol !== 'https:' && url.protocol !== 'http:') || url.username || url.password) return '';
		return url.href;
	} catch (_) { return ''; }
}

function jobLinkAttributes(value) {
	var url = safeJobURL(value);
	return url ? 'data-job-link href="' + escapeHtml(url) + '"' : 'aria-disabled="true" tabindex="-1"';
}

function handleDashboardAction(event) {
	var button = event.target.closest('[data-action]');
	if (!button) return;
	var data = button.dataset;
	switch (data.action) {
		case 'load-list': button.disabled = true; button.textContent = 'Loading...'; loadMainList(0); break;
		case 'preset': data.list ? openReadyList(data.list, data.query) : runPreset(data.query); break;
		case 'show-new': document.getElementById('filter-new').checked = true; userApplyFilters(); break;
		case 'save': toggleSaveJob(button); break;
		case 'unsave': unsaveJob(data.id); break;
		case 'save-offer': saveOffer(data.id); break;
		case 'draft-message': draftMessage(data.id); break;
		case 'copy-message': copyMessage(data.id); break;
		case 'offer-position': loadOfferPosition(data.id); break;
		case 'saved-stage': savedStage = data.id; renderSavedJobs(); break;
		case 'delete-token': deleteToken(data.id); break;
		case 'skill': addSkill(data.id); break;
		case 'drop-skill': dropSkill(data.id); break;
		case 'pay-filter': filterByPayRow(data.id); break;
		case 'open-resume': openResume(); break;
		case 'show-fits': showFits(); break;
		case 'new-fits': showFits('', '', true); break;
		case 'fit-kind': showFits(insightKind().field, data.id); break;
		case 'fit-company': showFits('search-input', data.id); break;
		case 'fit-skill': showFitSkill(data.id); break;
		case 'have-skill': haveSkill(data.id); break;
		case 'pay-by': showPayBy(data.id); break;
		case 'delete-user': deleteUser(data.id); break;
		case 'reset-user': resetUser(data.id); break;
		case 'history': loadHistoryResults(data.id, data.query); break;
		case 'replay': replayFilter(data.filters); break;
		case 'toggle-schedule': toggleSchedule(data.id, data.enabled === 'true'); break;
		case 'delete-email-alert': deleteEmailAlert(data.id); break;
		case 'delete-channel': deleteChannel(data.id); break;
		case 'delete-schedule': deleteSchedule(data.id); break;
		case 'close-toast': closeToast(button.parentElement); break;
		default: return;
	}
	event.preventDefault();
}
document.addEventListener('click', handleDashboardAction);

// Adds one to a daily total. Nothing about the visitor is kept.
function countUse(what, from) {
	try {
		fetch('/api/count', {
			method: 'POST', credentials: 'same-origin', keepalive: true,
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ what: what, from: from || '' })
		}).catch(function() {});
	} catch (err) {}
}

// The site a visitor came from, without its page.
function cameFrom() {
	try { return new URL(document.referrer).hostname; } catch (err) { return ''; }
}

function countJobLink(event) {
	if (event.button < 2 && event.target.closest('a[data-job-link]')) countUse('opened');
}
document.addEventListener('click', countJobLink);
document.addEventListener('auxclick', countJobLink);
