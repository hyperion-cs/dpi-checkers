import { computed, inject, ref, shallowRef, watch } from 'vue';
import { createSocket } from 'win98/socket';
import { socketPath } from '../api-paths.js';
import { readReportFile } from '../reports/report-file.js';
import { reportSteps } from '../reports/report-steps.js';

const commandTimeout = 10_000;
const invalidMessageCloseCode = 4_000;
const commandErrors = new Map([
  ['invalid_command', 'Invalid command.'],
  ['check_unavailable', 'Check unavailable.'],
  ['check_running', 'A check is already running.'],
  ['server_stopping', 'The server is shutting down.'],
  ['run_unavailable', 'Run unavailable.'],
  ['checks_stopping', 'Checks are still stopping. Try again.'],
]);

export const appStateKey = Symbol('app state');
export const useAppState = () => inject(appStateKey);

export const createAppState = router => {
  const importedReport = shallowRef();
  const snapshot = shallowRef();
  const route = router.currentRoute;
  const liveRun = computed(() => snapshot.value?.run ? normalizeRun(snapshot.value.run) : undefined);
  const checks = computed(() => snapshot.value?.checks ?? []);
  const version = computed(() => snapshot.value?.version);
  const serverInfo = computed(() => snapshot.value?.server);
  const starting = ref(false);
  const stoppingRunId = ref();
  const waitingForSnapshot = ref(true);
  const loadError = ref('');
  const importError = ref('');
  let importSequence = 0;
  let disposed = false;

  const { connected, connect, send, dispose: disposeSocket } = createRunSocket({
    onOpen() {
      loadError.value = '';
      waitingForSnapshot.value = true;
    },
    onState(state) {
      snapshot.value = state;
      if (state.run?.status !== 'running' || state.run.run_id !== stoppingRunId.value) stoppingRunId.value = undefined;
      loadError.value = '';
      waitingForSnapshot.value = false;
    },
  });
  const ready = computed(() => connected.value && !waitingForSnapshot.value);
  const loading = computed(() => connected.value && !ready.value);
  const canStart = computed(() => ready.value && !starting.value && liveRun.value?.status !== 'running');
  const canStop = computed(() => ready.value && liveRun.value?.status === 'running' && stoppingRunId.value == null);
  const unwatchReportRoute = watch(() => route.value.name, name => {
    loadError.value = '';
    if (name === 'report' && !importedReport.value) void router.replace({ name: 'checks' });
  }, { immediate: true });

  const start = async check => {
    if (!canStart.value) return;
    const source = router.currentRoute.value;
    loadError.value = '';
    starting.value = true;
    try {
      // A successful reply includes the authoritative run before this await resumes.
      await send('start', { check: check.id });
      if (router.currentRoute.value === source) await router.push({ name: 'run' });
    } catch (error) {
      loadError.value = error.message;
    } finally {
      starting.value = false;
    }
  };

  const stop = async run => {
    if (!canStop.value || run.id !== liveRun.value?.id) return;
    stoppingRunId.value = run.id;
    loadError.value = '';
    try {
      await send('cancel', { run_id: run.id });
    } catch (error) {
      if (stoppingRunId.value === run.id) stoppingRunId.value = undefined;
      loadError.value = error.message;
    }
  };

  const importFile = async file => {
    if (!file) return;
    const request = ++importSequence;
    importError.value = '';
    let data;
    try {
      data = await readReportFile(file);
    } catch (error) {
      if (!disposed && request === importSequence) importError.value = error.message;
      return;
    }
    if (disposed || request !== importSequence) return;
    importedReport.value = {
      id: `file-${request}`, kind: 'all', data, steps: reportSteps(data), status: 'done',
      imported: true, fileName: file.name || 'Imported report',
    };
    await router.push({ name: 'report' });
  };

  const dispose = () => {
    disposed = true;
    unwatchReportRoute();
    disposeSocket();
  };

  return {
    liveRun, importedReport, checks, canStart, canStop, connected, version, serverInfo, loading, loadError, importError,
    connect, start, stop, shutdown: () => send('shutdown'), importFile, dispose,
  };
};

const normalizeRun = ({ run_id: id, ...data }) => ({ ...data, id });
const isRecord = value => value !== null && typeof value === 'object' && !Array.isArray(value);

const createRunSocket = ({ onOpen, onState }) => {
  const pending = new Map();
  let commandId = 0;

  const settle = (id, error) => {
    const request = pending.get(id);
    if (!request) return;
    pending.delete(id);
    clearTimeout(request.timer);
    if (error) request.reject(error);
    else request.resolve();
  };

  const socket = createSocket({
    endpoint: socketPath,
    onOpen,
    onDisconnect() {
      for (const id of pending.keys()) settle(id, new Error('Server disconnected.'));
    },
    onMessage(data) {
      let message;
      try {
        message = JSON.parse(data);
        if (!isRecord(message) || ('state' in message && (!isRecord(message.state)
          || !Array.isArray(message.state.checks) || (message.state.run != null && !isRecord(message.state.run))))) {
          throw new Error('Invalid server response.');
        }
      } catch {
        socket.close(invalidMessageCloseCode, 'Invalid message');
        return;
      }
      if (message.state) onState(message.state);
      settle(message.id, message.error ? new Error(commandErrors.get(message.error) ?? 'The command could not be completed.') : undefined);
    },
  });

  const send = (action, fields) => {
    if (!socket.connected.value) return Promise.reject(new Error('Server disconnected.'));
    const id = ++commandId;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => settle(id, new Error('The server did not respond.')), commandTimeout);
      pending.set(id, { resolve, reject, timer });
      try {
        socket.send(JSON.stringify({ ...fields, action, id }));
      } catch (error) {
        settle(id, error);
      }
    });
  };

  return { connected: socket.connected, connect: socket.connect, send, dispose: socket.dispose };
};
