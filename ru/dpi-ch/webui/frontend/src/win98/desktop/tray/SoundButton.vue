<script setup>
import TrayButton from './TrayButton.vue';
import speaker from './icons/speaker.png';
import muted from './icons/speaker-muted.png';

defineProps({ enabled: Boolean, label: { type: String, default: 'Sound' } });
</script>

<template>
  <TrayButton :label="label" :aria-pressed="enabled" :icon="enabled ? speaker : muted" />
</template>
