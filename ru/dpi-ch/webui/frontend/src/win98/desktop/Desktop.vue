<script setup>
import { computed, nextTick, onMounted, provide, reactive, ref, useId, useTemplateRef, watch } from 'vue';
import '../theme/theme.css';
import '../theme/font.css';
import { copyText } from '../controls/clipboard.js';
import { modalOpenKey, readSafeArea, sameArea, viewportArea, workAreaKey } from '../layout/geometry.js';
import { observeResize, useLifetime } from '../layout/lifecycle.js';
import { contextCommands } from '../navigation/context-commands.js';
import { attachContextMenu } from '../navigation/context-menu.js';
import PopupMenu from '../navigation/PopupMenu.vue';
import DesktopCursor from '../theme/DesktopCursor.vue';
import displayIcon from './icons/display-properties-16.png';
import shutdownIcon from './icons/shutdown.png';
import DisplayProperties from './settings/DisplayProperties.vue';
import { useDisplaySettings } from './settings/display-settings.js';
import Shortcuts from './shortcuts/Shortcuts.vue';
import ShutdownDialog from './ShutdownDialog.vue';
import StartMenu from './StartMenu.vue';
import { displayPropertiesTitle, shutDownMenuLabel } from './system-actions.js';
import Taskbar from './Taskbar.vue';

const displayId = Symbol('display');
const wideDesktopWidth = 610;

const props = defineProps({
  entries: { type: Array, default: () => [] },
  title: { type: String, default: 'Desktop' },
  initialWindow: String,
  storagePrefix: String,
  fullscreen: Boolean,
  idPrefix: String,
  beforeShutdown: Function,
  commandsFor: Function,
});
const emit = defineEmits(['window-closed', 'window-activated']);

const generatedId = useId();
const id = props.idPrefix ?? generatedId + '-';
const root = useTemplateRef('root');
const taskbar = useTemplateRef('taskbar');
const startMenu = useTemplateRef('startMenu');
const contextMenu = useTemplateRef('contextMenu');
const display = useTemplateRef('display');
const shortcutList = useTemplateRef('shortcutList');
const { signal, onCleanup } = useLifetime();
const { settings, set, defaults, scale, coarse } = useDisplaySettings(props.storagePrefix);

const shutdownOpen = ref(false);
const startOpen = ref(false);
const workArea = ref();
const pageActive = ref(true);
const modalOpen = ref(false);
const active = ref(props.initialWindow);
const opened = reactive(new Set(props.initialWindow ? [props.initialWindow] : []));
const minimized = reactive(new Set());
const focusOrder = ref(props.initialWindow ? [props.initialWindow] : []);
const windows = new Map();
const closing = new Set();
let browserFocused = document.hasFocus();

provide(workAreaKey, workArea);
provide(modalOpenKey, modalOpen);

const programs = computed(() => props.entries.filter(entry => !entry.href));
const shortcuts = computed(() => props.entries.filter(entry => entry.desktop));
const startEntries = computed(() => props.entries.filter(entry => entry.start));
const openPrograms = computed(() => programs.value.filter(entry => opened.has(entry.id)));
const displayOpen = computed(() => opened.has(displayId));

const windowActive = key => active.value === key && pageActive.value && !startOpen.value && !modalOpen.value;

const descriptor = key => key === displayId
  ? { taskId: id + 'display-task', panelId: id + 'display-properties', close: () => display.value.close(), target: () => display.value }
  : { taskId: id + 'task-' + key, panelId: id + 'window-' + key, close: () => close(key), target: () => windows.get(key) };

const tasks = computed(() => {
  const entries = displayOpen.value
    ? [...openPrograms.value, { id: displayId, label: displayPropertiesTitle, icon: displayIcon }]
    : openPrograms.value;
  return entries.map(entry => {
    const { taskId, panelId } = descriptor(entry.id);
    return {
      key: entry.id,
      id: taskId,
      label: entry.label,
      icon: entry.icon,
      panel: panelId,
      active: windowActive(entry.id) && !minimized.has(entry.id),
      commands: () => windowCommands(entry.id),
    };
  });
});

const area = () => {
  if (!root.value || !taskbar.value) return viewportArea();
  const bounds = root.value.getBoundingClientRect();
  const safe = readSafeArea(root.value);
  const top = bounds.top + safe.top;
  const left = bounds.left + safe.left;
  return { top, left, right: Math.max(left, bounds.right - safe.right), bottom: Math.max(top, taskbar.value.element.getBoundingClientRect().top) };
};

const updatePageActive = () => {
  pageActive.value = !document.hidden && (coarse.value || browserFocused);
};

const select = key => {
  if (active.value === key) return;
  active.value = key;
  if (key != null) focusOrder.value = [...focusOrder.value.filter(item => item !== key), key];
};

const fallbackFocus = () => {
  select(focusOrder.value.findLast(key => opened.has(key) && !minimized.has(key)));
};

const activate = async key => {
  if (key !== displayId && !programs.value.some(entry => entry.id === key)) return;
  opened.add(key);
  minimized.delete(key);
  select(key);
  if (key !== displayId) emit('window-activated', key);
  await nextTick();
  descriptor(key).target()?.focus();
};

const minimize = key => {
  minimized.add(key);
  if (active.value === key) fallbackFocus();
  taskbar.value.focusTask(descriptor(key).taskId);
};

const removeWindow = key => {
  opened.delete(key);
  minimized.delete(key);
  focusOrder.value = focusOrder.value.filter(item => item !== key);
  if (active.value === key) fallbackFocus();
};

const close = async key => {
  if (closing.has(key) || !opened.has(key)) return;
  closing.add(key);
  try {
    const entry = programs.value.find(item => item.id === key);
    if (entry?.beforeClose && !await entry.beforeClose()) return;
    removeWindow(key);
    emit('window-closed', key);
    shortcutList.value.focus(key);
  } finally {
    closing.delete(key);
  }
};

const windowCommands = key => {
  const closeTask = { label: 'Close', action: descriptor(key).close };
  if (minimized.has(key)) return [{ label: 'Restore', action: () => activate(key) }, closeTask];
  return windows.get(key)?.contextCommands?.() ?? [{ label: 'Minimize', action: () => minimize(key) }, closeTask];
};

const toggleTask = key => {
  if (windowActive(key) && !minimized.has(key)) minimize(key);
  else void activate(key);
};

const controls = key => ({
  ref: component => component ? windows.set(key, component) : windows.delete(key),
  area: () => workArea.value ?? area(),
  active: windowActive(key),
  startMaximized: coarse.value,
  onActivate: () => select(key),
  onMinimize: () => minimize(key),
  onClose: () => close(key),
});

const shutdown = async action => {
  if (action === 'restart' && props.fullscreen) {
    window.location.reload();
    return;
  }
  if (action !== 'restart') {
    await props.beforeShutdown?.();
    if (props.fullscreen) {
      window.location.replace('about:blank');
      return;
    }
  }
  opened.clear();
  minimized.clear();
  focusOrder.value = [];
  select(undefined);
  if (action === 'restart' && props.initialWindow) void activate(props.initialWindow);
};

const runEntry = entry => {
  startMenu.value.close();
  if (!entry.href) void activate(entry.id);
};

const showDisplay = () => {
  startMenu.value.close();
  void activate(displayId);
};

const showShutdown = () => {
  startMenu.value.close();
  shutdownOpen.value = true;
};

const entryCommands = entry => [{ label: 'Open', href: entry.href, action: entry.href ? undefined : () => runEntry(entry) }];

const startCommands = () => [
  ...startEntries.value.filter(entry => !entry.href).map(entry => ({ label: entry.label, action: () => runEntry(entry) })),
  { label: displayPropertiesTitle, action: showDisplay },
  { label: shutDownMenuLabel, action: showShutdown },
];

const commands = (target, selection) => {
  const cell = target.closest('[data-context-table] tbody :is(th, td)');
  const value = selection || (cell?.querySelector('[data-copy-value]') ?? cell)?.innerText.trim();
  const copy = { label: 'Copy', action: value ? () => copyText(value, target) : undefined };
  const surface = target.closest('[data-context-surface]')?.dataset.contextSurface ?? 'desktop';
  return contextCommands(target, root.value, copy)
    ?? props.commandsFor?.({ target, surface, copy })
    ?? (surface === 'window' ? [copy] : programs.value.map(entry => ({ label: 'Open ' + entry.label, action: () => activate(entry.id) })));
};

const refreshLayout = () => {
  if (!root.value) return;
  const { width, height, top, left, right, bottom } = root.value.getBoundingClientRect();
  root.value.toggleAttribute('data-wide-desktop', width >= wideDesktopWidth);
  for (const [prop, val] of [
    ['--desktop-width', width + 'px'],
    ['--desktop-height', height + 'px'],
    ['--desktop-inset-top', Math.max(0, top) + 'px'],
    ['--desktop-inset-right', Math.max(0, innerWidth - right) + 'px'],
    ['--desktop-inset-bottom', Math.max(0, innerHeight - bottom) + 'px'],
    ['--desktop-inset-left', Math.max(0, left) + 'px'],
  ]) {
    root.value.style.setProperty(prop, val);
  }
  const next = area();
  if (!sameArea(workArea.value, next)) workArea.value = next;
  shortcutList.value?.refit();
};

const pointerOnDesktop = event => {
  if (!event.target.closest('[data-context-surface], dialog, [popover]')) select(undefined);
};

watch(scale, refreshLayout, { flush: 'post' });
watch(coarse, updatePageActive);

onMounted(async () => {
  await nextTick();
  if (signal.aborted) return;
  attachContextMenu(root.value, contextMenu.value.element, {
    commandsFor: commands,
    beforeOpen: () => startMenu.value.close(),
    desktop: true,
    signal,
    onShortcut: selected => shortcutList.value.select(selected),
  });
  observeResize(onCleanup, [root.value, taskbar.value.element], refreshLayout);
  const modalObserver = new MutationObserver(() => { modalOpen.value = Boolean(root.value?.querySelector('dialog:modal')); });
  modalObserver.observe(root.value, { subtree: true, childList: true, attributes: true, attributeFilter: ['open'] });
  onCleanup(() => modalObserver.disconnect());
  document.addEventListener('visibilitychange', updatePageActive, { signal });
  window.addEventListener('focus', () => { browserFocused = true; updatePageActive(); }, { signal });
  window.addEventListener('blur', () => { browserFocused = false; updatePageActive(); }, { signal });
  window.addEventListener('pageshow', () => { browserFocused = document.hasFocus(); updatePageActive(); }, { signal });
  window.addEventListener('resize', refreshLayout, { signal });
  if (!props.fullscreen) window.addEventListener('scroll', refreshLayout, { signal, passive: true });
  updatePageActive();
  refreshLayout();
});

defineExpose({ activate, isOpen: key => opened.has(key) });
</script>

<template>
  <div ref="root" class="win98-desktop" :class="{ 'win98-fullscreen': fullscreen }"
    :data-theme="settings.theme" :style="{
      '--window-scale': scale,
      '--program-count': programs.length,
      '--pixel-filter': 'url(#' + id + 'pixel-ink)',
      '--caption-filter': 'url(#' + id + 'caption-ink)',
    }" @pointerdown="pointerOnDesktop">
    <svg class="win98-text-filters" width="0" height="0" aria-hidden="true" focusable="false">
      <defs>
        <filter :id="id + 'pixel-ink'" color-interpolation-filters="sRGB">
          <feComponentTransfer><feFuncA type="discrete" tableValues="0 0 1 1 1"/></feComponentTransfer>
        </filter>
        <filter :id="id + 'caption-ink'" color-interpolation-filters="sRGB">
          <feOffset in="SourceGraphic" dx=".45" result="shifted"/>
          <feMerge><feMergeNode in="SourceGraphic"/><feMergeNode in="shifted"/></feMerge>
          <feComponentTransfer><feFuncA type="discrete" tableValues="0 0 1 1 1"/></feComponentTransfer>
        </filter>
      </defs>
    </svg>
    <DesktopCursor />
    <Shortcuts ref="shortcutList" :entries="shortcuts" :commands-for="entryCommands" :area="area" :storage-prefix="storagePrefix"
      @activate="activate" @focus="select(undefined)" />

    <div v-for="entry in openPrograms" v-show="!minimized.has(entry.id)"
      :key="entry.id" class="win98-desktop-program" :id="id + 'window-' + entry.id" :data-program="entry.id" data-context-surface="window"
      :style="{ '--window-layer': 1 + focusOrder.indexOf(entry.id) }">
      <slot name="window" :entry="entry" :controls="controls(entry.id)" />
    </div>

    <Taskbar ref="taskbar" :id="id" :tasks="tasks" :start-commands="startCommands" @toggle-task="toggleTask">
      <template #tray><slot name="tray" :activate="activate" /></template>
    </Taskbar>
    <StartMenu ref="startMenu" :id="id" :title="title" :entries="startEntries" :commands-for="entryCommands" :menu-commands="startCommands"
      @beforetoggle="refreshLayout" @toggle="startOpen = $event.newState === 'open'"
      @select="runEntry" @display="showDisplay" @shutdown="showShutdown" />
    <PopupMenu ref="contextMenu" class="win98-context-menu win98-desktop-context-menu" :id="id + 'desktop-menu'" role="menu"
      aria-label="Context menu" tabindex="-1" manual />
    <DisplayProperties ref="display" :open="displayOpen" @update:open="!$event && removeWindow(displayId)" :id="id + 'display-properties'"
      :settings="settings" :defaults="defaults" :active="windowActive(displayId)" :layer="1 + focusOrder.indexOf(displayId)" :hidden="minimized.has(displayId)"
      :icon="displayIcon" @update:settings="set" @focusin="select(displayId)" @pointerdown="select(displayId)" />
    <ShutdownDialog v-model:open="shutdownOpen" :id="id + 'shutdown'" :icon="shutdownIcon" :perform="shutdown" />
    <slot />
  </div>
</template>

<style>
.win98-desktop {
  position: relative;
  isolation: isolate;
  overflow: clip;
  margin: 0;
  padding: calc(var(--page-padding) + var(--safe-area-top))
    calc(var(--page-padding) + var(--safe-area-right))
    calc(var(--page-padding) + var(--desktop-bottom))
    calc(var(--page-padding) + var(--safe-area-left));
  background: var(--desktop);
  color: var(--text);
  -webkit-tap-highlight-color: transparent;
  -webkit-touch-callout: none;
  -webkit-text-size-adjust: 100%;
  text-size-adjust: 100%;
  font-synthesis: none;
  --target-height: 23px;
  --list-row-height: var(--target-height);
  --classic-scroll-size: 16px;
  --page-padding: 5px;
  --window-scale: 1;
  --taskbar-area-height: 28px;
  --taskbar-edge-padding: 3px;
  --safe-area-top: env(safe-area-inset-top, 0px);
  --safe-area-right: env(safe-area-inset-right, 0px);
  --safe-area-bottom: env(safe-area-inset-bottom, 0px);
  --safe-area-left: env(safe-area-inset-left, 0px);
  --desktop-bottom: calc(var(--taskbar-area-height) * var(--window-scale) + var(--safe-area-bottom));
  --workspace-width: calc(var(--desktop-width, 100vw) - var(--safe-area-left) - var(--safe-area-right));
}
.win98-desktop, .win98-desktop :where(*) { box-sizing: border-box; }
.win98-desktop [hidden] { display: none !important; }
.win98-desktop :is(button, a) { font: inherit; color: inherit; }
.win98-desktop :where(button:enabled, a, summary) { --cursor: var(--cursor-select); }
.win98-desktop :where(button, a, summary):focus-visible { outline: 1px dotted currentColor; outline-offset: -3px; }
.win98-desktop :where(h2, h3, p, dl, dd) { margin: 0; }
.win98-desktop :where(strong, h2, h3, h4) { font-weight: 400; }
.win98-desktop :is(h2, h3, small, code, pre) { font-size: inherit; }
.win98-desktop :is(code, pre) { font: inherit; }

.win98-app-icon { display: block; flex: none; image-rendering: pixelated; }
.win98-fullscreen { height: 100dvh; width: 100%; }
.win98-desktop:not(.win98-fullscreen) {
  height: 100%;
  min-height: 240px;
  --safe-area-top: 0px;
  --safe-area-right: 0px;
  --safe-area-bottom: 0px;
  --safe-area-left: 0px;
}
.win98-desktop-icon, .win98-taskbar, .win98-start-menu { zoom: var(--window-scale); }
.win98-desktop-program { position: relative; z-index: var(--window-layer, 1); }
.win98-desktop-program + .win98-desktop-program { position: absolute; inset: var(--page-padding) var(--page-padding) auto; }
@media (pointer: coarse) {
  .win98-desktop { --target-height: 44px; --taskbar-edge-padding: 8px; }
  .win98-fullscreen { background: linear-gradient(var(--desktop) 0 calc(100% - var(--desktop-bottom)), var(--face) 0); }
}
@media (hover: hover) and (pointer: fine) {
  .win98-desktop { --window-scale: 1.5; --list-row-height: 18px; }
}
.win98-desktop[data-wide-desktop] { --page-padding: 17px; }
.win98-desktop > .win98-desktop-context-menu { zoom: var(--window-scale, 1); }
.win98-text-filters { position: absolute; pointer-events: none; }
</style>
