<script setup>
defineProps({ bold: Boolean });
</script>

<template><span class="win98-pixel-text" :class="{ 'win98-pixel-bold': bold }"><slot /></span></template>

<style>
.win98-pixel-text { filter: var(--pixel-text-filter, var(--pixel-filter, none)); }
.win98-pixel-bold { font-weight: 600; -webkit-text-stroke: .55px currentColor; }
@media (forced-colors: active) {
  .win98-pixel-text { filter: none; }
}
</style>
