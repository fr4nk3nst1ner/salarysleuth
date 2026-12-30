// --- Offers on saved jobs ---

var offerDrafts = {}; // What is typed but not saved, by job.
var offerAssumptions = 'Before tax, with bonuses paid in full and share prices unchanged. This is arithmetic, not financial or tax advice.';
var offerPositions = {};
var claudeOn = false; // Whether this site can ask Claude for a draft.
var offerMessages = {}; // What to ask for and the draft message, by job. // What other companies post, by job.

// "150k", "$150,000" and "150000" are the same. NaN when it isn't clearly an
// amount, such as "1,5m" or "150.000".
function readAmount(text) {
	text = String(text || '').replace(/[$\s]/g, '');
	if (!text) return 0;
	var match = text.match(/^(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?([km]?)$/i);
	if (!match || match[2] && match[2].length > 3 && !match[3]) return NaN;
	return Math.round((match[1].replace(/,/g, '') + (match[2] || '')) * ({ k: 1000, m: 1000000 }[match[3].toLowerCase()] || 1));
}

// An offer from the form's text, or what is wrong with it.
function readOffer(form) {
	var offer = { startup: !!form.startup };
	var names = { base: 'base pay', equity: 'equity', sign_on: 'sign-on bonus', benefits: 'benefits' };
	for (var field in names) {
		offer[field] = readAmount(form[field]);
		if (isNaN(offer[field])) return { problem: 'Write the ' + names[field] + ' as an amount, e.g. 150k or 150,000.' };
		if (offer[field] && offer[field] < (field === 'base' ? 1000 : 100)) return { problem: 'Write the ' + names[field] + ' in full. Did you mean ' + offer[field] + 'k?' };
	}
	var percent = String(form.bonus || '').trim().match(/^(\d+(?:\.\d+)?)\s*%$/);
	if (percent) offer.bonus_percent = Number(percent[1]);
	else offer.bonus = readAmount(form.bonus);
	if (!percent && isNaN(offer.bonus)) return { problem: 'Write the bonus as an amount or a percentage, e.g. 20k or 15%.' };
	if (!percent && offer.bonus && offer.bonus <= 100) return { problem: 'Is the bonus ' + offer.bonus + '% or ' + offer.bonus + 'k? Add the % or the k.' };
	var shares = String(form.vesting || '').split(/[\s,/%]+/).filter(Boolean).map(Number);
	if (shares.some(isNaN)) return { problem: 'Write vesting as a percentage for each year, e.g. 25, 25, 25, 25.' };
	if (shares.length && Math.abs(shares.reduce(function(sum, share) { return sum + share; }, 0) - 100) > 1) return { problem: 'The vesting percentages must add up to 100.' };
	offer.vesting = shares;
	var empty = !offer.equity && !offer.sign_on && !offer.benefits && !offer.bonus && !offer.bonus_percent;
	if (!offer.base && !empty) return { problem: 'Fill in the base pay too.' };
	return { offer: offer, empty: empty && !offer.base };
}

// Yearly totals before tax. The average covers four years, so equity that
// vests later is left out.
function offerTotals(offer) {
	var shares = (offer.vesting || []).length ? offer.vesting : [25, 25, 25, 25];
	var all = shares.reduce(function(sum, share) { return sum + share; }, 0);
	var vested = function(years) { return (offer.equity || 0) * shares.slice(0, years).reduce(function(sum, share) { return sum + share; }, 0) / all; };
	var bonus = offer.bonus_percent ? (offer.base || 0) * offer.bonus_percent / 100 : offer.bonus || 0;
	var yearly = (offer.base || 0) + bonus + (offer.benefits || 0), once = offer.sign_on || 0;
	return {
		bonus: bonus,
		first: yearly + once + vested(1), average: yearly + (once + vested(4)) / 4,
		firstWithout: yearly + once, averageWithout: yearly + once / 4
	};
}

function dollars(amount) { return '$' + Math.round(amount).toLocaleString('en-US'); }

function offerText(offer) {
	offer = offer || {};
	var amount = function(value) { return value ? value.toLocaleString('en-US') : ''; };
	return {
		base: amount(offer.base), bonus: offer.bonus_percent ? offer.bonus_percent + '%' : amount(offer.bonus), equity: amount(offer.equity),
		vesting: (offer.vesting || []).join(', '), sign_on: amount(offer.sign_on), benefits: amount(offer.benefits), startup: !!offer.startup
	};
}

function offerForm(job) {
	var id = escapeHtml(job.job_id), text = offerDrafts[job.job_id] || offerText(job.offer);
	var field = function(name, label, hint) {
		return '<label>' + label + '<input class="field" data-offer="' + name + '" data-id="' + id + '" maxlength="80" autocomplete="off" placeholder="' + hint + '" value="' + escapeHtml(text[name]) + '"></label>';
	};
	return '<details class="offer" data-id="' + id + '"' + (!job.offer || offerDrafts[job.job_id] ? ' open' : '') + '><summary>Your offer' + (job.offer ? ': ' + dollars(offerTotals(job.offer).first) + ' in the first year' : '') + '</summary>'
		+ (job.offer ? offerNote(job.offer) : '')
		+ '<div class="offer-fields">'
		+ field('base', 'Base pay a year', '150k') + field('bonus', 'Yearly bonus', '15% or 20k') + field('sign_on', 'Sign-on bonus', '10k')
		+ field('equity', 'Equity, whole grant', '100k') + field('vesting', 'Vesting, % each year', '25, 25, 25, 25') + field('benefits', 'Benefits, worth a year', 'optional')
		+ '</div><label class="chip"><input type="checkbox" data-offer="startup" data-id="' + id + '"' + (text.startup ? ' checked' : '') + '>The shares can\'t be sold yet (startup)</label>'
		+ '<div class="saved-job-actions"><button class="btn-sm" data-action="save-offer" data-id="' + id + '">Save offer</button>'
		+ (job.offer && job.offer.base ? '<button class="btn-sm" data-action="offer-position" data-id="' + id + '">Compare with other companies</button>' : '') + '</div>'
		+ '<div class="offer-position" aria-live="polite">' + positionText(job) + '</div>' + messageForm(job) + '</details>';
}

// The totals with what they assume, for one offer.
function offerNote(offer) {
	var total = offerTotals(offer);
	return '<p class="pay-note">First year ' + dollars(total.first) + ', average over 4 years ' + dollars(total.average) + '. '
		+ (offer.startup && offer.equity ? '<strong>If the shares end up worth nothing: ' + dollars(total.firstWithout) + ' and ' + dollars(total.averageWithout) + '.</strong> ' : '')
		+ offerAssumptions + '</p>';
}

// Asking for more, once there is an offer to improve.
function messageForm(job) {
	if (!claudeOn || !job.offer || !job.offer.base) return '';
	var id = escapeHtml(job.job_id), draft = offerMessages[job.job_id] || {};
	return '<div class="offer-message"><h4>Ask for more</h4><div class="offer-fields"><label>Base pay to ask for<input class="field" data-offer="ask" data-id="' + id + '" maxlength="20" autocomplete="off" placeholder="optional" value="' + escapeHtml(draft.ask || '') + '"></label></div>'
		+ '<p class="auth-hint">Claude, an AI made by Anthropic, writes a draft from the company, the job title, the offered base, what you ask for and up to five postings from other companies. Only these are sent, without your name. Anthropic normally deletes them after 30 days.</p>'
		+ '<div class="saved-job-actions"><button class="btn-sm" data-action="draft-message" data-id="' + id + '"' + (draft.busy ? ' disabled' : '') + '>' + (draft.busy ? 'Writing, up to a minute' : draft.message ? 'Write another draft' : 'Draft a message') + '</button></div>'
		+ (draft.message ? '<label>Draft, check it before you send it<textarea class="field" rows="10" data-offer="message" data-id="' + id + '" maxlength="4000">' + escapeHtml(draft.message) + '</textarea></label>'
			+ '<div class="saved-job-actions"><button class="btn-sm" data-action="copy-message" data-id="' + id + '">Copy</button></div>' : '') + '</div>';
}

function draftMessage(jobId) {
	var job = savedJobs.find(function(j) { return j.job_id === jobId; });
	if (!job || !job.offer) return;
	var draft = offerMessages[jobId] = offerMessages[jobId] || {}, ask = readAmount(draft.ask);
	if (draft.busy) return;
	if (isNaN(ask) || ask && ask <= job.offer.base) { showToast('error', 'No draft yet', 'Ask for a yearly amount above the offered ' + dollars(job.offer.base) + ', e.g. ' + dollars(Math.ceil(job.offer.base * 1.1 / 1000) * 1000) + ', or leave it empty.'); return; }
	var user = currentUser;
	draft.busy = true;
	renderSavedJobs();
	fetch('/api/saved/message', {
		method: 'POST',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ job_id: jobId, ask: ask })
	})
	.then(alertReply)
	.then(function(reply) { if (currentUser === user) draft.message = reply.message; })
	.catch(function(err) { alertFailed('No draft', err); })
	.then(function() { draft.busy = false; renderSavedJobs(); });
}

function copyMessage(jobId) {
	navigator.clipboard.writeText((offerMessages[jobId] || {}).message || '')
		.then(function() { showToast('success', 'Copied', 'Check the message before you send it.', 3000); })
		.catch(function() { showToast('error', 'Not copied', 'Select the text and copy it yourself.'); });
}

function positionText(job) {
	var position = offerPositions[job.job_id];
	if (!position || !job.offer || position.base && position.base !== job.offer.base) return '';
	if (position.reason) return '<p class="auth-hint">' + escapeHtml(position.reason) + '</p>';
	return '<p>For ' + escapeHtml(position.role) + (position.level ? ' (' + escapeHtml(position.level) + ')' : '') + (position.state ? ' in ' + escapeHtml(position.state) : ' across the US') + ', '
		+ position.companies + ' other companies post pay, typically ' + shortPay(position.low) + ' to ' + shortPay(position.high) + '. '
		+ '<strong>' + (position.higher ? position.higher + ' of them ' + (position.higher === 1 ? 'posts' : 'post') + ' a top above your base of ' + dollars(job.offer.base) + '.' : 'None posts a top above your base of ' + dollars(job.offer.base) + '.') + '</strong></p>'
		+ (position.examples || []).map(function(example) {
			return '<div class="offer-example"><a ' + jobLinkAttributes(example.url) + ' target="_blank" rel="noopener noreferrer">' + escapeHtml(example.company) + ': ' + escapeHtml(example.title) + '</a> <span>' + escapeHtml(example.pay) + '</span> <span class="auth-hint">' + escapeHtml(example.place) + '</span></div>';
		}).join('')
		+ (position.higher > (position.examples || []).length ? '<p class="auth-hint">These are the nearest above your base.</p>' : '');
}

// The offers side by side, once there are two.
function renderOffers() {
	var jobs = savedJobs.filter(function(job) { return job.offer; }), box = document.getElementById('offers');
	if (jobs.length < 2) { box.innerHTML = ''; return; }
	var totals = jobs.map(function(job) { return offerTotals(job.offer); });
	var row = function(name, amounts, strong) {
		return '<tr' + (strong ? ' class="offer-total"' : '') + '><th scope="row">' + name + '</th>' + amounts.map(function(amount) { return '<td>' + (amount === null ? '&ndash;' : dollars(amount)) + '</td>'; }).join('') + '</tr>';
	};
	var each = function(field) { return jobs.map(function(job) { return Number(job.offer[field]) || 0; }); };
	var startups = jobs.some(function(job) { return job.offer.startup && job.offer.equity; });
	var without = function(field) { return totals.map(function(total, i) { return jobs[i].offer.startup ? total[field] : null; }); };
	box.innerHTML = '<div class="offers"><h3>Your offers side by side</h3><div class="offer-scroll"><table><thead><tr><td></td>'
		+ jobs.map(function(job) { return '<th scope="col">' + escapeHtml(job.company) + '<span>' + escapeHtml(job.title) + '</span></th>'; }).join('') + '</tr></thead><tbody>'
		+ row('First year', totals.map(function(total) { return total.first; }), true) + row('Average over 4 years', totals.map(function(total) { return total.average; }), true)
		+ (startups ? row('First year if the shares end up worth nothing', without('firstWithout')) + row('4-year average if the shares end up worth nothing', without('averageWithout')) : '')
		+ row('Base', each('base')) + row('Yearly bonus', totals.map(function(total) { return total.bonus; })) + row('Sign-on', each('sign_on')) + row('Equity, whole grant', each('equity')) + row('Benefits a year', each('benefits'))
		+ '</tbody></table></div><p class="pay-note">' + offerAssumptions + '</p></div>';
}

function noteOffer(event) {
	var data = event.target.dataset || {};
	if (!data.offer) return;
	var job = savedJobs.find(function(j) { return j.job_id === data.id; });
	if (!job) return;
	if (data.offer === 'ask' || data.offer === 'message') {
		offerMessages[data.id] = offerMessages[data.id] || {};
		offerMessages[data.id][data.offer] = event.target.value;
		return;
	}
	var draft = offerDrafts[data.id] = offerDrafts[data.id] || offerText(job.offer);
	draft[data.offer] = data.offer === 'startup' ? event.target.checked : event.target.value;
}
document.addEventListener('input', noteOffer);

function saveOffer(jobId) {
	var job = savedJobs.find(function(j) { return j.job_id === jobId; });
	if (!job) return;
	var draft = JSON.stringify(offerDrafts[jobId]), read = readOffer(offerDrafts[jobId] || offerText(job.offer));
	if (!read.problem && read.empty && !job.offer) read.problem = 'Fill in the base pay.';
	if (read.problem) { showToast('error', 'Offer not saved', read.problem); return; }
	fetch('/api/saved', {
		method: 'PATCH',
		credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ job_id: jobId, offer: read.offer })
	})
	.then(alertReply)
	.then(function(updated) {
		if (JSON.stringify(offerDrafts[jobId]) === draft) delete offerDrafts[jobId];
		delete offerPositions[jobId];
		savedChanged(jobId, savedJobs.map(function(j) { return j.job_id === jobId ? Object.assign({}, j, { offer: updated.offer }) : j; }));
		showToast('success', updated.offer ? 'Offer saved' : 'Offer removed', updated.offer ? 'Only you can see it.' : 'Its figures were removed.', 3000);
	})
	.catch(function(err) { alertFailed('Offer not saved', err); });
}

function loadOfferPosition(jobId) {
	fetch('/api/saved/position?job_id=' + encodeURIComponent(jobId), { credentials: 'same-origin' })
		.then(alertReply)
		.then(function(position) {
			offerPositions[jobId] = position; // Shown only while the offer is still the one it is about.
			renderSavedJobs();
		})
		.catch(function(err) { alertFailed('Nothing to compare', err); });
}
