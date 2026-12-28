// Failed schedule changes must be shown, never ignored. No browser or network.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('web.go', 'utf8');
function shipped(name) {
  const start = source.indexOf('\t\tfunction ' + name + '(');
  assert(start >= 0, name + ' exists');
  return source.slice(start, source.indexOf('\n\t\t}', start) + '\n\t\t}'.length);
}
const reply = (status, body) => ({ ok: status < 400, status, json: async () => { if (body === undefined) throw new Error('not JSON'); return body; } });
async function run(call, replies) {
  const toasts = [], rendered = [];
  const context = {
    fetch: async () => { const next = replies.shift(); if (next instanceof Error) throw next; return next; },
    showToast: (type, title, message) => toasts.push([type, title, message]),
    renderSchedules: list => rendered.push(list),
    confirm: () => true, JSON, Error,
  };
  vm.createContext(context);
  for (const name of ['alertReply', 'alertFailed', 'toggleSchedule', 'deleteSchedule']) vm.runInContext(shipped(name), context);
  call(context);
  await new Promise(resolve => setTimeout(resolve, 5));
  return { toasts, rendered };
}
(async () => {
  const list = [{ id: 'one', enabled: true }], failure = reply(500, { error: 'Cannot save alert settings' });
  const off = c => c.toggleSchedule('one', false), remove = c => c.deleteSchedule('one');
  for (const [label, call, replies] of [
    ['load fails', off, [reply(500, { error: 'Cannot load' })]],
    ['save fails', off, [reply(200, list), failure]],
    ['schedule is gone', off, [reply(200, [])]],
    ['delete fails', remove, [failure]],
    ['reply is not JSON', remove, [reply(502)]],
    ['connection lost', remove, [new Error('offline')]],
  ]) {
    const { toasts, rendered } = await run(call, replies);
    assert.equal(toasts.length, 1, label);
    assert.equal(toasts[0][0], 'error', label);
    assert(toasts[0][2], label + ' has a message');
    assert.equal(rendered.length, 0, label + ' leaves the list alone');
  }
  for (const [call, replies] of [[off, [reply(200, list), reply(200, { success: true, schedules: [] })]], [remove, [reply(200, { success: true, schedules: [] })]]]) {
    const { toasts, rendered } = await run(call, replies);
    assert.equal(toasts[0][0], 'success');
    assert.equal(rendered.length, 1);
  }
  // Midnight is a real hour, and an empty time is refused.
  for (const [time, want] of [['00:30', [0, 30]], ['09:05', [9, 5]], ['23:00', [23, 0]], ['', null]]) {
    const values = { 'sched-name': 'Check', 'sched-type': 'default', 'sched-query': '', 'sched-frequency': 'daily', 'sched-time': time };
    let sent = null;
    const context = {
      document: { getElementById: id => ({ value: values[id], checked: false }) },
      fetch: async (url, options) => { sent = JSON.parse(options.body); return reply(200, { schedules: [] }); },
      showToast() {}, renderSchedules() {}, alertReply: res => res.json(), alertFailed(title, err) { throw err; },
    };
    vm.createContext(context);
    vm.runInContext(shipped('addSchedule'), context);
    context.addSchedule();
    await new Promise(resolve => setTimeout(resolve, 5));
    assert.deepEqual(sent && [sent.hour, sent.minute], want, 'time ' + time);
  }
})().catch(err => { console.error(err); process.exit(1); });
