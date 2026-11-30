<script setup>
import { inject, onMounted, useTemplateRef, watch } from 'vue';
import { modalOpenKey } from '../layout/geometry.js';
import { useLifetime } from '../layout/lifecycle.js';

const edgeWidth = 32;
const cursorImage = /^(url\([^)]*\))\s+(\d+)\s+(\d+)/;

const element = useTemplateRef('element');
const modalOpen = inject(modalOpenKey, undefined);
const { signal } = useLifetime();

const restack = () => {
  const cursor = element.value;
  if (!cursor?.matches(':popover-open')) return;
  cursor.hidePopover();
  cursor.showPopover();
};

if (modalOpen) watch(modalOpen, open => { if (open) restack(); });

onMounted(() => {
  const cursor = element.value;
  const root = cursor.parentElement;

  const hide = () => {
    if (!root.hasAttribute('data-cursor-overlay')) return;
    cursor.hidePopover();
    root.removeAttribute('data-cursor-overlay');
  };

  const update = (event) => {
    const { clientX: x, clientY: y, target } = event;
    if (event.pointerType === 'touch' || !(target instanceof Element)) return hide();

    const style = getComputedStyle(target);
    const value = style.getPropertyValue('--cursor').trim();
    const viewport = window.visualViewport ?? { offsetLeft: 0, offsetTop: 0, width: innerWidth, height: innerHeight };
    const { offsetLeft, offsetTop, width, height } = viewport;
    const nearEdge = x < offsetLeft + edgeWidth || y < offsetTop + edgeWidth ||
      x >= offsetLeft + width - edgeWidth || y >= offsetTop + height - edgeWidth;
    // Draw the I-beam directly to avoid native cursor smoothing on its thin strokes.
    // Browsers may also reject a bitmap that extends beyond the page.
    if (!nearEdge && value !== style.getPropertyValue('--cursor-text').trim()) return hide();
    const image = value.match(cursorImage);
    if (!image) return hide();
    const [, bitmap, hotX, hotY] = image;
    cursor.style.backgroundImage = bitmap;
    cursor.style.translate = `${Math.round(x - hotX)}px ${Math.round(y - hotY)}px`;
    if (!cursor.matches(':popover-open')) {
      cursor.showPopover();
      root.setAttribute('data-cursor-overlay', '');
    }
  };

  root.addEventListener('pointermove', update, { capture: true, passive: true, signal });
  root.addEventListener('pointerover', update, { capture: true, passive: true, signal });
  root.addEventListener('toggle', (event) => {
    if (event.target !== cursor && event.newState === 'open') restack();
  }, { capture: true, signal });
  root.addEventListener('pointerleave', hide, { signal });
  window.addEventListener('blur', hide, { signal });
  signal.addEventListener('abort', hide, { once: true });
});
</script>

<template><span ref="element" class="win98-cursor-overlay" popover="manual" aria-hidden="true"></span></template>

<style>
.win98-desktop {
  /* Native 32px CUR canvases, transparency masks and hotspots from
     https://www.rw-designer.com/cursor-set/win98-bt1k6
     arrow_m, hand-m, beam_rm, move_m and size1_m through size4_m. */
  --cursor-arrow: url("./cursors/arrow.png") 2 4, default;
  --cursor-select: url("./cursors/select.png") 5 0, var(--cursor-arrow);
  --cursor-text: url("./cursors/text.png") 15 15, var(--cursor-arrow);
  --cursor-move: url("./cursors/move.png") 16 16, var(--cursor-arrow);
  --cursor-size-ns: url("./cursors/size-ns.png") 16 16, var(--cursor-arrow);
  --cursor-size-ew: url("./cursors/size-ew.png") 15 16, var(--cursor-arrow);
  --cursor-size-nesw: url("./cursors/size-nesw.png") 16 16, var(--cursor-arrow);
  --cursor-size-nwse: url("./cursors/size-nwse.png") 15 16, var(--cursor-arrow);
  --cursor: var(--cursor-arrow);
}
.win98-desktop, .win98-desktop :where(*) { cursor: var(--cursor); }
.win98-desktop[data-cursor-overlay],
.win98-desktop[data-cursor-overlay] :where(*),
.win98-desktop[data-cursor-overlay] dialog::backdrop { cursor: none !important; }

.win98-cursor-overlay {
  position: fixed;
  inset: 0 auto auto 0;
  width: 32px;
  height: 32px;
  margin: 0;
  padding: 0;
  border: 0;
  overflow: hidden;
  background: transparent no-repeat;
  image-rendering: pixelated;
  pointer-events: none;
}
</style>
