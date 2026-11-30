<script setup>
import { computed, useId, useTemplateRef, watch } from 'vue';
import { displayPropertiesTitle } from '../system-actions.js';
import Radio from '../../controls/Radio.vue';
import { scaleRange, themes } from './display-settings.js';
import PixelText from '../../theme/PixelText.vue';
import Button from '../../controls/Button.vue';
import Dialog from '../../windows/Dialog.vue';

const props = defineProps({ defaults: Object, id: String, active: Boolean, layer: Number, hidden: Boolean });
const open = defineModel('open', { type: Boolean });
const settings = defineModel('settings', { required: true });
const themeGroup = useId();
const dialog = useTemplateRef('dialog');
const scale = computed(() => settings.value.scale ?? props.defaults.scale);
const canReset = computed(() => settings.value.theme !== props.defaults.theme || settings.value.scale !== null);
const { min, max, step } = scaleRange;
let original;

watch(open, (visible) => {
  if (visible) original = { ...settings.value };
}, { flush: 'sync' });

const change = values => {
  settings.value = { ...settings.value, ...values };
};

const close = event => {
  if (event.currentTarget.returnValue !== 'ok' && original) settings.value = original;
  original = undefined;
};
defineExpose({ focus: () => dialog.value.focus(), close: () => dialog.value.dismiss() });
</script>

<template>
  <Dialog ref="dialog" v-model:open="open" class="win98-display-dialog" :id="id" :title="displayPropertiesTitle"
    :active="active" :style="layer != null ? { '--window-layer': layer } : undefined"
    :hidden="hidden" non-modal close-label="Close Display Properties" @close="close">
    <div class="win98-display-options">
      <fieldset class="win98-display-group">
        <legend><PixelText>Theme</PixelText></legend>
        <Radio v-for="theme in themes" :key="theme.id" :name="themeGroup" :model-value="settings.theme"
          :value="theme.id" @update:model-value="change({ theme: $event })">
          <PixelText>{{ theme.label }}</PixelText>
        </Radio>
      </fieldset>
      <fieldset class="win98-display-group">
        <legend><PixelText>Scale</PixelText></legend>
        <div class="win98-scale-control">
          <Button class="win98-scale-change" variant="secondary" label="−" aria-label="Decrease scale"
            :disabled="scale <= min" @click="change({ scale: scale - step })" />
          <output aria-live="polite"><PixelText>{{ scale }}%</PixelText></output>
          <Button class="win98-scale-change win98-scale-increase" variant="secondary" label="+" aria-label="Increase scale"
            :disabled="scale >= max" @click="change({ scale: scale + step })" />
        </div>
      </fieldset>
    </div>
    <template #actions>
      <Button type="submit" value="ok" variant="primary" label="OK" autofocus />
      <Button type="submit" value="cancel" variant="secondary" label="Cancel" />
      <Button variant="secondary" label="Reset" :disabled="!canReset" @click="change({ theme: defaults.theme, scale: null })" />
    </template>
  </Dialog>
</template>

<style>
.win98-display-dialog {
  z-index: var(--window-layer, 1);
  width: max-content;
  max-width: calc((var(--workspace-width) - 12px) / var(--window-scale));
  max-height: calc((var(--desktop-height, 100dvh) - var(--safe-area-top) - var(--desktop-bottom) - 8px) / var(--window-scale));
  overflow: auto;
}
.win98-display-dialog .win98-dialog-actions { flex-wrap: wrap; justify-content: center; }
.win98-display-options { display: grid; gap: 6px; margin: 6px; }
.win98-display-group {
  min-width: 0;
  margin: 0;
  padding: 4px 7px 6px;
  border: 1px solid var(--edge-shadow);
  box-shadow: 1px 1px var(--edge-highlight);
}
.win98-display-group legend { padding: 0 3px; }
.win98-scale-control { display: flex; align-items: center; gap: 4px; }
.win98-scale-control output {
  min-width: 5ch;
  padding: 2px 6px;
  background: var(--field);
  box-shadow: var(--field-bevel);
  text-align: center;
}
.win98-scale-change .win98-face { min-width: 25px; }
.win98-scale-increase .win98-pixel-text {
  /* The bitmap plus sits one pixel below the center of the line box. */
  position: relative;
  inset-block-start: -1px;
}
</style>
