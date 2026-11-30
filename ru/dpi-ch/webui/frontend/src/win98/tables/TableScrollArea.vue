<script setup>
import '../theme/primitives.css';
import ScrollArea from '../layout/ScrollArea.vue';

defineProps({ fill: Boolean, label: String });
</script>

<template>
  <ScrollArea class="win98-table-view" :label="label" :port-class="['win98-table-scroll', { 'win98-table-fill': fill }]"><slot /></ScrollArea>
</template>

<style>
.win98-table-view {
  --table-header-height: 18px;
  min-width: 0;
  padding: 2px;
  background: var(--field, #fff);
  box-shadow: var(--field-bevel, var(--win98-default-field-bevel));
}
.win98-table-scroll {
  max-height: min(440px, calc(var(--desktop-height, 100dvh) * 0.62));
  scroll-padding-block-start: var(--table-header-height);
}
.win98-table-fill { max-height: none; overscroll-behavior-y: none; }
.win98-table-scroll[data-overflow] { overscroll-behavior-y: none; }
.win98-table-scroll thead { position: sticky; top: 0; z-index: 1; }
.win98-table-scroll thead th {
  height: var(--table-header-height);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
