<script setup>
import '../theme/primitives.css';
import CaptionButton from './CaptionButton.vue';
import { inject, onMounted, useId, useTemplateRef, watch } from 'vue';
import Button from '../controls/Button.vue';
import TitleBar from './TitleBar.vue';
import { observeResize, useLifetime } from '../layout/lifecycle.js';
import { pointerDelta, pointerOrigin, usePointerDrag } from '../layout/pointer-drag.js';
import { vContextCommands } from '../navigation/context-commands.js';
import MessageIcon from '../feedback/MessageIcon.vue';
import { fitPosition, viewportArea, workAreaKey } from '../layout/geometry.js';

const props = defineProps({
  title: { type: String, required: true },
  titleId: String,
  active: { type: Boolean, default: true },
  nonModal: Boolean,
  width: Number,
  fitHeight: Boolean,
  centerMessageIcon: Boolean,
  icon: String,
  messageIcon: String,
  closeLabel: { type: String, default: 'Close' },
  closeValue: { type: String, default: '' },
  closeDisabled: Boolean,
  okLabel: { type: String, default: 'OK' },
});
const open = defineModel('open', { type: Boolean, default: undefined });
const dialog = useTemplateRef('dialog');
const heading = useId();
const workArea = inject(workAreaKey, undefined);
const { signal, onCleanup } = useLifetime();

const move = (element, rect) => {
  const { left, top } = fitPosition(rect, workArea?.value ?? viewportArea());
  element.style.setProperty('--dialog-left', left + 'px');
  element.style.setProperty('--dialog-top', top + 'px');
  element.setAttribute('data-dialog-positioned', '');
};

const pinPosition = element => {
  if (element?.open && element.getClientRects().length) move(element, element.getBoundingClientRect());
};

const refit = () => {
  if (dialog.value?.hasAttribute('data-dialog-positioned')) pinPosition(dialog.value);
};

const drag = usePointerDrag({
  onStart: event => {
    if (!event.isPrimary || event.button !== 0 || event.target.closest('button')) return;
    if (event.pointerType === 'mouse') event.preventDefault();
    return pointerOrigin(event, dialog.value);
  },
  onMove: (event, state) => {
    const { dx, dy } = pointerDelta(event, state);
    move(dialog.value, { ...state, left: state.left + dx, top: state.top + dy });
  },
});

const sync = () => {
  if (open.value && !dialog.value.open) {
    dialog.value.returnValue = '';
    if (props.nonModal) dialog.value.show();
    else dialog.value.showModal();
    pinPosition(dialog.value);
  } else if (open.value === false && dialog.value.open) dialog.value.close();
};

const closed = event => {
  const el = event.currentTarget;
  drag.reset();
  el.removeAttribute('data-dialog-positioned');
  el.style.removeProperty('--dialog-left');
  el.style.removeProperty('--dialog-top');
  if (!el.open && open.value !== undefined) open.value = false;
};

const focus = () => {
  (dialog.value.querySelector('[autofocus]') ?? dialog.value).focus({ preventScroll: true });
};

const dismiss = value => {
  if (!props.closeDisabled && dialog.value?.open) dialog.value.close(value ?? props.closeValue);
};

onMounted(() => {
  observeResize(onCleanup, [dialog.value], refit);
  window.addEventListener('resize', refit, { signal });
  sync();
});
watch(open, sync, { flush: 'post' });
watch(workArea, refit, { flush: 'post' });
defineExpose({ focus, dismiss });
</script>

<template>
  <dialog ref="dialog" class="win98-dialog" tabindex="-1"
    v-context-commands="copy => [copy, { label: 'Close', action: closeDisabled ? undefined : dismiss }]"
    :class="{ 'win98-dialog-fit': fitHeight, 'win98-dialog-sized': width }"
    :style="width ? { '--dialog-width': width + 'px' } : undefined" :aria-labelledby="titleId ?? heading" @close="closed"
    @submit.capture="closeDisabled && $event.preventDefault()"
    @cancel.prevent="dismiss()"
    @keydown.esc="nonModal && !$event.defaultPrevented && dismiss()">
    <TitleBar :title="title" :title-id="titleId ?? heading" :icon="icon" :active="active"
      @pointerdown="drag.start" @pointermove="drag.move" @lostpointercapture="drag.end">
      <div class="win98-window-controls">
        <CaptionButton action="close" :label="closeLabel" :disabled="closeDisabled" @click="dismiss()" />
      </div>
    </TitleBar>
    <form method="dialog" class="win98-dialog-form">
      <div v-if="messageIcon" class="win98-dialog-message" :class="{ 'win98-dialog-centered-icon': centerMessageIcon }">
        <MessageIcon :kind="messageIcon" :size="32" />
        <div><slot /></div>
      </div>
      <slot v-else />
      <div class="win98-dialog-actions">
        <slot name="actions">
          <Button variant="primary" type="submit" :label="okLabel" :disabled="closeDisabled" autofocus />
        </slot>
      </div>
    </form>
  </dialog>
</template>

<style>
.win98-dialog {
  zoom: var(--window-scale, 1);
  padding: 3px;
  border: 0;
  background: var(--face, #c0c0c0);
  box-shadow: var(--window-bevel, var(--win98-default-window-bevel));
  position: fixed;
  inset: calc((var(--safe-area-top, 0px) + var(--desktop-inset-top, 0px)) / var(--window-scale, 1))
    calc((var(--safe-area-right, 0px) + var(--desktop-inset-right, 0px)) / var(--window-scale, 1))
    calc((var(--desktop-bottom, 0px) + var(--desktop-inset-bottom, 0px)) / var(--window-scale, 1))
    calc((var(--safe-area-left, 0px) + var(--desktop-inset-left, 0px)) / var(--window-scale, 1));
  color: var(--text, #000);
}
.win98-dialog-sized {
  width: min(var(--dialog-width), calc((var(--workspace-width, 100vw) - 20px) / var(--window-scale, 1)));
}
.win98-dialog-fit {
  max-width: none;
  max-height: calc((var(--desktop-height, 100dvh) - var(--safe-area-top, 0px) - var(--desktop-bottom, 0px) - 20px) / var(--window-scale, 1));
  overflow: hidden;
}
.win98-dialog-fit[open] { display: flex; flex-direction: column; }
.win98-dialog-form { display: flex; flex-direction: column; flex: 1; min-height: 0; }
.win98-dialog-fit > .win98-header,
.win98-dialog-fit .win98-dialog-form > :is(p, .win98-dialog-actions) { flex: none; }
.win98-dialog-centered-icon { position: relative; min-block-size: 32px; }
.win98-dialog-centered-icon > div { grid-column: 2; }
.win98-dialog-centered-icon > .win98-message-icon { position: absolute; inset-block: 0; margin-block: auto; }
.win98-dialog[data-dialog-positioned] {
  inset: calc(var(--dialog-top) / var(--window-scale, 1)) auto auto calc(var(--dialog-left) / var(--window-scale, 1));
  margin: 0;
}
.win98-dialog > .win98-header {
  --cursor: var(--cursor-move);
  touch-action: none;
  -webkit-user-select: none;
  user-select: none;
}
.win98-dialog::backdrop { background: transparent; cursor: var(--cursor-arrow); }
.win98-dialog-message {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr);
  align-items: center;
  gap: 12px;
  margin: 10px 12px;
  overflow-wrap: anywhere;
}
.win98-dialog-actions { display: flex; justify-content: flex-end; gap: 5px; margin: 6px; }
</style>
