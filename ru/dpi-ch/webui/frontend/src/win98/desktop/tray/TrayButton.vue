<script setup>
import Button from '../../controls/Button.vue';

defineProps({
  icon: { type: String, required: true },
  stillIcon: String,
  label: { type: String, required: true },
  secondary: Boolean,
});
</script>

<template>
  <Button variant="plain" class="win98-tray-icon" :aria-label="label" :data-tray-secondary="secondary ? '' : undefined">
    <picture>
      <source v-if="stillIcon" media="(prefers-reduced-motion: reduce)" :srcset="stillIcon">
      <img :src="icon" width="16" height="16" alt="" draggable="false">
    </picture>
  </Button>
</template>

<style>
.win98-tray-icon {
  position: relative;
  display: grid;
  place-items: center;
  min-width: 20px;
  height: 22px;
  padding: 0 1px;
}
.win98-tray-icon img { display: block; image-rendering: pixelated; }
.win98-tray-icon:active img { translate: 1px 1px; }
@container taskbar (max-width: 229px) {
  .win98-tray-icon { min-width: 16px; padding-inline: 0; }
}
</style>
