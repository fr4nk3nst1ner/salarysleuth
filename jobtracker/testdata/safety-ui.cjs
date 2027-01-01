// Execute the actual shipped renderers. No browser or remote resources.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { source, shipped } = require('./page.cjs');
new vm.Script(source.replace('{{FIRST_LIST}}','{}').replace('{{APP_CONFIG}}','{}').replace('{{STATE_NAMES}}','{}'));
const elements = new Map();
function element() { return { textContent:'', innerHTML:'', className:'', appendChild(){}, classList:{add(){},remove(){}} }; }
const context = {
 document: {
  getElementById(id) { if(!elements.has(id)) elements.set(id,element()); return elements.get(id); },
  // Browser textContent serialization escapes text markup, but leaves quotes intact.
  createElement() {let text='';return {set textContent(value){text=value},get innerHTML(){return String(text).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;')}};}
 },
 URL, Date, console, setTimeout(){},
 appConfig:{Filters:{}},savedJobIDs:{},stageNames:{'':'Saved'},isAuthenticated:true,currentUser:'owner',
 viewingSearchResults:false,seenBefore:0,offerDrafts:{},offerPositions:{},claudeOn:true,offerMessages:{},offerAssumptions:'',savedJobs:[],
 formatHistoryTime:()=> 'Just now'
};
vm.createContext(context);
vm.runInContext(shipped('escapeHtml'),context);
const hostile = `"'><img src=x onerror=globalThis.compromised=true>&`;
assert.equal(context.escapeHtml(hostile),'&quot;&#39;&gt;&lt;img src=x onerror=globalThis.compromised=true&gt;&amp;','quotes must be escaped in attributes as well as text');
for(const name of ['postedPay','safeJobURL','jobLinkAttributes','mainListing','saveLabel','renderPlaces','describedListing','renderDetails','renderPast','renderFit','payContext','dayOf','timeAgo','isNewGroup','renderJobCard','shortPay','readAmount','offerTotals','dollars','offerText','offerNote','messageForm','offerForm','positionText','renderOffers','renderSavedJobsList','renderHistoryEntry','renderTokens','renderUsage','renderUsers','renderSchedules','showToast','handleDashboardAction']) {
 vm.runInContext(shipped(name),context);
}
for(const bad of ['javascript:alert(1)','data:text/html,bad','//evil.test','/relative','java\nscript:alert(1)',' https://user:password@example.test']) {
 assert.equal(context.safeJobURL(bad),'',bad);
}
assert.equal(context.safeJobURL('https://example.test/job?q="hello"'),'https://example.test/job?q=%22hello%22');
const job={id:hostile,company:hostile,title:hostile,location:hostile,url:'javascript:alert(1)',source:hostile,salary_range:hostile,posted:hostile,details:{years:hostile,clearance:hostile,citizen:hostile,visa:hostile,needs:[hostile],skills:Array(8).fill(hostile)}};
const tags={categories:[hostile],level:hostile,certifications:[hostile],exclude_reason:hostile,is_excluded:true};
const card=(...listings)=>context.renderJobCard({jobs:listings,firstSeen:Date.now()});
const outputs=[card({job,tags}),card({job,tags},{job:{...job,salary_range:'$2'},tags})];
assert.match(outputs[0],/badge-excluded/,'the default list marks excluded jobs');
context.viewingSearchResults=true;outputs.push(card({job,tags}));context.viewingSearchResults=false;
assert(!/excluded/.test(outputs[2]),'a search for another job is not judged by the security rules');
const unlisted=card({job:{...job,company:'Toast',salary_range:'$146,000 - $234,000',level_salary:'$723,456'},tags});
if(!unlisted.includes('$146,000 - $234,000')||!unlisted.includes('https://www.levels.fyi/companies/toast/salaries/')||!unlisted.includes('Check Levels.fyi')||unlisted.includes('723,456')) throw new Error('a card links to Levels.fyi and never shows an old estimate: '+unlisted);
const paid=card({job:{...job,salary_range:'$320,000 - $405,000'},tags});
assert(paid.includes('$320,000 - $405,000'),'posted pay shows');
assert(!/Not Available/.test(card({job:{...job,salary_range:'Not Available'},tags})),'no pay is not shown as pay');
const ranked=rank=>card({job:{...job,salary_range:'$1'},tags:{...tags,pay_rank:rank,pay_group:hostile,pay_employers:hostile}});
assert(ranked(92).includes('Top 10% pay')&&ranked(80).includes('Top 25% pay')&&ranked(50).includes('Typical pay')&&ranked(5).includes('Lower pay than most'));
assert(!paid.includes('pay-context'),'no comparison without enough similar jobs');outputs.push(ranked(92));
const past=card({job,tags:{...tags,company_page:hostile,past:{again:2,since:hostile,raised:1,lowered:hostile,pay_was:hostile}}});
assert(past.includes('Posted again 2 times')&&past.includes('Pay raised<')&&!past.includes('href="&quot;')&&!paid.includes('badge-past'),'what earlier scans saw');outputs.push(past);
context.renderSavedJobsList([{...job,job_id:hostile,saved_at:'2026-12-28',note:hostile,stage:hostile,stage_at:'2026-12-28'}]);outputs.push(elements.get('saved-jobs-list').innerHTML);
const offered={...job,job_id:hostile,saved_at:'2026-12-28',offer:{base:hostile,bonus_percent:hostile,equity:hostile,vesting:[hostile],startup:true}};
context.offerPositions[hostile]={role:hostile,level:hostile,state:hostile,companies:9,higher:9,low:1,high:2,examples:[{company:hostile,title:hostile,place:hostile,pay:hostile,url:'javascript:alert(1)'}]};
context.renderSavedJobsList([offered]);outputs.push(elements.get('saved-jobs-list').innerHTML);
context.savedJobs=[offered,offered];context.renderOffers();outputs.push(elements.get('offers').innerHTML);
outputs.push(context.renderFit({named:hostile,met:1,have:[hostile],missing:[hostile],gaps:[hostile],stops:[hostile],good:true}));
context.offerPositions[hostile]={reason:hostile};outputs.push(context.positionText(offered));
outputs.push(context.renderHistoryEntry({type:'custom_search',id:hostile,query:hostile,result_count:1,results_file:'one.json'},false));
outputs.push(context.renderHistoryEntry({type:'filter',filters:{category:hostile,level:hostile,certification:hostile,search_text:hostile,place:hostile,min_pay:hostile,max_years:hostile,posted_days:hostile,clearance:hostile,visa:hostile,skills:hostile,source:hostile,exclude_words:hostile},result_count:1},false));
vm.runInContext(source.match(/^var usageColumns = .*$/m)[0],context);
context.renderUsage({'2026-12-28':{counts:{visits:1200,opened:3},from:{google:2,[hostile]:1}},'2026-11-30':{counts:{visits:5}},'2026-11-29':{counts:{visits:7000}},'2026-01-01':{counts:{visits:9000}}},'2026-12-29');
assert.match(elements.get('usage-list').innerHTML,/Last 30 days<\/td><td>1,205<\/td>[^]*2026-12-28<\/td><td>1,200<\/td>[^]*Google 2/);
assert.doesNotMatch(elements.get('usage-list').innerHTML,/2026-11-30|9,000|7,000|8,205/);outputs.push(elements.get('usage-list').innerHTML);
context.renderTokens([{token:hostile,role:hostile,created_by:hostile,used:true,used_by:hostile}]);outputs.push(elements.get('tokens-list').innerHTML);
context.renderUsers([{username:hostile,role:hostile,created_by:hostile}]);outputs.push(elements.get('users-list').innerHTML);
context.renderSchedules([{id:hostile,name:hostile,query:hostile,schedule:hostile,hour:hostile,minute:hostile,last_result:hostile,last_run:'2026-12-28'}]);outputs.push(elements.get('schedules-list').innerHTML);
// Toast DOM text is escaped too, including server error messages.
context.document.createElement=()=>element();
const toast=context.showToast('error',hostile,hostile);outputs.push(toast.innerHTML);
for(const html of outputs) {
 assert(!html.includes('<img'), 'hostile markup interpreted');
 assert(!/\bonclick\s*=/.test(html),'generated inline handler remains');
 assert(!/href="(?:javascript|data):/i.test(html),'unsafe job link remains');
 assert(!html.includes(hostile),'raw hostile value remains');
}
let acted;
context.unsaveJob=id=>{acted=id};
const button={dataset:{action:'unsave',id:hostile}};
context.handleDashboardAction({target:{closest:()=>button},preventDefault(){}});
assert.equal(acted,hostile,'delegated action preserves data without executing it');
assert.equal(context.compromised,undefined);
console.log('PASS shipped hostile values: jobs, saved jobs, history, admin, schedules, toast, delegated actions');
