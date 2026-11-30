<script setup>
import PixelText from '../theme/PixelText.vue';

defineProps({
  title: { type: String, required: true },
  titleId: String,
  icon: String,
  active: { type: Boolean, default: true },
});
</script>

<template>
  <header class="win98-header" :data-inactive="active ? undefined : ''">
    <strong :id="titleId" :class="{ 'win98-window-title': icon }">
      <img v-if="icon" class="win98-title-icon" :src="icon" width="16" height="16" alt="" draggable="false">
      <PixelText>{{ title }}</PixelText>
    </strong>
    <slot />
  </header>
</template>

<style>
.win98-header {
  min-height: 20px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 4px;
  flex-wrap: wrap;
  padding: 2px 2px 2px 3px;
  color: var(--caption-text, #fff);
  background: linear-gradient(90deg, var(--caption, #000080), var(--caption-end, #1084d0));
}
.win98-header[data-inactive] {
  color: var(--inactive-caption-text, #c0c0c0);
  background: linear-gradient(90deg, var(--inactive-caption, #808080), var(--inactive-caption-end, #b5b5b5));
}
.win98-header > strong {
  font-weight: 600;
  --pixel-text-filter: var(--caption-filter, none);
}
.win98-window-title { display: flex; align-items: center; gap: 4px; }
.win98-shell > .win98-header { flex: none; }
.win98-header > .win98-window-controls { display: flex; align-items: center; flex: none; }

.win98-title-icon { display: block; flex: none; image-rendering: pixelated; }
</style>
