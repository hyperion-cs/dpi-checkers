import assert from 'node:assert/strict';
import { ref, watch } from 'vue';
import test from 'node:test';
import { createAppState } from '../src/app/session/app-state.js';

import { createSocket } from 'win98/socket';

test('reloading stays on Menu and starting waits for the first snapshot', async (t) => {
  let socket;
  const originalWebSocket = globalThis.WebSocket;
  globalThis.WebSocket = class extends EventTarget {
    static OPEN = 1;
    readyState = 1;
    constructor() {
      super();
      socket = this;
    }

    send(data) {
      this.request = JSON.parse(data);
    }

    receive(message) {
      this.dispatchEvent(new MessageEvent('message', { data: JSON.stringify(message) }));
    }

    close() {}
  };
  t.after(() => { globalThis.WebSocket = originalWebSocket; });
  globalThis.window = { location: { href: 'http://localhost/' } };
  t.after(() => { delete globalThis.window; });
  const router = {
    currentRoute: ref({ name: 'checks' }),
    async push(view) { this.currentRoute.value = view; },
    async replace(view) { this.currentRoute.value = view; },
  };
  const state = createAppState(router);
  t.after(state.dispose);
  state.connect();
  socket.dispatchEvent(new Event('open'));
  assert.equal(state.canStart.value, false);

  const check = { id: 'all' };
  const run = { run_id: 'a'.repeat(32), kind: 'all', status: 'running' };
  const receive = (run, reply = {}) => socket.receive({ ...reply, state: { checks: [check], run } });
  receive({ ...run, status: 'done' });
  assert.equal(router.currentRoute.value.name, 'checks');
  assert.equal(state.liveRun.value.id, run.run_id);
  assert.equal(state.canStart.value, true);
  const started = state.start(check);
  const { id } = socket.request;
  await state.start(check);
  assert.equal(socket.request.id, id);

  receive(run, { id });
  await started;
  assert.equal(router.currentRoute.value.name, 'run');
  assert.equal(state.liveRun.value.id, run.run_id);
  assert.equal(state.canStart.value, false);

  receive({ ...run, status: 'done' });
  assert.equal(state.canStart.value, true);
  const fast = state.start(check);
  const done = { ...run, run_id: 'b'.repeat(32), status: 'done' };
  receive(done, { id: socket.request.id });
  await fast;
  assert.equal(state.liveRun.value.id, done.run_id);
  assert.equal(state.canStart.value, true);

  const startAvailability = [];
  t.after(watch(state.canStart, value => startAvailability.push(value), { flush: 'sync' }));
  socket.dispatchEvent(new Event('close'));
  state.connect();
  socket.dispatchEvent(new Event('open'));
  assert.deepEqual(startAvailability, [false]);
  assert.equal(state.canStart.value, false);
  assert.equal(state.loading.value, true);
  receive(run);
  assert.equal(state.canStop.value, true);
  assert.equal(state.canStart.value, false);

  const stopping = state.stop(state.liveRun.value);
  const stopRequest = socket.request;
  await state.stop(state.liveRun.value);
  assert.equal(socket.request, stopRequest);
  assert.equal(stopRequest.action, 'cancel');
  socket.receive({ id: stopRequest.id, error: 'run_unavailable' });
  await stopping;
  assert.equal(state.canStop.value, true);
  assert.equal(state.loadError.value, 'Run unavailable.');

  const retry = state.stop(state.liveRun.value);
  socket.receive({ id: socket.request.id });
  await retry;
  assert.equal(state.canStop.value, false);
  receive(run);
  assert.equal(state.canStop.value, false);
  receive({ ...run, status: 'stopped' });
  assert.equal(state.canStart.value, true);

  // Route navigation clears transient loadError and empty report file names fall back.
  await state.stop({ id: run.run_id });
  assert.equal(state.loadError.value, '');
  socket.dispatchEvent(new Event('open'));
  receive(run);
  const failStop = state.stop(state.liveRun.value);
  socket.receive({ id: socket.request.id, error: 'run_unavailable' });
  await failStop;
  assert.equal(state.loadError.value, 'Run unavailable.');
  await router.push({ name: 'server' });
  assert.equal(state.loadError.value, '');

  const unnamed = new File([JSON.stringify({ Version: 1, CidrWhitelist: { Status: { Code: 'NOT_DETECTED' } } })], '');
  await state.importFile(unnamed);
  assert.equal(state.importedReport.value.imported, true);
  assert.equal(state.importedReport.value.fileName, 'Imported report');
});

test('createSocket guards readyState and survives synchronous constructor errors', (t) => {
  let instance;
  let attempts = 0;
  const originalWebSocket = globalThis.WebSocket;
  globalThis.WebSocket = class extends EventTarget {
    static OPEN = 1;
    readyState = 0;
    constructor() {
      super();
      attempts++;
      if (attempts === 1) throw new Error('blocked');
      instance = this;
    }
    send() {}
    close() {}
  };
  t.after(() => { globalThis.WebSocket = originalWebSocket; });
  globalThis.window = { location: { href: 'http://localhost/' } };
  t.after(() => { delete globalThis.window; });

  const transport = createSocket({ endpoint: '/api' });
  t.after(transport.dispose);
  assert.doesNotThrow(() => transport.connect());
  assert.equal(attempts, 1);

  transport.connect();
  assert.equal(attempts, 2);
  instance.dispatchEvent(new Event('open'));
  assert.equal(transport.connected.value, true);
  assert.throws(() => transport.send('ping'), /disconnected/);
});
