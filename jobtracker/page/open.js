function resetFilters() {
	document.getElementById('filter-category').value = '';
	document.getElementById('filter-level').value = '';
	document.getElementById('filter-cert').value = '';
	document.getElementById('filter-source').value = '';
	document.getElementById('filter-min-pay').value = '';
	['filter-place', 'filter-posted', 'filter-years', 'filter-clearance', 'filter-visa', 'filter-skills', 'skill-input'].forEach(function(id) { document.getElementById(id).value = ''; });
	document.getElementById('filter-new').checked = false;
	document.getElementById('filter-fit').checked = false;
	document.getElementById('filter-sort').value = profile ? 'fit' : 'salary_high';
	document.getElementById('filter-remote').checked = false;
	document.getElementById('filter-show-excluded').checked = false;
	document.getElementById('filter-salary-only').checked = false;
	document.getElementById('filter-exact-match').checked = false;
	document.getElementById('filter-exclude-words').value = '';
	var searchInput = document.getElementById('search-input');
	if (searchInput) searchInput.value = '';
	keepSort();
	applyFilters();
}

initFilters();
var cameForResume = location.hash === '#resume'; // From /resume. The filters replace the address below.
openLink();
applyFilters();
loadMainList(2);
window.addEventListener('hashchange', function() {
	if (location.hash === '#resume') { openResume(); return; }
	openLink(); checkFitSort(); applyFilters();
});
