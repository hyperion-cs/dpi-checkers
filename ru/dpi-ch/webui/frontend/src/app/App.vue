<script setup>
import { computed, onBeforeUnmount, onMounted, provide, ref, shallowRef, useTemplateRef, watch } from 'vue';
import { RouterView, useRoute, useRouter } from 'vue-router';
import Button from 'win98/Button';
import ConnectionButton from 'win98/ConnectionButton';
import Desktop from 'win98/Desktop';
import Dialog from 'win98/Dialog';
import MenuBar from 'win98/MenuBar';
import MessageIcon from 'win98/MessageIcon';
import PixelText from 'win98/PixelText';
import SoundButton from 'win98/SoundButton';
import StatusText from 'win98/StatusText';
import Tabs from 'win98/Tabs';
import TrayButton from 'win98/TrayButton';
import Window from 'win98/Window';
import WindowContent from 'win98/WindowContent';
import { reportDownloads } from './api-paths.js';
import appIcon from './assets/dpich.png';
import githubIcon from './assets/github.png';
import telegramIcon from './assets/telegram.png';
import ResultDialogs, { resultDialogsKey } from './results/dialogs/ResultDialogs.vue';
import RunToolbar from './results/RunToolbar.vue';
import { appStateKey, createAppState } from './session/app-state.js';
import { createCompletionSound } from './tray/completion-sound.js';

const appName = 'dpi-ch';
const aboutTitle = `About ${appName}`;
const repositoryUrl = 'https://github.com/hyperion-cs/dpi-checkers';
const links = [
  { id: 'github', label: 'GitHub Repository', icon: githubIcon, href: repositoryUrl },
  { id: 'telegram', label: 'Telegram Group', icon: telegramIcon, href: 'https://t.me/dpi_checkers' },
];

const router = useRouter();
const route = useRoute();
const sound = createCompletionSound();
const state = createAppState(router);
const { importError, liveRun, importedReport, loadError, connected, version } = state;
const desktop = useTemplateRef('desktop');
const scroll = useTemplateRef('scroll');
const filePicker = useTemplateRef('filePicker');

const hostModal = shallowRef();
const resultDetails = shallowRef();
const aboutOpen = ref(false);
const connectionOpen = ref(false);
const closeOpen = ref(false);
let resolveClose;

const startCheck = check => {
  if (!state.canStart.value) return;
  void sound.unlockSound();
  return state.start(check);
};

provide(appStateKey, { ...state, start: startCheck });
provide(resultDialogsKey, {
  showHostDetails: (host, tab = 'general') => { hostModal.value = { host, tab }; },
  showDetails: details => { resultDetails.value = details; },
});

const appTitle = computed(() => version.value ? `${appName} ${version.value}` : appName);
const views = computed(() => [
  ['checks', 'Menu'],
  ...(route.name === 'run' || liveRun.value ? [['run', 'Last check']] : []),
  ...(importedReport.value ? [['report', 'Report']] : []),
  ['server', 'Server'],
].map(([id, label]) => ({ id, label })));
const activeResult = computed(() => route.name === 'report' ? importedReport.value : liveRun.value);

const program = {
  id: 'dpich',
  label: appName,
  icon: appIcon,
  beforeClose: () => {
    closeOpen.value = true;
    return new Promise(resolve => { resolveClose = resolve; });
  },
  desktop: true,
  start: true,
};
const entries = [program, ...links.map(link => ({ ...link, desktop: true, start: true }))];
const menus = [
  { id: 'file', label: 'File', commands: [{ label: 'Import result file', action: () => filePicker.value?.click() }] },
  { id: 'help', label: 'Help', commands: [
    { label: 'Documentation', href: repositoryUrl + '/tree/main/ru/dpi-ch/docs' },
    { label: aboutTitle, action: () => { aboutOpen.value = true; } },
  ] },
];

const selectView = name => {
  if (name !== route.name) void router.push({ name });
};

const handleImport = event => {
  const [file] = event.target.files;
  event.target.value = '';
  void state.importFile(file);
};

const finishClose = event => {
  const confirmed = event.currentTarget.returnValue === 'yes';
  if (confirmed) window.close();
  resolveClose?.(confirmed);
  resolveClose = undefined;
};

const commandsFor = ({ surface, copy }) => {
  if (surface === 'tray') return [
    { label: 'Connection Status', action: () => { connectionOpen.value = true; } },
    { label: sound.enabled.value ? 'Mute Sounds' : 'Enable Sounds', action: sound.toggle },
  ];
  if (surface !== 'window') return undefined;
  const downloads = route.name === 'run' ? reportDownloads(liveRun.value) : [];
  const navigation = route.name === 'checks'
    ? importedReport.value && { label: 'Report', action: () => selectView('report') }
    : { label: 'Menu', action: () => selectView('checks') };
  return [copy, ...downloads, ...(navigation ? [navigation] : [])];
};

watch(appTitle, title => { document.title = title; }, { immediate: true });
watch([() => route.fullPath, () => route.name === 'checks' ? undefined : activeResult.value?.id],
  () => scroll.value?.reset(), { flush: 'post' });
watch(liveRun, (run, previous) => {
  if (previous?.status === 'running' && previous.id === run?.id &&
      run.status === 'done' && desktop.value?.isOpen(program.id)) {
    void sound.notify();
  }
}, { flush: 'sync' });

onMounted(state.connect);
onBeforeUnmount(() => {
  resolveClose?.(false);
  state.dispose();
  void sound.dispose();
});
</script>

<template>
  <Desktop ref="desktop" id="dpich-web" :entries="entries" :title="appName" :initial-window="program.id"
    id-prefix="dp-" storage-prefix="dpich" fullscreen :before-shutdown="state.shutdown" :commands-for="commandsFor"
    @pointerdown.capture="sound.unlockSound" @keydown.capture="sound.unlockSound">
    <template #window="{ controls }">
      <Window v-bind="controls" id="dp-window" :title="appTitle" :icon="appIcon">
        <MenuBar :items="menus" />
        <p v-if="loadError" id="dp-load-error" role="alert">
          <MessageIcon kind="error" /><PixelText>{{ loadError }}</PixelText>
          <Button variant="plain" class="dp-dismiss-error" aria-label="Dismiss error" label="×" @click="loadError = ''" />
        </p>
        <Tabs :items="views" :active="route.name" :label="`${appName} views`" @select="selectView">
          <RunToolbar v-if="route.name === 'run'" :run="liveRun" />
          <WindowContent ref="scroll" port-id="dp-window-scroll" :scrollable="route.name !== 'checks'">
            <RouterView v-slot="{ Component, route: current }">
              <KeepAlive :max="4">
                <component :is="Component" :key="current.name"
                  v-bind="['run', 'report'].includes(current.name) ? { run: activeResult } : {}" />
              </KeepAlive>
            </RouterView>
          </WindowContent>
        </Tabs>
        <input ref="filePicker" id="dp-import-file" type="file" hidden @change="handleImport">
      </Window>
    </template>
    <template #tray="{ activate }">
      <TrayButton id="dp-tray-app" secondary :label="`Open ${appName}`" :icon="appIcon" @click="activate(program.id)" />
      <ConnectionButton id="dp-tray-connection" :connected="connected" aria-haspopup="dialog" @click="connectionOpen = true" />
      <SoundButton id="dp-tray-sound" label="Completion sounds" :enabled="sound.enabled.value" @click="sound.toggle" />
    </template>
    <Dialog :open="!!importError" :width="340" title="Import ALL report" title-id="dp-import-error-title"
      close-label="Close import error" message-icon="error" aria-describedby="dp-import-error-message"
      @close="importError = ''">
      <p id="dp-import-error-message"><PixelText>{{ importError }}</PixelText></p>
    </Dialog>
    <Dialog v-model:open="aboutOpen" :width="340" id="dp-about" :title="aboutTitle" title-id="dp-about-title"
      :close-label="`Close ${aboutTitle}`">
      <div class="dp-about-content">
        <img class="dp-about-icon" :src="appIcon" width="32" height="32" alt="" draggable="false">
        <div>
          <p>
            <PixelText>{{ appName }}</PixelText><br>
            <template v-if="version"><PixelText>Version {{ version }}</PixelText><br></template>
            <PixelText>DPI comprehensive checker</PixelText>
          </p>
          <dl class="dp-about-details">
            <dt><PixelText>Project</PixelText></dt>
            <dd><a :href="repositoryUrl" target="_blank" rel="noopener"><PixelText>hyperion-cs/dpi-checkers</PixelText></a></dd>
            <dt><PixelText>License</PixelText></dt>
            <dd><PixelText>Apache License 2.0</PixelText></dd>
          </dl>
        </div>
      </div>
    </Dialog>
    <Dialog v-model:open="connectionOpen" class="dp-connection-dialog" title="Connection Status"
      title-id="dp-connection-title" close-label="Dismiss connection status">
      <p><StatusText :busy="!connected">{{ connected ? 'Connected' : 'Disconnected. Reconnecting...' }}</StatusText></p>
    </Dialog>
    <Dialog v-model:open="closeOpen" class="dp-close-dialog" :title="appName" title-id="dp-close-title"
      close-label="Dismiss confirmation" close-value="no" message-icon="question" aria-describedby="dp-close-message"
      @close="finishClose">
      <p id="dp-close-message"><PixelText>Close {{ appName }}?</PixelText></p>
      <template #actions>
        <Button variant="secondary" type="submit" value="yes" label="Yes" />
        <Button variant="primary" type="submit" value="no" label="No" autofocus />
      </template>
    </Dialog>
    <ResultDialogs v-model:details="resultDetails" v-model:host-modal="hostModal" />
  </Desktop>
</template>

<style>
#dp-load-error {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-top: 4px;
  padding: 3px 4px;
  border: 1px solid var(--win98-edge-shadow);
  background: var(--win98-field);
  color: var(--win98-text);
}
.dp-dismiss-error { margin-inline-start: auto; padding: 0 3px; }
.dp-about-icon { image-rendering: pixelated; }
.dp-connection-dialog p { margin: 10px 7px; }
.dp-about-content { display: grid; grid-template-columns: 32px minmax(0, 1fr); gap: 14px; margin: 10px 12px; overflow-wrap: anywhere; }
.dp-about-details {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 2px 8px;
  margin-top: 12px;
  padding-top: 7px;
  border-top: 1px solid var(--win98-edge-shadow);
  box-shadow: inset 0 1px var(--win98-edge-highlight);
}
.dp-about-details a { color: var(--win98-link-text); }
</style>
