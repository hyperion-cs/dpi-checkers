<script setup>
import hourglass from './icons/hourglass.gif?inline';
import stillHourglass from './icons/hourglass-still.png?inline';
</script>

<template>
  <picture class="win98-busy-icon" aria-hidden="true">
    <source media="(prefers-reduced-motion: reduce)" :srcset="stillHourglass">
    <img :src="hourglass" width="16" height="16" alt="" draggable="false">
  </picture>
</template>

<style>
.win98-busy-icon { display: inline-block; margin-inline-end: 3px; vertical-align: -3px; }
.win98-busy-icon img { display: block; image-rendering: pixelated; }
</style>
