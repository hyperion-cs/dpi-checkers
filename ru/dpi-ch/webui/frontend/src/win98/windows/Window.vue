<script setup>
import '../theme/primitives.css';
import { computed, onMounted, ref, useTemplateRef, watch } from 'vue';
import { clamp, fitPosition, sameArea } from '../layout/geometry.js';
import { observeResize, useLifetime, useMediaQuery } from '../layout/lifecycle.js';
import { finePointerQuery, pointerDelta, pointerOrigin, usePointerDrag } from '../layout/pointer-drag.js';
import { vContextCommands } from '../navigation/context-commands.js';
import CaptionButton from './CaptionButton.vue';
import TitleBar from './TitleBar.vue';

const props = defineProps({
  title: { type: String, required: true },
  icon: String,
  active: { type: Boolean, default: true },
  area: Function,
  startMaximized: Boolean,
  onClose: Function,
  onMinimize: Function,
});
const emit = defineEmits(['activate']);
const geometry = defineModel('geometry', { type: Object });
const current = computed(() => geometry.value ?? {});
const element = useTemplateRef('element');
const bar = useTemplateRef('bar');
const minimumWidth = 340;
const minimumHeight = 170;
const edges = ['n', 's', 'w', 'e', 'nw', 'ne', 'sw', 'se'];
const { signal, onCleanup } = useLifetime();
const maximized = computed(() => !!current.value.maximized);
const area = ref();
const measuredWidth = ref(0);
const rendered = computed(() => {
  const rect = current.value;
  const bounds = area.value;
  if (!bounds) return rect;
  const { left, top, right, bottom } = bounds;
  const areaWidth = right - left;
  const areaHeight = bottom - top;
  if (maximized.value) return { left, top, width: areaWidth, height: areaHeight };
  if (rect.left == null) return rect;
  const width = rect.width == null ? undefined : Math.min(rect.width, areaWidth);
  const height = rect.height == null ? undefined : Math.min(rect.height, areaHeight);
  return {
    ...fitPosition({ ...rect, width: width ?? measuredWidth.value, height: height ?? minimumHeight }, bounds),
    width, height,
  };
});
let focusTarget;

const update = rect => {
  geometry.value = rect;
};

const toggleMaximize = () => {
  if (!props.area) return;
  refit();
  update({ ...current.value, maximized: !maximized.value });
};

const refit = () => {
  if (!props.area) return;
  const next = props.area();
  if (!sameArea(area.value, next)) area.value = next;
  if (!maximized.value && current.value.width == null && element.value?.getClientRects().length) {
    measuredWidth.value = element.value.getBoundingClientRect().width;
  }
};

const canDrag = useMediaQuery(finePointerQuery, matches => {
  if (!matches && !maximized.value && props.area) update({});
  refit();
});

const drag = usePointerDrag({
  onStart: event => {
    if (event.button === 0 || event.button === 2) emit('activate');
    if (!props.area || !canDrag.value || maximized.value || !event.isPrimary ||
        event.button !== 0 || event.target.closest('button, a')) return;
    const edge = event.target.dataset.edge;
    if (!edge && !bar.value.$el.contains(event.target)) return;
    event.preventDefault();
    return { ...pointerOrigin(event, element.value), edge, capture: event.target };
  },
  onMove: (event, state) => {
    const { edge, left, top, width, height } = state;
    const { dx, dy } = pointerDelta(event, state);
    if (!edge) {
      const position = fitPosition({ left: left + dx, top: top + dy, width, height }, area.value);
      update({ ...current.value, ...position });
      return;
    }
    const bounds = area.value;
    const minWidth = Math.min(minimumWidth, bounds.right - bounds.left);
    const minHeight = Math.min(minimumHeight, bounds.bottom - bounds.top);
    let right = left + width;
    let bottom = top + height;
    let nextLeft = left;
    let nextTop = top;
    if (edge.includes('w')) nextLeft = clamp(left + dx, bounds.left, right - minWidth);
    if (edge.includes('e')) right = clamp(right + dx, left + minWidth, bounds.right);
    if (edge.includes('n')) nextTop = clamp(top + dy, bounds.top, bottom - minHeight);
    if (edge.includes('s')) bottom = clamp(bottom + dy, top + minHeight, bounds.bottom);
    update({
      left: nextLeft, top: nextTop,
      width: /[ew]/.test(edge) ? right - nextLeft : current.value.width,
      height: /[ns]/.test(edge) ? bottom - nextTop : current.value.height,
    });
  },
});

const rememberFocus = event => {
  if (!bar.value.$el.contains(event.target)) focusTarget = event.target;
  emit('activate');
};

const focus = () => {
  const target = focusTarget?.getClientRects().length ? focusTarget : element.value?.querySelector('[aria-current="page"]');
  (target ?? element.value)?.focus({ preventScroll: true });
};

const style = computed(() => {
  const { left, top, width, height } = rendered.value;
  const size = {};
  if (left != null) size['--window-left'] = left + 'px';
  if (top != null) size['--window-top'] = top + 'px';
  if (width != null) size['--window-width'] = `calc(${width}px / var(--window-scale, 1))`;
  if (height != null) size['--window-height'] = `calc(${height}px / var(--window-scale, 1))`;
  if (area.value) {
    const { left, right, bottom } = area.value;
    size['--window-area-width'] = (right - left) + 'px';
    size['--window-area-bottom'] = bottom + 'px';
  }
  return size;
});

const contextCommands = () => {
  const commands = [];
  if (maximized.value) commands.push({ label: 'Restore', action: toggleMaximize });
  if (props.onMinimize) commands.push({ label: 'Minimize', action: props.onMinimize });
  if (props.area && !maximized.value) commands.push({ label: 'Maximize', action: toggleMaximize });
  if (props.onClose) commands.push({ label: 'Close', action: props.onClose });
  return commands.length ? commands : undefined;
};

onMounted(() => {
  window.addEventListener('resize', refit, { signal });
  if (props.area) observeResize(onCleanup, [element.value.parentElement, element.value], refit);
  refit();
  if (props.startMaximized && !maximized.value) toggleMaximize();
});
watch(() => props.area?.(), refit, { flush: 'post' });
defineExpose({ focus, contextCommands });
</script>

<template>
  <section ref="element" class="win98-shell win98-window" tabindex="-1"
    :data-window-positioned="rendered.left == null ? undefined : ''"
    :data-window-state="maximized ? 'maximized' : undefined"
    :data-window-width="rendered.width != null ? '' : undefined" :style="style"
    @focusin="rememberFocus" @pointerdown="drag.start" @pointermove="drag.move" @pointerup="drag.end"
    @pointercancel="drag.end" @lostpointercapture="drag.end">
    <TitleBar ref="bar" v-context-commands="contextCommands" :title="title" :icon="icon" :active="active" :data-draggable="area && canDrag && !maximized ? '' : undefined"
      @dblclick="canDrag && !$event.target.closest('button') && toggleMaximize()">
      <div class="win98-window-controls">
        <CaptionButton v-if="onMinimize" action="minimize" label="Minimize" @click="onMinimize" />
        <CaptionButton v-if="area" :action="maximized ? 'restore' : 'maximize'"
          :label="maximized ? 'Restore window' : 'Maximize'" @click="toggleMaximize" />
        <CaptionButton v-if="onClose" action="close" label="Close window" @click="onClose" />
      </div>
    </TitleBar>
    <slot />
    <template v-if="area && !maximized">
      <div v-for="edge in edges" :key="edge" class="win98-resize" :data-edge="edge" aria-hidden="true"></div>
    </template>
  </section>
</template>

<style>
.win98-shell {
  zoom: var(--window-scale, 1);
  position: relative;
  box-sizing: border-box;
  padding: 3px;
  border: 0;
  box-shadow: var(--window-bevel, var(--win98-default-window-bevel));
  background: var(--face, #c0c0c0);
  display: flex;
  flex-direction: column;
  max-width: 660px;
  max-height: calc((var(--desktop-height, 100dvh) - var(--safe-area-top, 0px) - var(--desktop-bottom, 0px) - 2 * var(--page-padding, 0px)) / var(--window-scale, 1));
  margin: 0 auto;
  z-index: 1;
}
.win98-resize { display: none; }

.win98-window {
  --window-width: initial;
  --window-height: initial;
  --window-auto-width: initial;
  width: var(--window-width, var(--window-auto-width, auto));
  height: var(--window-height, auto);
}
.win98-window[data-window-positioned] {
  position: fixed;
  inset: calc(var(--window-top) / var(--window-scale, 1)) auto auto calc(var(--window-left) / var(--window-scale, 1));
  --window-auto-width: calc(max(0px, var(--window-area-width, 100vw) - 2 * var(--page-padding, 0px)) / var(--window-scale, 1));
  max-height: calc((var(--window-area-bottom, 100dvh) - var(--window-top)) / var(--window-scale, 1));
  margin: 0;
}
.win98-window[data-window-width] { max-width: none; }
.win98-window:focus { outline: none; }
@media (hover: hover) and (pointer: fine) {
  .win98-shell { max-width: 880px; }

  .win98-shell > .win98-header[data-draggable] { --cursor: var(--cursor-move); user-select: none; touch-action: none; }
  .win98-shell[data-window-state] > .win98-header { --cursor: var(--cursor-arrow); }
  .win98-resize { position: absolute; display: block; z-index: 3; touch-action: none; }
  .win98-resize:is([data-edge="n"], [data-edge="s"]) { left: 4px; right: 4px; height: 3px; --cursor: var(--cursor-size-ns); }
  .win98-resize:is([data-edge="w"], [data-edge="e"]) { top: 4px; bottom: 4px; width: 3px; --cursor: var(--cursor-size-ew); }
  .win98-resize:is([data-edge="nw"], [data-edge="ne"], [data-edge="sw"], [data-edge="se"]) { width: 5px; height: 5px; }
  .win98-resize[data-edge^="n"] { top: 0; }
  .win98-resize[data-edge^="s"] { bottom: 0; }
  .win98-resize[data-edge$="w"] { left: 0; }
  .win98-resize[data-edge$="e"] { right: 0; }
  .win98-resize:is([data-edge="ne"], [data-edge="sw"]) { --cursor: var(--cursor-size-nesw); }
  .win98-resize:is([data-edge="nw"], [data-edge="se"]) { --cursor: var(--cursor-size-nwse); }
  .win98-shell[data-window-state] .win98-resize { display: none; }
}
</style>
