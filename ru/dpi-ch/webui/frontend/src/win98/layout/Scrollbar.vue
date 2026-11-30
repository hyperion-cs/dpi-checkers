<script setup>
import '../theme/primitives.css';
import { onMounted, ref, useTemplateRef } from 'vue';
import { clamp } from './geometry.js';
import { observeResize, useLifetime } from './lifecycle.js';
import { usePointerDrag } from './pointer-drag.js';

const scrollStep = 40;

const props = defineProps({ port: { type: Object, required: true }, label: { type: String, default: '' } });
const emit = defineEmits(['overflow']);
const rail = useTemplateRef('rail');
const track = useTemplateRef('track');
const thumb = useTemplateRef('thumb');
const { signal, onCleanup } = useLifetime();

const range = ref(0);
const offset = ref(0);
const thumbVisible = ref(false);
const thumbHeight = ref(0);
const thumbTop = ref(0);
let frame;
let layoutChanged = true;
let travel = 0;

const update = () => {
  frame = undefined;
  if (layoutChanged) {
    layoutChanged = false;
    const wasVisible = !rail.value.hidden;
    const previousOffset = props.port.scrollTop;
    // Measure at full width so wrapping in the narrower port cannot keep the bar visible.
    if (wasVisible) rail.value.style.width = '0px';
    rail.value.hidden = props.port.scrollHeight <= props.port.clientHeight;
    if (wasVisible) rail.value.style.removeProperty('width');
    if (wasVisible && !rail.value.hidden && props.port.scrollTop !== previousOffset) {
      props.port.scrollTop = previousOffset;
    }
    const height = track.value.clientHeight;
    range.value = Math.max(0, props.port.scrollHeight - props.port.clientHeight);
    const length = Math.min(height, Math.max(16, Math.round(height * props.port.clientHeight / (props.port.scrollHeight || 1))));
    travel = height - length;
    thumbVisible.value = Boolean(range.value && travel);
    emit('overflow', thumbVisible.value);
    thumbHeight.value = length;
  }
  offset.value = clamp(props.port.scrollTop, 0, range.value);
  thumbTop.value = range.value ? Math.round(offset.value / range.value * travel) : 0;
};

const schedule = () => {
  frame ??= requestAnimationFrame(update);
};

const scheduleLayout = () => {
  layoutChanged = true;
  schedule();
};

const scrollBy = pixels => { props.port.scrollTop += pixels; };

const drag = usePointerDrag({
  onStart: event => {
    if (event.button !== 0 || !range.value) return;
    if (event.target === thumb.value) {
      return { start: event.clientY, offset: props.port.scrollTop, capture: thumb.value };
    }
    const bounds = thumb.value.getBoundingClientRect();
    scrollBy(event.clientY < bounds.top ? -props.port.clientHeight : props.port.clientHeight);
  },
  onMove: (event, state) => {
    if (!travel) return;
    const scale = track.value.clientHeight / track.value.getBoundingClientRect().height;
    props.port.scrollTop = state.offset + (event.clientY - state.start) * scale * range.value / travel;
  },
});

const keyDown = event => {
  const actions = {
    ArrowUp: -scrollStep,
    ArrowDown: scrollStep,
    PageUp: -props.port.clientHeight,
    PageDown: props.port.clientHeight,
    Home: -range.value,
    End: range.value,
  };
  if (!Object.hasOwn(actions, event.key)) return;
  event.preventDefault();
  scrollBy(actions[event.key]);
};

onMounted(() => {
  const observer = observeResize(onCleanup, [track.value, props.port, ...props.port.children], scheduleLayout);
  const childrenObserver = new MutationObserver(() => {
    for (const child of props.port.children) observer?.observe(child);
    scheduleLayout();
  });
  props.port.addEventListener('scroll', schedule, { signal, passive: true });
  window.addEventListener('resize', scheduleLayout, { signal });
  childrenObserver.observe(props.port, { childList: true });
  onCleanup(() => {
    childrenObserver.disconnect();
    if (frame !== undefined) cancelAnimationFrame(frame);
  });
  schedule();
});
</script>

<template>
  <div ref="rail" class="win98-scrollbar" hidden>
    <button type="button" class="win98-scroll-arrow" :disabled="offset <= 0"
      :aria-label="label ? `Scroll ${label.toLowerCase()} up` : 'Scroll up'" @click="scrollBy(-scrollStep)"></button>
    <div ref="track" class="win98-scroll-track" @pointerdown="drag.start">
      <div ref="thumb" class="win98-scroll-thumb" tabindex="0" role="scrollbar" :hidden="!thumbVisible"
        :style="{ height: thumbHeight + 'px', top: thumbTop + 'px' }"
        :aria-label="label || 'Scrollbar'" :aria-controls="port.id" aria-orientation="vertical"
        aria-valuemin="0" :aria-valuemax="range" :aria-valuenow="Math.round(offset)"
        @pointermove="drag.move" @lostpointercapture="drag.end" @keydown="keyDown"></div>
    </div>
    <button type="button" class="win98-scroll-arrow" :disabled="offset >= range - 1"
      :aria-label="label ? `Scroll ${label.toLowerCase()} down` : 'Scroll down'" @click="scrollBy(scrollStep)"></button>
  </div>
</template>

<style>
.win98-scrollbar[hidden], .win98-scroll-thumb[hidden] { display: none; }
.win98-scrollbar {
  --arrow-height: var(--table-header-height, var(--classic-scroll-size, 16px));
  display: grid;
  grid-template-rows: var(--arrow-height) minmax(0, 1fr) var(--arrow-height);
  width: var(--classic-scroll-size, 16px);
  min-height: 0;
  background: var(--face, #c0c0c0);
}
.win98-scroll-arrow, .win98-scroll-thumb { padding: 0; border: 0; background: var(--face, #c0c0c0); box-shadow: var(--raised-bevel, var(--win98-default-raised-bevel)); }
.win98-scroll-arrow {
  display: grid;
  align-items: center;
  justify-items: start;
  border-radius: 0;
}
.win98-scroll-arrow:enabled { --cursor: var(--cursor-arrow); }
.win98-scroll-arrow:active, .win98-scroll-thumb:active { box-shadow: var(--pressed-bevel, var(--win98-default-pressed-bevel)); }
.win98-scroll-arrow:disabled { color: var(--disabled-text, #7f7f7f); }
.win98-scroll-arrow::before {
  width: 7px;
  height: 4px;
  margin-left: 4px;
  clip-path: polygon(3px 0, 4px 0, 4px 1px, 5px 1px, 5px 2px, 6px 2px,
    6px 3px, 7px 3px, 7px 4px, 0 4px, 0 3px, 1px 3px, 1px 2px, 2px 2px, 2px 1px, 3px 1px);
  background: currentColor;
  content: "";
}
.win98-scroll-arrow:enabled:active::before { margin: 2px 0 0 5px; }
.win98-scroll-arrow:last-child::before { transform: scaleY(-1); }
.win98-scroll-track { position: relative; touch-action: none; background: repeating-conic-gradient(var(--scroll-track-dot, #fff) 0 25%, var(--face, #c0c0c0) 0 50%) 0 0 / 2px 2px; }
.win98-scroll-thumb { position: absolute; inset-inline: 0; touch-action: none; }
.win98-scroll-thumb:focus-visible { outline: 1px dotted var(--text, #000); outline-offset: -4px; }
</style>
