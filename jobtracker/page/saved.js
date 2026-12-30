// --- Saved Jobs ---

var savedJobs = [], savedStage = 'all';
var stageNames = { '': 'Saved', applied: 'Applied', interviewing: 'Interviewing', offer: 'Offer', rejected: 'Rejected' };

function setSavedJobs(jobs) {
	savedJobs = jobs;
	savedJobIDs = {};
	jobs.forEach(function(job) { savedJobIDs[job.job_id] = job.stage || 'saved'; });
}

function saveLabel(jobId) {
	var stage = savedJobIDs[jobId];
	return stage ? '&#9733; ' + (stageNames[stage] || 'Saved') : '&#9734; Save';
}

function showSaveState(jobId) {
	var button = document.getElementById('save-btn-' + jobId);
	if (!button) return;
	button.classList.toggle('saved', !!savedJobIDs[jobId]);
	button.innerHTML = saveLabel(jobId);
}

function loadSavedJobIDs() {
	fetch('/api/saved', { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(data) {
			setSavedJobs(data.jobs || []);
			if (!viewingSearchResults || currentSearchResults.length) { // Draw the Save buttons.
				applyFilters();
			}
		})
		.catch(function(err) { alertFailed('Saved jobs unavailable', err); });
}

function toggleSaveJob(btn) {
	var jobId = btn.getAttribute('data-jobid');
	if (savedJobIDs[jobId]) { unsaveJob(jobId); return; }
	var payload = {
		job_id: jobId,
		company: btn.getAttribute('data-company'),
		title: btn.getAttribute('data-title'),
		location: btn.getAttribute('data-location'),
		url: btn.getAttribute('data-url'),
		source: btn.getAttribute('data-source'),
		salary: btn.getAttribute('data-salary'),
		international: btn.getAttribute('data-international') === '1'
	};
	fetch('/api/saved', {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	})
	.then(alertReply)
	.then(function(data) {
		payload.saved_at = new Date().toISOString();
		savedChanged(jobId, [payload].concat(savedJobs));
		showToast('success', 'Saved', 'Job added to your saved list');
	})
	.catch(function(err) { alertFailed('Job not saved', err); });
}

// Show a change to the saved list on the job's card and in an open panel.
function savedChanged(jobId, jobs) {
	setSavedJobs(jobs);
	showSaveState(jobId);
	if (!document.getElementById('saved-jobs-panel').classList.contains('hidden')) renderSavedJobs();
}

// Panels share one spot above the job list, so open one at a time.
function revealPanel(panel) {
	document.querySelectorAll('.history-panel, .admin-panel').forEach(function(other) { other.classList.add('hidden'); });
	panel.classList.remove('hidden');
	panel.scrollIntoView({ block: 'start' });
}

function toggleSavedJobsPanel() {
	var panel = document.getElementById('saved-jobs-panel');
	if (panel.classList.contains('hidden')) {
		revealPanel(panel);
		loadSavedJobsList();
	} else {
		panel.classList.add('hidden');
	}
}

function loadSavedJobsList() {
	fetch('/api/saved', { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(data) {
			setSavedJobs(data.jobs || []);
			renderSavedJobs();
		})
		.catch(function(err) {
			document.getElementById('saved-jobs-count').textContent = '';
			document.getElementById('saved-stages').innerHTML = '';
			showLoadFailure('saved-jobs-list', err);
		});
}

function renderSavedJobs() {
	var counts = {};
	savedJobs.forEach(function(job) { counts[job.stage || ''] = (counts[job.stage || ''] || 0) + 1; });
	if (savedStage !== 'all' && !counts[savedStage]) savedStage = 'all';
	var stages = Object.keys(stageNames).filter(function(stage) { return counts[stage]; });
	document.getElementById('saved-jobs-count').textContent = savedJobs.length + ' in total';
	document.getElementById('saved-stages').innerHTML = stages.length < 2 ? '' : ['all'].concat(stages).map(function(stage) {
		var on = stage === savedStage;
		return '<button class="preset' + (on ? ' active' : '') + '" aria-pressed="' + on + '" data-action="saved-stage" data-id="' + stage + '">' +
			(stage === 'all' ? 'All ' + savedJobs.length : stageNames[stage] + ' ' + counts[stage]) + '</button>';
	}).join('');
	renderOffers();
	var restore = keepPlace(document.getElementById('saved-jobs-list'));
	renderSavedJobsList(savedStage === 'all' ? savedJobs : savedJobs.filter(function(job) { return (job.stage || '') === savedStage; }));
	restore();
}

// Redrawing must not drop a note someone is typing, move them elsewhere, or
// close a box they opened.
function keepPlace(list) {
	var at = document.activeElement, data = at && list.contains(at) ? at.dataset : {};
	var same = function(field) {
		return field.dataset.id === data.id && ['field', 'offer', 'action'].every(function(kind) { return field.dataset[kind] === data[kind]; });
	};
	var text = data.field === 'note' ? at.value : null, from = data.field === 'note' || data.offer && at.type !== 'checkbox' ? at.selectionStart : null;
	var boxes = {};
	list.querySelectorAll('details.offer').forEach(function(box) { boxes['=' + box.dataset.id] = box.open; });
	return function() {
		list.querySelectorAll('details.offer').forEach(function(box) { if ('=' + box.dataset.id in boxes) box.open = boxes['=' + box.dataset.id]; });
		var field = data.id && Array.from(list.querySelectorAll('[data-id]')).find(same);
		if (!field) return;
		if (text !== null) field.value = text;
		field.focus({ preventScroll: true });
		if (from !== null) field.setSelectionRange(from, from);
	};
}

function updateSavedJob(field) {
	var jobId = field.dataset.id;
	var change = { job_id: jobId };
	change[field.dataset.field] = field.value;
	// Keep the text now, so changing a stage right after typing doesn't redraw the old note.
	var saved = savedJobs.find(function(job) { return job.job_id === jobId; }) || {};
	var before = saved[field.dataset.field];
	saved[field.dataset.field] = field.value;
	fetch('/api/saved', {
		method: 'PATCH',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(change)
	})
	.then(alertReply)
	.then(function(updated) {
		if (field.dataset.field === 'note') { showToast('success', 'Note saved', 'Your note was saved', 2000); return; }
		savedChanged(jobId, savedJobs.map(function(job) {
			return job.job_id === jobId ? Object.assign({}, job, { stage: updated.stage || '', stage_at: updated.stage_at }) : job;
		}));
	})
	.catch(function(err) {
		alertFailed('Change not saved', err);
		saved[field.dataset.field] = before; // Leaving the note again tries again.
		if (field.dataset.field === 'stage') loadSavedJobsList(); // Show the stage it still has.
	});
}
document.addEventListener('change', function(event) {
	if (event.target.dataset && event.target.dataset.field === 'stage') updateSavedJob(event.target);
});
document.addEventListener('focusout', function(event) {
	var data = event.target.dataset || {};
	if (data.field !== 'note') return;
	var job = savedJobs.find(function(j) { return j.job_id === data.id; });
	if (job && event.target.value !== (job.note || '')) updateSavedJob(event.target);
});

function renderSavedJobsList(jobs) {
	var container = document.getElementById('saved-jobs-list');
	if (!jobs.length) {
		container.innerHTML = '<div class="history-empty">No saved jobs yet. Click the &#9734; Save button on any job card to save it here.</div>';
		return;
	}

	var html = '';
	jobs.forEach(function(job) {
		var salaryHtml = job.salary ? '<span style="color:var(--accent-primary);font-family:JetBrains Mono,monospace;font-size:0.75rem">💰 ' + escapeHtml(job.salary) + '</span>' : '';
		var savedTime = formatHistoryTime(job.saved_at);
		html += '<div class="saved-job-card">' +
			'<div class="saved-job-header">' +
				'<div>' +
					'<div class="saved-job-company">' + escapeHtml(job.company) + '</div>' +
					'<div class="saved-job-title">' + escapeHtml(job.title) + '</div>' +
				'</div>' +
			'</div>' +
			'<div class="saved-job-meta">' +
				'<span>' + escapeHtml(job.location) + '</span>' +
				'<span>' + escapeHtml(job.source) + '</span>' +
				'<span>Saved ' + savedTime + '</span>' +
				(job.stage && job.stage_at ? '<span>' + escapeHtml(stageNames[job.stage] || job.stage) + ' ' + formatHistoryTime(job.stage_at) + '</span>' : '') +
			'</div>' +
			(salaryHtml ? '<div style="margin-bottom:0.5rem">' + salaryHtml + '</div>' : '') +
			'<textarea class="field saved-job-note" maxlength="2000" rows="1" placeholder="Notes, e.g. who you spoke to" aria-label="Notes for ' + escapeHtml(job.title) + '" data-field="note" data-id="' + escapeHtml(job.job_id) + '">' + escapeHtml(job.note) + '</textarea>' +
			(job.stage === 'offer' || job.offer ? offerForm(job) : '') +
			'<div class="saved-job-actions">' +
				'<select class="field" aria-label="Stage of ' + escapeHtml(job.title) + '" data-field="stage" data-id="' + escapeHtml(job.job_id) + '">' +
					Object.keys(stageNames).map(function(stage) { return '<option value="' + stage + '"' + (stage === (job.stage || '') ? ' selected' : '') + '>' + stageNames[stage] + '</option>'; }).join('') +
				'</select>' +
				'<a ' + jobLinkAttributes(job.url) + ' target="_blank" rel="noopener noreferrer" class="btn-sm" style="text-decoration:none">View Listing</a>' +
				'<button class="btn-sm btn-danger" data-action="unsave" data-id="' + escapeHtml(job.job_id) + '">Remove</button>' +
			'</div>' +
		'</div>';
	});
	container.innerHTML = html;
}

function unsaveJob(jobId) {
	var job = savedJobs.find(function(j) { return j.job_id === jobId; });
	if (job && (job.note || job.stage || job.offer) && !confirm('Remove this job, with its ' + (job.offer ? 'stage, note and offer?' : 'stage and note?'))) return;
	fetch('/api/saved', {
		method: 'DELETE',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ job_id: jobId })
	})
	.then(alertReply)
	.then(function(data) {
		if (!data.success) throw new Error(data.message);
		delete offerDrafts[jobId];
		delete offerPositions[jobId];
		delete offerMessages[jobId];
		savedChanged(jobId, savedJobs.filter(function(j) { return j.job_id !== jobId; }));
		showToast('info', 'Removed', 'Job removed from saved list');
	})
	.catch(function(err) { alertFailed('Job not removed', err); });
}
