// Offer sums against figures worked out by hand, and what the form accepts.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { shipped } = require('./page.cjs');
const context = vm.createContext({ Math, Number, String });
for (const name of ['readAmount', 'readOffer', 'offerTotals', 'offerText']) vm.runInContext(shipped(name), context);
const worked = [
  [{ base: '150k', bonus: '15%', equity: '100,000', sign_on: '$10k' }, 207500, 200000],
  [{ base: '200000' }, 200000, 200000],
  [{ base: '120k', equity: '400k', vesting: '5, 15, 40, 40' }, 140000, 220000],
  [{ base: '180k', bonus: '20k', equity: '200k', vesting: '40/30/20/10', sign_on: '50k', benefits: '12k' }, 342000, 274500],
  [{ base: '100k', equity: '500k', vesting: '20 20 20 20 20' }, 200000, 200000],
  [{ base: '100k', equity: '300k', vesting: '33%, 33%, 33%' }, 200000, 175000],
  [{ base: '130k', equity: '80k', vesting: '100' }, 210000, 150000],
  [{ base: '140k', equity: '1m', vesting: '0, 50, 25, 25', sign_on: '20k', startup: true }, 160000, 395000],
  [{ base: '95,500', bonus: '10%', benefits: '8,250' }, 113300, 113300],
  [{ base: '160k', equity: '600k', vesting: '10,10,20,20,20,20', sign_on: '5k' }, 225000, 251250],
];
for (const [form, first, average] of worked) {
  const { offer, problem } = context.readOffer(form);
  assert.equal(problem, undefined);
  const total = context.offerTotals(offer);
  assert.deepEqual([Math.round(total.first), Math.round(total.average)], [first, average], JSON.stringify(form));
  // What the form shows again reads back as the same offer.
  assert.deepEqual(JSON.parse(JSON.stringify(context.readOffer(context.offerText(offer)).offer)), JSON.parse(JSON.stringify(offer)));
}
const startup = context.offerTotals(context.readOffer(worked[7][0]).offer);
assert.deepEqual([startup.firstWithout, startup.averageWithout], [160000, 145000]);
for (const form of [{ base: 'lots' }, { base: '-5' }, { base: '1e9' }, { bonus: 'x%' }, { equity: '1', vesting: '50, 40' }, { vesting: '25, a' }, { base: '150k-200k' },
  { base: '150.000' }, { base: '150.000,00' }, { base: '1,5m' }, { base: '95,5k' }, { base: '150,00' }, { base: '120' }, { base: '150k', bonus: '15' }, { base: '150k', sign_on: '10' }, { equity: '100k' }]) {
  assert(context.readOffer(form).problem, JSON.stringify(form));
}
assert.equal(context.readAmount('1.125m'), 1125000);
assert.equal(context.readAmount('$1,250,000'), 1250000);
assert.equal(context.readOffer({}).empty, true);
// An answer about an earlier figure is not shown beside the new one.
Object.assign(context, { offerPositions: { one: { base: 150000, reason: '', role: 'x', companies: 9, higher: 1, low: 1, high: 2 } } });
for (const name of ['escapeHtml', 'dollars', 'shortPay', 'positionText']) vm.runInContext(shipped(name), context);
assert.match(context.positionText({ job_id: 'one', offer: { base: 150000 } }), /1 of them posts a top above your base of \$150,000/);
assert.equal(context.positionText({ job_id: 'one', offer: { base: 500000 } }), '');
