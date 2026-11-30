<script setup>
import { nextTick, onMounted, reactive, ref, useTemplateRef, watch } from 'vue';
import Button from '../../controls/Button.vue';
import { fitPosition } from '../../layout/geometry.js';
import { useLifetime } from '../../layout/lifecycle.js';
import { pointerDelta, pointerOrigin, usePointerDrag } from '../../layout/pointer-drag.js';
import { vContextCommands } from '../../navigation/context-commands.js';

const shortcutGap = 2;
const doubleTapInterval = 500;
const doubleTapDistance = 24;

const props = defineProps({ entries: Array, area: Function, storagePrefix: String, commandsFor: Function });
const emit = defineEmits(['activate', 'focus']);
const surface = useTemplateRef('surface');
const { signal } = useLifetime();

const selectedId = ref();
const draggingId = ref();
const positions = reactive(new Map());
const saved = new Map();
let layoutPending = false;
let suppressClick = false;
let clicks = { id: undefined, count: 0, lastTap: undefined, pointerType: undefined };

const fitShortcut = (rect, area) => ({ ...fitPosition(rect, area), width: rect.width, height: rect.height });

const nearestFreePosition = (rect, occupied, area) => {
  const preferred = fitShortcut(rect, area);
  const { width, height } = preferred;
  const columns = [preferred.left];
  const rows = [preferred.top];
  // The closest free rectangle starts at the drop point or beside an occupied edge.
  for (const other of occupied) {
    columns.push(other.left - width - shortcutGap, other.left + other.width + shortcutGap);
    rows.push(other.top - height - shortcutGap, other.top + other.height + shortcutGap);
  }
  let best;
  let distance = Infinity;
  for (const x of columns) {
    for (const y of rows) {
      const candidate = fitShortcut({ left: x, top: y, width, height }, area);
      const { left, top } = candidate;
      if (occupied.some(other => left > other.left - width - shortcutGap &&
          left < other.left + other.width + shortcutGap &&
          top > other.top - height - shortcutGap &&
          top < other.top + other.height + shortcutGap)) continue;
      const delta = Math.hypot(left - preferred.left, top - preferred.top);
      if (delta >= distance) continue;
      distance = delta;
      best = candidate;
    }
  }
  return best;
};

const resetClicks = () => { clicks = { id: undefined, count: 0, lastTap: undefined, pointerType: undefined }; };
const storageKey = id => props.storagePrefix && `${props.storagePrefix}.desktop.shortcut.${id}`;
const iconElements = () => new Map(Array.from(surface.value?.children ?? [], el => [el.dataset.shortcut, el]));

const loadSaved = () => {
  saved.clear();
  for (const { id } of props.entries) {
    const key = storageKey(id);
    if (!key) continue;
    try {
      const pos = JSON.parse(localStorage.getItem(key));
      if (Number.isFinite(pos?.left) && Number.isFinite(pos?.top)) saved.set(id, pos);
    } catch {
      // The shortcut still works if browser storage is unavailable.
    }
  }
};

const setPosition = (id, pos, origin = surface.value?.getBoundingClientRect()) => {
  if (pos && origin) positions.set(id, { left: pos.left - origin.left, top: pos.top - origin.top });
};

const layout = async () => {
  layoutPending = draggingId.value != null;
  if (layoutPending) return;
  positions.clear();
  await nextTick();
  if (signal.aborted || draggingId.value != null || !surface.value) return;
  const workspace = props.area();
  const origin = surface.value.getBoundingClientRect();
  const elements = iconElements();
  const placed = [];
  for (const { id } of props.entries) {
    const el = elements.get(id);
    if (!el) continue;
    const { left, top, width, height } = el.getBoundingClientRect();
    const pos = nearestFreePosition({ left, top, ...saved.get(id), width, height }, placed, workspace);
    if (!pos) return; // The default row fits when saved positions leave too little room.
    placed.push(pos);
  }
  props.entries.forEach(({ id }, index) => setPosition(id, placed[index], origin));
};

const drop = async (entry, el) => {
  if (layoutPending) await layout();
  const elements = iconElements();
  const occupied = props.entries
    .filter(other => other.id !== entry.id && elements.has(other.id))
    .map(other => elements.get(other.id).getBoundingClientRect());
  const pos = nearestFreePosition(el.getBoundingClientRect(), occupied, props.area());
  if (pos) setPosition(entry.id, pos);
  else await layout();
  await nextTick();
  const { left, top } = el.getBoundingClientRect();
  const next = { left, top };
  saved.set(entry.id, next);
  const key = storageKey(entry.id);
  if (!key) return;
  try {
    localStorage.setItem(key, JSON.stringify(next));
  } catch {
    // Keep the new position for the current tab.
  }
};

const open = entry => {
  resetClicks();
  selectedId.value = undefined;
  if (entry.href) window.open(entry.href, '_blank', 'noopener');
  else emit('activate', entry.id);
};

const drag = usePointerDrag({
  onStart: event => {
    if (!event.isPrimary || event.button !== 0) return;
    suppressClick = false;
    clicks.pointerType = event.pointerType;
    const el = event.currentTarget;
    return {
      ...pointerOrigin(event, el),
      el,
      entry: props.entries.find(item => item.id === el.dataset.shortcut),
      moved: false,
      capture: el,
      captureNow: event.pointerType === 'mouse',
    };
  },
  onMove: (event, state) => {
    const { dx, dy } = pointerDelta(event, state);
    if (!state.moved && Math.hypot(dx, dy) < 4) return;
    if (!state.moved) {
      state.moved = true;
      suppressClick = true;
      resetClicks();
      selectedId.value = state.entry?.id;
      draggingId.value = state.entry?.id;
      if (!state.el.hasPointerCapture(event.pointerId)) state.el.setPointerCapture(event.pointerId);
    }
    const { width, height } = state.el.getBoundingClientRect();
    setPosition(state.entry.id, fitShortcut({ left: state.left + dx, top: state.top + dy, width, height }, props.area()));
  },
  onEnd: (event, state) => {
    draggingId.value = undefined;
    if (!state.moved) return;
    if (event.type === 'pointerup') void drop(state.entry, state.el);
    else {
      resetClicks();
      void layout();
    }
  },
});

const handleClick = (entry, event) => {
  if (event.detail === 0) {
    if (entry.href) {
      resetClicks();
      selectedId.value = undefined;
    } else open(entry);
    return;
  }
  event.preventDefault();
  if (suppressClick) return;
  if (clicks.pointerType === 'touch') {
    const { timeStamp, clientX, clientY } = event;
    if (clicks.id === entry.id && clicks.lastTap && timeStamp - clicks.lastTap.timeStamp <= doubleTapInterval
        && Math.hypot(clientX - clicks.lastTap.clientX, clientY - clicks.lastTap.clientY) <= doubleTapDistance) {
      open(entry);
      return;
    }
    clicks = { id: entry.id, count: 0, lastTap: { timeStamp, clientX, clientY }, pointerType: clicks.pointerType };
  } else {
    clicks = {
      id: entry.id,
      count: clicks.id === entry.id && event.detail !== 1 ? clicks.count + 1 : 1,
      lastTap: undefined,
      pointerType: clicks.pointerType,
    };
  }
  selectedId.value = entry.id;
};

const shortcutStyle = (id, index) => {
  const pos = positions.get(id);
  return {
    '--shortcut-slot': index,
    '--shortcut-count': props.entries.length,
    ...(pos ? { '--shortcut-left': pos.left + 'px', '--shortcut-top': pos.top + 'px' } : {}),
  };
};

watch(() => [props.storagePrefix, props.entries.map(entry => [entry.id, entry.href, entry.label])], () => {
  loadSaved();
  void layout();
}, { flush: 'post' });

onMounted(() => {
  loadSaved();
  void layout();
  document.addEventListener('pointerdown', event => {
    const target = event.target instanceof Element ? event.target.closest('[data-shortcut]') : null;
    if (!target || !surface.value?.contains(target)) {
      resetClicks();
      selectedId.value = undefined;
    }
  }, { signal });
});

defineExpose({
  refit: () => { void layout(); },
  select: target => { selectedId.value = target instanceof Element ? target.dataset.shortcut : target; },
  focus: key => iconElements().get(key)?.focus({ preventScroll: true }),
});
</script>

<template>
  <div ref="surface" class="win98-shortcuts">
    <Button variant="plain" v-for="(entry, index) in entries" :key="entry.id" class="win98-desktop-icon"
      :data-shortcut="entry.id" :data-shortcut-selected="selectedId === entry.id ? '' : undefined"
      :data-shortcut-positioned="positions.has(entry.id) ? '' : undefined"
      :data-shortcut-dragging="draggingId === entry.id ? '' : undefined"
      v-context-commands="() => commandsFor(entry)" :style="shortcutStyle(entry.id, index)"
      :href="entry.href" draggable="false" :aria-pressed="entry.href ? undefined : String(selectedId === entry.id)"
      aria-description="Double-click, double-tap, or press Enter to open." :label="entry.label"
      @focusin="$emit('focus')" @click="handleClick(entry, $event)"
      @dblclick="clicks.id === entry.id && clicks.count >= 2 && open(entry)"
      @auxclick="entry.href && $event.preventDefault()"
      @pointerdown="drag.start" @pointermove="drag.move" @pointerup="drag.end"
      @pointercancel="drag.end" @lostpointercapture="drag.end">
      <img v-if="entry.icon" class="win98-app-icon" :src="entry.icon" width="32" height="32" alt="" draggable="false">
    </Button>
  </div>
</template>

<style>
.win98-shortcuts {
  position: absolute;
  inset: 0;
  pointer-events: none;
  color: var(--desktop-text);
}
.win98-desktop-icon {
  pointer-events: auto;
  position: absolute;
  z-index: 0;
  --shortcut-spacing: clamp(0px, calc((var(--workspace-width) - 2 * var(--page-padding)) / var(--window-scale) / var(--shortcut-count, 1)), 66px);
  --shortcut-max-height: max(0px, calc((var(--desktop-height, 100dvh) - var(--safe-area-top) - var(--desktop-bottom) - 2 * var(--page-padding)) / var(--window-scale)));
  left: calc((var(--page-padding) + var(--safe-area-left)) / var(--window-scale) + var(--shortcut-spacing) * var(--shortcut-slot, 0));
  bottom: calc((var(--desktop-bottom) + var(--page-padding)) / var(--window-scale));
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  justify-items: center;
  align-content: start;
  gap: 2px;
  width: max(0px, calc(var(--shortcut-spacing) - 4px));
  min-height: min(72px, var(--shortcut-max-height));
  max-height: var(--shortcut-max-height);
  padding: 3px min(3px, calc(var(--shortcut-spacing) / 4));
  text-decoration: none;
  overflow: clip;
  touch-action: none;
  -webkit-user-select: none;
  user-select: none;
}
.win98-desktop-icon .win98-app-icon { max-width: 100%; height: auto; }
a.win98-desktop-icon::before {
  position: absolute;
  top: 24px;
  left: calc(50% - 16px);
  width: 11px;
  height: 11px;
  background: url("./shortcut-arrow.png") no-repeat;
  image-rendering: pixelated;
  pointer-events: none;
  content: "";
}
.win98-desktop-icon[data-shortcut-positioned] {
  inset: calc(var(--shortcut-top) / var(--window-scale)) auto auto calc(var(--shortcut-left) / var(--window-scale));
}
.win98-desktop-icon[data-shortcut-dragging] { z-index: 4; }
.win98-desktop-icon > span { max-width: 100%; padding: 0 2px; text-align: center; overflow-wrap: anywhere; }
.win98-desktop-icon:focus-visible { outline: none; }
.win98-desktop-icon[data-shortcut-selected] > span { background: var(--selection); color: var(--selection-text); }
.win98-desktop-icon:focus-visible > span {
  outline: 1px dotted currentColor;
  outline-offset: -1px;
}
</style>
