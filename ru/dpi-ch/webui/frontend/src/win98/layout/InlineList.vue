<script setup>
import PixelText from '../theme/PixelText.vue';

defineProps({ items: { type: Array, required: true } });
</script>

<template>
  <div class="win98-inline-list">
    <div v-for="(item, index) in items" :key="index" class="win98-inline-list-item">
      <PixelText v-if="index" class="win98-inline-list-separator" aria-hidden="true">;</PixelText>
      <slot :item="item" />
    </div>
  </div>
</template>

<style>
.win98-inline-list {
  --separator-width: 10px;
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 3px var(--separator-width);
  margin: -2px;
  padding: 2px;
  overflow: clip;
}
.win98-inline-list-item {
  position: relative;
  max-inline-size: 100%;
  min-inline-size: 0;
}
.win98-inline-list-separator {
  /* A separator occupies the gap before an item. It is clipped at the start of each line. */
  position: absolute;
  inset-block-start: 0;
  inset-inline-end: 100%;
  inline-size: var(--separator-width);
  pointer-events: none;
}
</style>
