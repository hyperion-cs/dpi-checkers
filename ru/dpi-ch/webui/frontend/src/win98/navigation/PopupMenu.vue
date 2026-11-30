<script setup>
import '../theme/primitives.css';
import { useTemplateRef } from 'vue';

defineProps({ manual: Boolean });
const element = useTemplateRef('element');
defineExpose({ element });
</script>

<template>
  <div ref="element" class="win98-popup-menu" :popover="manual ? 'manual' : 'auto'"><slot /></div>
</template>

<style>
.win98-popup-menu {
  position: fixed;
  width: max-content;
  max-width: calc((var(--workspace-width, 100vw) - 4px) / var(--window-scale, 1));
  margin: 0;
  padding: 3px;
  border: 0;
  background: var(--face, #c0c0c0);
  box-shadow: var(--window-bevel, var(--win98-default-window-bevel));
  color: var(--text, #000);
}
.win98-popup-menu :is(button, a) {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
  min-height: 18px;
  padding: 1px 5px;
  overflow-wrap: anywhere;
  text-align: start;
  text-decoration: none;
  --cursor: var(--cursor-arrow);
}
.win98-popup-menu :is(button:enabled, a):is(:hover, :focus-visible),
.win98-context-menu:not([data-shortcut-menu]) :is(button:enabled, a):focus {
  background: var(--selection, #000080);
  color: var(--selection-text, #fff);
}
.win98-context-menu { inset: var(--menu-y, 0) auto auto var(--menu-x, 0); }
.win98-context-menu:focus { outline: none; }
.win98-context-menu :is(button, a) { padding-inline: 9px 7px; }
.win98-context-menu[data-shortcut-menu] :is(button, a) {
  font-weight: 600;
  --pixel-text-filter: var(--caption-filter, none);
}
</style>
