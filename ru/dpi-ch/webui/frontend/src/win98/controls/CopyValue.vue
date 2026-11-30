<script setup>
import { onBeforeUnmount, ref } from 'vue';
import PixelText from '../theme/PixelText.vue';
import Button from './Button.vue';
import { copyText } from './clipboard.js';

const props = defineProps({
  value: { type: String, required: true },
  display: String,
  label: { type: String, default: 'Copy value' },
});
const feedbackDuration = 1_800;
const feedback = ref();
let copyRequest = 0;
let feedbackTimer;
onBeforeUnmount(() => {
  copyRequest++;
  clearTimeout(feedbackTimer);
});

const copy = async event => {
  const value = props.value;
  const request = ++copyRequest;
  const copied = await copyText(value, event.currentTarget);
  if (request !== copyRequest) return;
  feedback.value = { value, text: copied ? 'Copied' : 'Copy failed' };
  clearTimeout(feedbackTimer);
  feedbackTimer = setTimeout(() => { feedback.value = undefined; }, feedbackDuration);
};
</script>

<template>
  <div class="win98-copy-value">
    <PixelText data-copy-value :title="display && display !== value ? value : undefined">{{ display ?? value }}</PixelText>
    <Button variant="secondary" :aria-label="label"
      :label="feedback?.value === value ? feedback.text : 'Copy'"
      @click="copy" />
  </div>
</template>

<style>
/* If the path needs its own line, keep the Copy button above it. */
.win98-copy-value { display: flex; align-items: center; flex-wrap: wrap-reverse; gap: 2px 6px; }
.win98-copy-value > [data-copy-value] { flex: 1 1 max-content; min-inline-size: 0; overflow-wrap: anywhere; }
.win98-copy-value > button { flex: none; margin-inline-start: auto; }
</style>
