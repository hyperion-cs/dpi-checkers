<script setup>
import '../theme/primitives.css';
import { computed } from 'vue';
import { clamp } from '../layout/geometry.js';

const props = defineProps({ ready: Number, total: Number, label: String, text: String });
const total = computed(() => Number.isFinite(props.total) ? Math.max(0, props.total) : 0);
const ready = computed(() => Number.isFinite(props.ready) ? clamp(props.ready, 0, total.value) : 0);
const percent = computed(() => total.value ? 100 * ready.value / total.value : 0);
</script>

<template>
  <div class="win98-meter" role="progressbar" :aria-label="label"
    aria-valuemin="0" :aria-valuemax="total" :aria-valuenow="ready" :aria-valuetext="text">
    <span :style="{ width: percent + '%' }"></span>
  </div>
</template>

<style>
.win98-meter {
  flex: 1 1 100px;
  height: 14px;
  padding: 2px;
  overflow: hidden;
  box-shadow: var(--field-bevel, var(--win98-default-field-bevel));
  background: var(--face, #c0c0c0);
}
.win98-meter span {
  display: block;
  height: 100%;
  background: repeating-linear-gradient(90deg, var(--progress-fill, #000080) 0 6px, transparent 6px 8px);
}
</style>
