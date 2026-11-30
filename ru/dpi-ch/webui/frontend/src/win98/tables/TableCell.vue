<script setup>
import PixelText from '../theme/PixelText.vue';

defineProps({
  header: Boolean,
  compact: Boolean,
  empty: Boolean,
  split: Boolean,
  align: String,
  cardLabel: String,
});
</script>

<template>
  <component :is="header ? 'th' : 'td'" :scope="header ? 'row' : undefined"
    :role="header ? 'rowheader' : 'cell'" :data-compact="compact ? '' : undefined"
    :data-empty="empty ? '' : undefined" :data-cell-split="split ? '' : undefined"
    :data-cell-align="align">
    <div v-if="cardLabel && !empty" data-cell-grid>
      <PixelText data-cell-card-label aria-hidden="true">{{ cardLabel }}</PixelText>
      <span data-cell-card-value><slot /></span>
    </div>
    <slot v-else />
  </component>
</template>
