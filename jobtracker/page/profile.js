// --- What the visitor brings, compared with what each job asks for ---

var profile = null; // As in profile.go. Signed out, it stays in this browser.

// Other ways to write a skill, as in internal/utils/skills.go; a test compares them.
var skillAliases = { 'acls certified': 'acls', 'acls certification': 'acls', 'pals certified': 'pals', 'pals certification': 'pals', 'advanced cardiac life support': 'acls', 'pediatric advanced life support': 'pals', 'computerized maintenance management system': 'cmms', 'computerized maintenance management systems': 'cmms', 'dlp': 'data loss prevention', '.net core': '.net', '.net framework': '.net', 'ab testing': 'a b testing', 'abm': 'account based marketing', 'account reconciliations': 'account reconciliation', 'additive manufacturing': '3d printing', 'administer medications': 'medication administration', 'administering medications': 'medication administration', 'adobe after effects': 'after effects', 'adobe creative cloud': 'adobe creative suite', 'adobe indesign': 'indesign', 'adobe photoshop': 'photoshop', 'adobe premiere': 'premiere pro', 'adobe premiere pro': 'premiere pro', 'advanced excel': 'excel', 'amazon web services': 'aws', 'angularjs': 'angular', 'applicant tracking system': 'applicant tracking systems', 'argo': 'argocd', 'argo cd': 'argocd', 'ariba': 'sap ariba', 'asc 606': 'revenue recognition', 'asp.net core': 'asp.net', 'ats': 'applicant tracking systems', 'att&ck': 'mitre att&ck', 'autodesk revit': 'revit', 'azure sentinel': 'sentinel', 'balance sheet reconciliations': 'account reconciliation', 'bank reconciliations': 'account reconciliation', 'bash scripting': 'bash', 'basic life support': 'bls', 'big query': 'bigquery', 'bilingual spanish': 'spanish', 'blueprints': 'blueprint reading', 'budget management': 'budgeting', 'building code': 'building codes', 'burp': 'burp suite', 'c plus plus': 'c++', 'c sharp': 'c#', 'call centers': 'call center', 'cdl a': 'cdl', 'cdl class a': 'cdl', 'certified medical assistant': 'medical assistant certification', 'certified nursing assistant': 'cna', 'cgmp': 'gmp', 'ci cd pipelines': 'ci cd', 'class a cdl': 'cdl', 'clinical trial': 'clinical trials', 'clm': 'contract lifecycle management', 'cloud formation': 'cloudformation', 'cnc machines': 'cnc', 'cnc machining': 'cnc', 'cnc programming': 'cnc', 'cold calls': 'cold calling', 'commercial driver\'s license': 'cdl', 'commercial drivers license': 'cdl', 'computational fluid dynamics': 'cfd', 'concur': 'sap concur', 'contact center': 'call center', 'continuous integration': 'ci cd', 'contract negotiations': 'contract negotiation', 'cost estimating': 'construction estimating', 'cpp': 'c++', 'cpra': 'ccpa', 'cpt': 'cpt codes', 'cpt coding': 'cpt codes', 'creative suite': 'adobe creative suite', 'crm software': 'crm', 'crm systems': 'crm', 'css3': 'css', 'curriculum design': 'curriculum development', 'customer relationship management': 'crm', 'customer research': 'user research', 'customer support': 'customer service', 'data modelling': 'data modeling', 'data privacy laws': 'data privacy', 'data protection': 'data privacy', 'data protection law': 'data privacy', 'data protection laws': 'data privacy', 'data protection regulations': 'data privacy', 'dfir': 'digital forensics', 'dfmea': 'fmea', 'dotnet': '.net', 'drafting contracts': 'contract drafting', 'ecommerce': 'e commerce', 'ediscovery': 'e discovery', 'ehr systems': 'ehr', 'elastic search': 'elasticsearch', 'electronic health record': 'ehr', 'electronic health records': 'ehr', 'electronic medical record': 'ehr', 'electronic medical records': 'ehr', 'elt': 'etl', 'embedded software': 'embedded systems', 'emergency medical technician': 'emt', 'emr': 'ehr', 'epa section 608': 'epa 608', 'epic': 'epic ehr', 'erp system': 'erp', 'erp systems': 'erp', 'es6': 'javascript', 'event management': 'event planning', 'expense reporting': 'expense reports', 'facebook ads': 'meta ads', 'fast api': 'fastapi', 'fcaw': 'flux core welding', 'fea': 'finite element analysis', 'financial modelling': 'financial modeling', 'food prep': 'food preparation', 'forklift certification': 'forklift', 'forklift certified': 'forklift', 'forklifts': 'forklift', 'fpgas': 'fpga', 'full cycle recruitment': 'full cycle recruiting', 'full life cycle recruiting': 'full cycle recruiting', 'g suite': 'google workspace', 'gitlab ci': 'gitlab', 'gmaw': 'mig welding', 'golang': 'go', 'good manufacturing practices': 'gmp', 'google adwords': 'google ads', 'google cloud': 'gcp', 'google cloud platform': 'gcp', 'google suite': 'google workspace', 'gtaw': 'tig welding', 'gtm strategy': 'go to market', 'helm charts': 'helm', 'helpdesk': 'help desk', 'html5': 'html', 'huggingface': 'hugging face', 'hvacr': 'hvac', 'hydraulic systems': 'hydraulics', 'iac': 'infrastructure as code', 'icu': 'critical care', 'identity and access management': 'iam', 'iep': 'special education', 'ieps': 'special education', 'illustrator': 'adobe illustrator', 'infection prevention': 'infection control', 'inventory control': 'inventory management', 'java script': 'javascript', 'journeyman electrician': 'electrician license', 'js': 'javascript', 'k8s': 'kubernetes', 'large language model': 'llms', 'large language models': 'llms', 'lean six sigma': 'six sigma', 'learning management system': 'learning management systems', 'lesson plans': 'lesson planning', 'lexis nexis': 'lexisnexis', 'licensed electrician': 'electrician license', 'licensed practical nurse': 'lpn license', 'llm': 'llms', 'lms': 'learning management systems', 'logistics': 'logistics management', 'logistics coordination': 'logistics management', 'logistics operations': 'logistics management', 'lookml': 'looker', 'lpn': 'lpn license', 'master electrician': 'electrician license', 'material requirements planning': 'mrp', 'meddic': 'meddpicc', 'media relations': 'public relations', 'menu development': 'menu planning', 'mergers and acquisitions': 'm&a', 'microservice': 'microservices', 'mig': 'mig welding', 'ml ops': 'mlops', 'mongo': 'mongodb', 'month end closing': 'month end close', 'monthly close': 'month end close', 'motion graphics': 'motion design', 'ms excel': 'excel', 'ms office': 'office', 'ms powerpoint': 'powerpoint', 'ms project': 'project', 'ms word': 'word', 'mssql': 'sql server', 'multimeter': 'multimeters', 'natural language processing': 'nlp', 'nec': 'national electrical code', 'negotiating contracts': 'contract negotiation', 'nextjs': 'next.js', 'nist 800 171': 'nist', 'nist 800 53': 'nist', 'nist csf': 'nist', 'node': 'node.js', 'node js': 'node.js', 'nodejs': 'node.js', 'nx': 'siemens nx', 'oauth2': 'oauth', 'openid connect': 'oidc', 'oscilloscope': 'oscilloscopes', 'osha 10 hour': 'osha 10', 'osha 30 hour': 'osha 30', 'osha regulations': 'osha', 'osha standards': 'osha', 'owasp top 10': 'owasp', 'owasp top ten': 'owasp', 'paid search': 'search engine marketing', 'paralegal certification': 'paralegal certificate', 'payroll processing': 'payroll', 'pci': 'pci dss', 'pen testing': 'penetration testing', 'penetration tests': 'penetration testing', 'pentesting': 'penetration testing', 'pfmea': 'fmea', 'pl sql': 'sql', 'plc programming': 'plc', 'plcs': 'plc', 'pneumatic systems': 'pneumatics', 'point of sale': 'pos systems', 'pos': 'pos systems', 'pos system': 'pos systems', 'postgres': 'postgresql', 'power shell': 'powershell', 'powerbi': 'power bi', 'preventative maintenance': 'preventive maintenance', 'primavera p6': 'primavera', 'product lifecycle management': 'plm', 'product roadmap': 'roadmapping', 'product roadmaps': 'roadmapping', 'programmable logic controllers': 'plc', 'protocol buffers': 'protobuf', 'ptc creo': 'creo', 'pyspark': 'spark', 'rails': 'ruby on rails', 'react.js': 'react', 'reactjs': 'react', 'read blueprints': 'blueprint reading', 'reading blueprints': 'blueprint reading', 'red hat enterprise linux': 'linux', 'red team': 'red teaming', 'red team operations': 'red teaming', 'registered medical assistant': 'medical assistant certification', 'registered nurse': 'rn license', 'registered nurse (rn)': 'rn license', 'registered nurses': 'rn license', 'rest api': 'rest apis', 'restful': 'rest apis', 'restful api': 'rest apis', 'restful apis': 'rest apis', 'restful services': 'rest apis', 'restful web services': 'rest apis', 'retrieval augmented generation': 'rag', 'rhel': 'linux', 'rn': 'rn license', 'rn licence': 'rn license', 'roadmaps': 'roadmapping', 'ros 2': 'ros', 'ros2': 'ros', 'rustlang': 'rust', 'sales navigator': 'linkedin sales navigator', 'sales prospecting': 'prospecting', 'sarbanes oxley': 'sox', 'scrum': 'agile', 'search engine optimization': 'seo', 'sem': 'search engine marketing', 'sfdc': 'salesforce', 'shell scripting': 'bash', 'shell scripts': 'bash', 'shrm cp': 'shrm', 'shrm scp': 'shrm', 'sklearn': 'scikit learn', 'smaw': 'stick welding', 'soc2': 'soc 2', 'social media': 'social media marketing', 'social media campaigns': 'social media marketing', 'social media content': 'social media marketing', 'social media management': 'social media marketing', 'social media strategies': 'social media marketing', 'social media strategy': 'social media marketing', 'software supply chain': 'supply chain security', 'software supply chain security': 'supply chain security', 'spark sql': 'spark', 'spark streaming': 'spark', 'spc': 'statistical process control', 'sphr': 'phr', 'spring': 'spring boot', 'state bar': 'bar admission', 'statistical analysis': 'statistics', 'statistical modeling': 'statistics', 'supplier management': 'vendor management', 'supply chain': 'supply chain management', 'supply chain attack': 'supply chain security', 'supply chain attacks': 'supply chain security', 'supply chain compromise': 'supply chain security', 'supply chain compromises': 'supply chain security', 'systemverilog': 'verilog', 't sql': 'sql', 'tailwind css': 'tailwind', 'tailwindcss': 'tailwind', 'tax compliance': 'tax preparation', 'tax returns': 'tax preparation', 'teacher certification': 'teaching license', 'teaching certificate': 'teaching license', 'teaching certification': 'teaching license', 'teaching credential': 'teaching license', 'telemedicine': 'telehealth', 'tenable': 'nessus', 'threat modelling': 'threat modeling', 'threat models': 'threat modeling', 'tig': 'tig welding', 'transportation logistics': 'logistics management', 'travel coordination': 'travel arrangements', 'travel planning': 'travel arrangements', 'ts': 'typescript', 'ubuntu': 'linux', 'unix': 'linux', 'unix shell': 'bash', 'venipuncture': 'phlebotomy', 'visual merchandising': 'merchandising', 'vsphere': 'vmware', 'vue.js': 'vue', 'vuejs': 'vue', 'warehouse management': 'warehouse management systems', 'warehouse management system': 'warehouse management systems', 'wasm': 'webassembly', 'wiring diagrams': 'electrical schematics', 'wms': 'warehouse management systems', 'xdr': 'edr' };

function readyProfile(data) {
	if (!data) return null;
	var skills = {};
	(data.skills || []).forEach(function(skill) {
		(/^\s*c\s*\/\s*c\+\+\s*$/i.test(skill) ? ['C', 'C++'] : [skill]).forEach(function(name) { skills['=' + plainSkill(name)] = true; });
	});
	return Object.assign({}, data, { skillSet: skills });
}

// "k8s" is Kubernetes, and "Spark" is Apache Spark.
function plainSkill(name) {
	var plain = function(text) { return text.replace(/^(?:apache|microsoft|hashicorp) /, ''); };
	name = plain(String(name).trim().toLowerCase().replace(/[\s\/-]+/g, ' '));
	return Object.prototype.hasOwnProperty.call(skillAliases, name) ? skillAliases[name] : name;
}

// Whether a job is in a place: true, false, or null when it doesn't say where.
function placeFits(taggedJob, place) {
	var clean = function(text) { return String(text || '').toLowerCase().replace(/d\.c\./g, 'dc').replace(/\s+/g, ' ').trim(); };
	var states = taggedJob.tags.states || [], location = clean(taggedJob.job.location);
	if (!states.length && !location.replace(/\b(?:united states(?: of america)?|usa?|remote|hybrid|in[- ]office|on-?site|office|n\/a|multiple|various|several|locations?|flexible|anywhere|nationwide|north america|within|in|the|or|and)\b|u\.s\.(?:a\.)?/g, '').replace(/[^\p{L}]/gu, '')) return null;
	var text = clean(place).replace(/,? (?:usa?|united states)$/, '');
	if (/^(?:usa?|united states)$/.test(text)) return !taggedJob.job.international;
	if (/^washington,? dc$/.test(text)) text = 'dc';
	// New York alone is the state, as in the filter.
	if (/^(?:nyc|new york city|new york, (?:ny|new york))$/.test(text)) return /\bnyc\b|\bnew york(?: city|,? (?:ny|new york)\b)|\b(?:manhattan|brooklyn)\b|(?:^|[;|\/(•]\s*|\b(?:greater|or|and) )new york(?! state)\b/.test(location);
	var state = stateCode(text), parts = text.split(/\s*,\s*/);
	if (state) return states.indexOf(state) !== -1;
	state = parts.length === 2 ? stateCode(parts[1]) : '';
	if (state && states.indexOf(state) === -1) return false;
	return (' ' + location.replace(/[^\p{L}\p{N}]+/gu, ' ') + ' ').indexOf(' ' + (state ? parts[0] : text).replace(/[^\p{L}\p{N}]+/gu, ' ').trim() + ' ') !== -1;
}

// How a job compares: only with what it says, and nothing it leaves open counts
// against anyone. A stop is something the person can't meet at all.
function fitOf(taggedJob, details, p) {
	var met = 0, named = 0, have = [], missing = [], gaps = [], stops = [], score = 0;
	var check = function(ok, stop) {
		named++;
		if (ok) met++; else stops.push(stop);
	};
	var skills = details.skills || [];
	if ((p.skills || []).length && skills.length) {
		skills.forEach(function(skill) { (p.skillSet['=' + plainSkill(skill)] ? have : missing).push(skill); });
		named += skills.length;
		met += skills.length - missing.length;
		score += 60 * (skills.length - missing.length + 0.5) / (skills.length + 1); // 7 of 8 says more than 1 of 1.
	} else score += 20;
	if (details.years && p.years !== undefined && p.years !== null) {
		named++;
		// Someone with far more experience than a job asks for probably wants a bigger one.
		if (p.years >= details.years) { met++; score += 15 - Math.min(10, 2 * Math.max(0, p.years - details.years - 4)); }
		else { gaps.push('Asks for ' + details.years + '+ years'); score -= Math.min(30, 10 * (details.years - p.years)); }
	}
	if (details.clearance === 'active' && p.clearance) check(p.clearance === 'active', 'Needs a clearance now');
	if (details.clearance === 'helpful' && p.clearance === 'active') score += 5;
	if (p.permission) {
		if (details.clearance === 'obtain') check(p.permission === 'citizen' || p.clearance === 'active', 'Needs someone who can get a clearance');
		if (details.citizen === 'citizen') check(p.permission === 'citizen', 'US citizens only');
		if (details.citizen === 'person') check(p.permission !== 'visa', 'US citizens and green card holders only');
		if (details.citizen === 'export') {
			named++;
			if (p.permission !== 'visa') met++;
			else { gaps.push('Would need an export authorization'); score -= 15; }
		}
		if (p.permission === 'visa' && details.visa) check(details.visa === 'yes', 'No visa sponsorship');
	}
	var places = p.places || [], suits = 0;
	if (places.length || p.remote) {
		var found = places.map(function(place) { return placeFits(taggedJob, place); });
		if (p.remote && taggedJob.tags.is_remote || found.indexOf(true) !== -1) { score += 15; suits++; }
		else if (placeFits(taggedJob, '') !== null) { gaps.push(places.length ? 'Not in your places' : 'Not remote'); score -= 30; }
	}
	if (p.pay && taggedJob.tags.pay_high && !taggedJob.job.international) {
		if (taggedJob.tags.pay_high >= p.pay) { score += 10; suits++; }
		else { gaps.push('Pays less than you want'); score -= 25; }
	}
	// Someone who gives skills or years wants to know about those first.
	var asked = (p.skills || []).length || p.years !== undefined && p.years !== null;
	var judged = asked ? (p.skills || []).length && skills.length || details.years && p.years !== undefined && p.years !== null : named + suits;
	// Three skills in common, or all of them for someone who gives fewer. Without
	// this, a job that names one common skill would match as well as any.
	var mine = Object.keys(p.skillSet || {}).length, enough = have.length >= Math.min(3, mine);
	return {
		met: met, named: named, have: have, missing: missing, gaps: gaps, stops: stops, score: score - 1000 * stops.length,
		good: !!judged && !stops.length && !gaps.length && enough && met * 4 >= named * 3
	};
}

// A role fits as well as its best listing. A listing without a description uses
// another one's, as the card does. The place is named when it isn't the card's.
function fitOfRole(jobs, p) {
	var says = function(j) { return j.job.details && Object.keys(j.job.details).length; };
	var described = describedListing(jobs), shown = mainListing(jobs), best = null;
	[shown].concat(jobs).forEach(function(j) {
		var fit = fitOf(j, says(j) ? j.job.details : described ? described.job.details : {}, p);
		if (!best || fit.score > best.score || fit.score === best.score && fit.good && !best.good) {
			best = fit;
			best.place = j.job.location !== shown.job.location ? j.job.location : '';
		}
	});
	return best;
}

function renderFit(fit) {
	if (!fit) return '';
	var parts = fit.stops.concat(fit.gaps);
	var some = function(skills) { return skills.slice(0, 4).join(', ') + (skills.length > 4 ? ' and ' + (skills.length - 4) + ' more' : ''); };
	if (fit.have.length) parts.push('You have: ' + some(fit.have));
	if (fit.missing.length) parts.push('Missing: ' + some(fit.missing));
	if (!fit.named && !parts.length) return '';
	return '<p class="job-fit' + (fit.good ? ' good' : '') + '">' + (fit.place ? 'In ' + escapeHtml(fit.place) + ': ' : '') + (fit.named ? '<strong>You match ' + Number(fit.met) + ' of ' + Number(fit.named) + '</strong> ' + (fit.named === 1 ? 'thing' : 'things') + ' we could compare. ' : '') + escapeHtml(parts.join('. ')) + (parts.length ? '.' : '') + '</p>';
}

function useProfile(data, chosen) {
	profile = readyProfile(data);
	var sort = document.getElementById('filter-sort'), option = sort.querySelector('[value=fit]');
	option.hidden = option.disabled = !profile;
	document.getElementById('filter-fit-group').style.display = profile ? '' : 'none';
	if (!profile) document.getElementById('filter-fit').checked = false;
	if (profile && (chosen || !new URLSearchParams(location.hash.slice(1)).get('sort') && keptSort() === 'fit')) sort.value = 'fit';
	else if (!profile && (sort.value === 'fit' || sort.selectedIndex < 0)) sort.value = 'salary_high';
	if (profile && !chosen) { try { document.getElementById('filter-fit').checked = sessionStorage.getItem('good-fits') === '1'; } catch (err) {} }
	if (!resultsCleared && allJobs.length) applyFilters();
	else showResumeStrip();
}

function keptSort() { try { return localStorage.getItem('sort'); } catch (err) { return ''; } }

function keepSort() {
	try { localStorage.setItem('sort', document.getElementById('filter-sort').value); } catch (err) {}
}

function localProfile(data) {
	try {
		if (data === undefined) return JSON.parse(localStorage.getItem('profile') || 'null');
		if (data) localStorage.setItem('profile', JSON.stringify(data)); else localStorage.removeItem('profile');
	} catch (err) {}
	return null;
}

var foundProfile = null; // Made in this browser before signing in, perhaps by someone else.

var profileState = 'loading', profileWanted = cameForResume; // Wanted: open the panel once it is here.
var profileDraft = false; // The form holds changes that aren't saved.

function loadProfile() {
	foundProfile = null;
	profileState = 'loading';
	keepResumeText(''); // It may be someone else now.
	if (!isAuthenticated) { useProfile(localProfile()); profileLoaded(); return; }
	fetch('/api/profile', { credentials: 'same-origin' }).then(alertReply).then(function(data) {
		matchDays = data.matches || [];
		useProfile(data.profile);
		foundProfile = data.profile ? null : localProfile();
		profileLoaded();
	}).catch(function(err) { profileState = 'failed'; profileWanted = false; showResumeStrip(); alertFailed('Your profile is unavailable', err); });
}

function profileLoaded() {
	profileState = 'ready';
	showResumeStrip();
	recordMatches();
	if (profileWanted) { profileWanted = false; toggleProfile(); }
}

function useFoundProfile(use) {
	if (use) { fillProfileForm(foundProfile); profileDraft = true; }
	else localProfile(null);
	foundProfile = null;
	showResumeStrip();
	showInsights();
	document.getElementById('profile-found').classList.add('hidden');
	document.getElementById('profile-skills').focus();
}

// Without a profile there is no best fit to sort by.
function checkFitSort() {
	var sort = document.getElementById('filter-sort');
	if (!profile && sort.value === 'fit') sort.value = 'salary_high';
}

function toggleProfile() {
	var panel = document.getElementById('profile-panel');
	if (!panel.classList.contains('hidden')) { closeProfile(); return; }
	if (profileState !== 'ready') { // An empty form could replace the saved profile.
		profileWanted = true;
		if (profileState === 'failed') loadProfile();
		return;
	}
	// Another panel took its place, so what was typed is still there.
	if (!profileDraft) fillProfileForm(profile || {});
	document.getElementById('profile-found').classList.toggle('hidden', !foundProfile);
	document.getElementById('profile-where').textContent = !isAuthenticated ? 'Saved in this browser only, and never sent to us. Sign in to keep it with your account.'
		: 'Saved to your account when you press Save. Only you can see it.';
	document.getElementById('profile-delete').classList.toggle('hidden', !profile);
	document.getElementById('profile-btn').setAttribute('aria-expanded', 'true');
	document.getElementById('profile-intro').classList.toggle('hidden', !!profile);
	document.getElementById('resume-choose').textContent = profile ? 'Choose a newer resume' : 'Choose your resume';
	document.getElementById('profile-details').open = !profile || profileDraft;
	if (!resumeText) showKeptFeedback();
	revealPanel(panel);
	showInsights();
}

function openResume() {
	if (document.getElementById('profile-panel').classList.contains('hidden')) toggleProfile();
	else revealPanel(document.getElementById('profile-panel'));
}

function closeProfile() {
	stopResumeReader();
	profileDraft = false;
	document.getElementById('resume-text').value = '';
	resumeStatus('');
	document.getElementById('profile-panel').classList.add('hidden');
	document.getElementById('profile-btn').setAttribute('aria-expanded', 'false');
	document.getElementById('profile-btn').focus({ preventScroll: true });
}

function fillProfileForm(p) {
	document.getElementById('profile-years').value = p.years === undefined || p.years === null ? '' : p.years;
	document.getElementById('profile-skills').value = (p.skills || []).join(', ');
	document.getElementById('profile-clearance').value = p.clearance || '';
	document.getElementById('profile-permission').value = p.permission || '';
	document.getElementById('profile-places').value = (p.places || []).join('; ');
	document.getElementById('profile-remote').checked = !!p.remote;
	document.getElementById('profile-pay').value = p.pay ? p.pay.toLocaleString('en-US') : '';
}

// "Austin, TX; Denver" and "Austin, TX, Denver" are both two places.
function splitPlaces(text) {
	var places = [];
	text.split(/[;\n]/).forEach(function(part) {
		var last = -1;
		part.split(',').map(function(name) { return name.trim(); }).filter(Boolean).forEach(function(name) {
			var before = last < 0 ? '' : places[last].toLowerCase(), code = stateCode(name.toLowerCase().replace(/\./g, ''));
			var country = /^(?:usa?|united states|canada|uk|united kingdom|england|ireland|germany|france|india|australia)$/i.test(name);
			// "Texas, Nevada" are two states, and "New York, NY" and "Washington, DC" cities.
			if (before && (country && before !== 'remote' || code && before.indexOf(',') < 0 && (!stateCode(before) || code === stateCode(before) && name.length < 3 || before === 'washington' && code === 'DC'))) places[last] += ', ' + name;
			else last = places.push(name) - 1;
		});
	});
	return places;
}

// --- Filling in the profile from a resume ---

var resumeReader = null; // At work on one, or null.

function resumeStatus(text) { document.getElementById('resume-status').textContent = text; }

function stopResumeReader() {
	if (!resumeReader) return;
	clearTimeout(resumeReader.timer);
	resumeReader.worker.terminate();
	resumeReader = null;
}

// The resume is read by a worker that can't reach the network or this page
// (resume/reader.mjs). The file is never sent, and what comes back is only text,
// which leaves this page only when someone asks for feedback.
function readResume(resume) {
	stopResumeReader();
	keepResumeText('');
	if (resume.file && resume.file.size > 10 * 1024 * 1024) { resumeStatus('That file is over 10 MB. Try a smaller one, or paste the text.'); return; }
	var fail = function() { stopResumeReader(); resumeStatus('Your resume could not be read. ' + (resume.file ? 'Try pasting the text, or fill' : 'Fill') + ' in the form below instead.'); };
	var modern = false, options = { get type() { modern = true; return 'module'; } }; // Older browsers don't ask for the type.
	try { resumeReader = { worker: new Worker('{{RESUME_READER}}', options) }; } catch (err) {}
	if (!resumeReader) { fail(); return; }
	if (!modern) { stopResumeReader(); resumeStatus('This browser is too old to read a resume. Fill in the form below instead.'); return; }
	resumeStatus('Reading your resume...');
	resumeReader.timer = setTimeout(fail, 30000); // A file made to keep it busy ends here.
	resumeReader.worker.onerror = fail;
	resumeReader.worker.onmessage = function(event) {
		var reply = event.data || {};
		if (!reply.found && !reply.problem) return; // PDF.js announcing itself.
		stopResumeReader();
		if (reply.problem) { resumeStatus(String(reply.problem).slice(0, 200)); return; }
		document.getElementById('resume-text').value = '';
		resumeStatus(addResume(reply.found));
		keepResumeText(reply.found.text, reply.found.mentions);
	};
	resumeReader.worker.postMessage({ resume: resume });
}

function chooseResume(input) {
	var file = input.files[0];
	input.value = ''; // Choosing the same file again reads it again.
	if (file) readResume({ file: file });
}

function pasteResume() {
	var text = document.getElementById('resume-text').value.trim();
	if (text) readResume({ text: text }); else resumeStatus('Paste the text of your resume first.');
}

// Adds what was found to the form, for the visitor to check, and says so.
function addResume(found) {
	var field = document.getElementById('profile-skills');
	var skills = field.value.split(/[,;\n]/).map(function(skill) { return skill.trim(); }).filter(Boolean), have = {};
	skills.forEach(function(skill) { have['=' + plainSkill(skill)] = true; });
	var read = (Array.isArray(found.skills) ? found.skills : []).map(String), added = read.filter(function(skill) { return !have['=' + plainSkill(skill)]; });
	var left = Math.max(0, skills.length + added.length - 60);
	field.value = skills.concat(added).slice(0, Math.max(60, skills.length)).join(', ');
	var years = Number.isInteger(found.years) && found.years >= 0 && found.years <= 60 ? found.years : null;
	var typed = document.getElementById('profile-years'), kept = years !== null && typed.value.trim() !== '' && typed.value.trim() !== String(years);
	if (years !== null && !kept) typed.value = years;
	profileDraft = true;
	document.getElementById('profile-details').open = true;
	showInsights();
	if (!read.length && years === null) return 'We found no skills or job dates we know in it. You can fill in the form below instead.';
	var parts = [];
	if (read.length) parts.push(read.length + (read.length === 1 ? ' skill' : ' skills') + (added.length < read.length ? ' (' + added.length + ' new)' : ''));
	if (years !== null) parts.push((years ? years + (years === 1 ? ' year' : ' years') : 'less than a year') + ' of experience' + (found.from === 'dates' ? ', counted from your job dates' : ''));
	return 'Found ' + parts.join(' and ') + '. ' + (kept ? 'We kept the ' + typed.value.trim() + ' you had for years. ' : '') + (left ? 'The list holds 60 skills, so ' + left + ' did not fit. ' : '') + 'Check them below, then save.';
}

// --- Feedback on a resume, from a model on Ollama ---

var feedbackOn = false; // Whether this site can ask for it.
var resumeText = '', feedbackAsked = 0; // The text stays in memory, and only until the page is left.

function keepResumeText(text, mentions) {
	if (text !== resumeText || mentions) { resumeMentions = readMentions(mentions); showTailoring(); }
	resumeText = typeof text === 'string' ? text : '';
	feedbackAsked++; // An answer still on its way is about another resume.
	document.getElementById('feedback-box').classList.toggle('hidden', !feedbackOn || !resumeText);
	document.getElementById('feedback-status').textContent = '';
	document.getElementById('feedback-answer').textContent = '';
	document.getElementById('feedback-btn').disabled = false;
	['feedback-btn', 'feedback-hint'].forEach(function(id) { document.getElementById(id).classList.toggle('hidden', !resumeText); });
	document.getElementById('feedback-forget').classList.add('hidden');
}

// The last feedback stays in this browser, for the account that asked for it.
function keptFeedback(data) {
	try {
		if (data) localStorage.setItem('resume-feedback', JSON.stringify(data));
		else if (data === null) localStorage.removeItem('resume-feedback');
		var kept = JSON.parse(localStorage.getItem('resume-feedback') || 'null');
		return kept && kept.who === currentUser && Array.isArray(kept.sections) ? kept : null;
	} catch (err) { return null; }
}

function showKeptFeedback() {
	var kept = feedbackOn && isAuthenticated ? keptFeedback() : null;
	if (!kept) return;
	document.getElementById('feedback-box').classList.remove('hidden');
	document.getElementById('feedback-answer').innerHTML = renderFeedback(kept.sections);
	document.getElementById('feedback-status').textContent = 'Your AI feedback from ' + new Date(kept.when).toLocaleDateString([], { month: 'long', day: 'numeric', year: 'numeric' }) + ', kept in this browser only. Written by an AI, which can be wrong. Compared with: ' + String(kept.jobs) + '. For new feedback, choose your resume again.';
	document.getElementById('feedback-forget').classList.remove('hidden');
}

function forgetFeedback() {
	keptFeedback(null);
	keepResumeText(resumeText);
}

// The jobs in the list being shown that fit best, by what the form says now.
// LinkedIn's aren't sent on, and a job that says nothing can't be compared.
function feedbackJobs(jobs, p) {
	var filter = readFilters();
	var groups = groupJobs(jobs.filter(function(j) {
		var asks = j.job.details || {};
		return j.job.source !== 'linkedin' && ((asks.skills || []).length || (asks.needs || []).length) && matchesFilters(j, filter);
	}));
	groups.forEach(function(group) { group.fit = fitOfRole(group.jobs, p); });
	// A job that names three common skills says less than one that shares ten.
	var shared = function(group) { return group.fit.score + 3 * Math.min(10, group.fit.have.length); };
	groups.sort(function(a, b) { return shared(b) - shared(a); });
	var companies = {};
	return groups.filter(function(group) { // Not all from one company.
		var name = '=' + group.jobs[0].job.company;
		companies[name] = (companies[name] || 0) + 1;
		return companies[name] <= 2;
	}).slice(0, 8).map(function(group) {
		var job = group.jobs[0].job;
		return { company: job.company, title: job.title, years: job.details.years || 0, skills: (job.details.skills || []).slice(0, 15), needs: (job.details.needs || []).slice(0, 5) };
	});
}

function askFeedback() {
	var say = function(text) { document.getElementById('feedback-status').textContent = text; };
	if (!resumeText) return;
	if (!isAuthenticated) { say('Sign in to get feedback, then choose your resume again.'); return; }
	var read = readProfileForm();
	if (read.problem) { say(read.problem); return; }
	var jobs = feedbackJobs(viewingSearchResults ? currentSearchResults : allJobs, readyProfile(read.profile));
	if (!jobs.length) { say('No job in this list says enough to compare with. Try other filters or another list.'); return; }
	var button = document.getElementById('feedback-btn'), answer = document.getElementById('feedback-answer'), asked = ++feedbackAsked;
	button.disabled = true;
	answer.textContent = '';
	say('Comparing your resume with ' + jobs.length + (jobs.length === 1 ? ' job' : ' jobs') + '. This can take a minute or two...');
	fetch('/api/resume/feedback', {
		method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ resume: resumeText, jobs: jobs })
	}).then(alertReply).then(function(reply) {
		if (asked !== feedbackAsked) return;
		button.disabled = false;
		var names = jobs.map(function(job) { return job.title + ' at ' + job.company; }).join('; ');
		answer.innerHTML = renderFeedback(reply.sections || []);
		say('Written by an AI, which can be wrong. Only use what is true for you. Compared with: ' + names + '. Kept in this browser until you delete it or log out.');
		if (keptFeedback({ who: currentUser, when: Date.now(), sections: reply.sections || [], jobs: names })) document.getElementById('feedback-forget').classList.remove('hidden');
	}).catch(function(err) {
		if (asked !== feedbackAsked) return;
		button.disabled = false;
		say(err && err.message || 'Feedback is unavailable right now.');
	});
}

function renderFeedback(sections) {
	return sections.map(function(section) {
		return '<h3>' + escapeHtml(section.heading) + '</h3><ul>' + (section.points || []).map(function(point) { return '<li>' + escapeHtml(point) + '</li>'; }).join('') + '</ul>';
	}).join('');
}

function readProfileForm() {
	var value = function(id) { return document.getElementById('profile-' + id).value.trim(); };
	var list = function(text, breaks) { return text.split(breaks).map(function(part) { return part.trim(); }).filter(Boolean); };
	var years = value('years'), pay = readAmount(value('pay'));
	if (years && !(/^\d+$/.test(years) && years <= 60)) return { problem: 'Write years of experience as a whole number.' };
	if (isNaN(pay) || pay && pay < 1000) return { problem: 'Write the pay as a yearly amount, e.g. 150k.' };
	var made = {
		skills: list(value('skills'), /[,;\n]/).slice(0, 60), clearance: value('clearance'), permission: value('permission'),
		places: splitPlaces(value('places')).slice(0, 10), remote: document.getElementById('profile-remote').checked, pay: pay
	};
	if (years) made.years = Number(years);
	if (!years && !made.skills.length && !made.clearance && !made.permission && !made.places.length && !made.remote && !pay) return { problem: 'Fill in at least one thing.' };
	return { profile: made };
}

function saveProfile() {
	var read = readProfileForm();
	if (read.problem) { showToast('error', 'Profile not saved', read.problem); return; }
	var done = function(saved) {
		closeProfile();
		useProfile(saved, true);
		keepSort();
		showToast('success', 'Profile saved', 'Jobs that fit best now come first.');
	};
	if (!isAuthenticated) { localProfile(read.profile); done(read.profile); return; }
	fetch('/api/profile', {
		method: 'PUT', credentials: 'same-origin',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(read.profile)
	}).then(alertReply).then(function(data) { localProfile(null); matchDays = data.matches || []; matchesSent = 'edited'; done(data.profile); })
		.catch(function(err) { alertFailed('Profile not saved', err); });
}

function deleteProfile() {
	var done = function() {
		localProfile(null);
		forgetFeedback();
		keepResumeText('');
		forgetMatches();
		closeProfile();
		useProfile(null);
		showToast('info', 'Profile deleted', 'Jobs are in their usual order again.');
	};
	if (!isAuthenticated) { done(); return; }
	fetch('/api/profile', { method: 'DELETE', credentials: 'same-origin' }).then(alertReply).then(done)
		.catch(function(err) { alertFailed('Profile not deleted', err); });
}
