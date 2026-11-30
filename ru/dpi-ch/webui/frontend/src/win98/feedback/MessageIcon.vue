<script setup>
import { computed } from 'vue';
// Windows 98 icons from the Vintage Icons archive.
import check from './icons/check.png?inline';
import error16 from './icons/error-16.png?inline';
import error32 from './icons/error-32.png?inline';
import question16 from './icons/question-16.png?inline';
import question32 from './icons/question-32.png?inline';
import stop from './icons/stop.png?inline';
import warning16 from './icons/warning-16.png?inline';
import warning32 from './icons/warning-32.png?inline';

const props = defineProps({ kind: String, size: { type: Number, default: 16 } });
// The original 16px drawings have their own outlines and glyphs.
const icons = {
  check: { small: check },
  error: { small: error16, large: error32 },
  question: { small: question16, large: question32 },
  stop: { small: stop },
  warning: { small: warning16, large: warning32 },
};
const source = computed(() => {
  const icon = icons[props.kind];
  return props.size > 16 && icon?.large ? icon.large : icon?.small;
});
</script>

<template>
  <img v-if="source" class="win98-message-icon" :data-kind="kind" :src="source" :width="size" :height="size" alt="" draggable="false">
</template>

<style>
.win98-message-icon { image-rendering: pixelated; }
.win98-message-icon[width="16"] { margin-inline-end: 3px; vertical-align: -3px; }
</style>
