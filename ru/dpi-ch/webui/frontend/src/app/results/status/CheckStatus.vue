<script setup>
import { computed } from 'vue';
import StatusText from 'win98/StatusText';
import { statusIcon } from './status.js';

const props = defineProps({ tone: String, busy: Boolean, alignIcons: Boolean, compact: Boolean, markSuccess: Boolean, icon: String });
const iconKind = computed(() => props.icon ?? statusIcon(props.tone, props.markSuccess));
</script>

<template>
  <StatusText class="dp-status" :data-tone="tone" :data-message-icon="iconKind" :icon="iconKind" :busy="busy" :align-icons="alignIcons" :compact="compact">
    <template v-if="$slots.action" #action><slot name="action" /></template>
    <slot />
  </StatusText>
</template>

<style>
.dp-status[data-tone] { color: var(--status-ink, var(--status-color)); }
.dp-status[data-tone]:not([data-message-icon])::before {
  display: var(--status-swatch, none);
  width: 6px;
  height: 6px;
  margin-inline-end: 4px;
  vertical-align: 1px;
  border: 1px solid var(--win98-text);
  background: var(--status-color);
  content: "";
}
</style>
