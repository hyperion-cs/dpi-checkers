<script setup>
import PixelText from '../theme/PixelText.vue';

defineProps({ label: { type: String, required: true }, rowHeader: Boolean, compact: Boolean });
</script>

<template>
  <component :is="rowHeader ? 'th' : 'td'" :scope="rowHeader ? 'row' : undefined"
    :role="rowHeader ? 'rowheader' : 'cell'" :data-compact="compact ? '' : undefined">
    <span data-cell-label aria-hidden="true"><PixelText>{{ label }}</PixelText></span>
    <span data-cell-value><slot /></span>
  </component>
</template>
