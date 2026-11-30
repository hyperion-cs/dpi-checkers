<script setup>
import BusyIndicator from './BusyIndicator.vue';
import MessageIcon from './MessageIcon.vue';
import PixelText from '../theme/PixelText.vue';

defineProps({ busy: Boolean, icon: String, alignIcons: Boolean, compact: Boolean });
</script>

<template>
  <span class="win98-status-text" :class="{ 'win98-align-status-icons': alignIcons, 'win98-status-compact': compact || alignIcons }">
    <MessageIcon v-if="icon" :kind="icon" />
    <BusyIndicator v-else-if="busy" />
    <slot v-if="$slots.action" name="action" />
    <PixelText v-else><slot /></PixelText>
  </span>
</template>

<style>
.win98-status-compact {
  display: inline-flex;
  align-items: flex-start;
  gap: 3px;
  max-inline-size: 100%;
  vertical-align: top;
}
.win98-status-text.win98-align-status-icons {
  display: grid;
  grid-template-columns: 16px minmax(min-content, 1fr);
  align-items: start;
  column-gap: 3px;
}
.win98-align-status-icons > :last-child { grid-column: 2; justify-self: start; }
.win98-status-compact > :is(.win98-message-icon, .win98-busy-icon) { flex: none; margin-inline-end: 0; }
.win98-status-text > :last-child { min-inline-size: 0; }
</style>
