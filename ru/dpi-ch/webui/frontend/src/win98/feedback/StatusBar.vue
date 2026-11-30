<script setup>
defineOptions({ inheritAttrs: false });
defineProps({ stretch: Boolean });
</script>

<template>
  <div class="win98-status-area">
    <div class="win98-status-row">
      <div v-bind="$attrs" class="win98-status-bar" :data-inline-progress="stretch ? '' : undefined" role="status">
        <slot />
        <div v-if="$slots.status" class="win98-status-value"><slot name="status" /></div>
      </div>
      <div v-if="$slots.progress" class="win98-status-progress"><slot name="progress" /></div>
    </div>
  </div>
</template>

<style>
.win98-status-area { container: status-area / inline-size; min-width: 0; }
.win98-status-row { display: flex; align-items: center; flex-wrap: wrap; gap: 3px 6px; }
.win98-status-bar { display: flex; flex-wrap: wrap; gap: 2px; }
.win98-status-progress { display: flex; flex: 1 1 100px; min-width: 0; }
.win98-status-bar > * {
  min-width: 0;
  overflow-wrap: anywhere;
  padding: 1px 4px;
  border: 1px solid;
  border-color: var(--edge-shadow, #7f7f7f) var(--edge-highlight, #fff) var(--edge-highlight, #fff) var(--edge-shadow, #7f7f7f);
}

@container status-area (max-width: 650px) {
  .win98-status-progress { flex-basis: 100%; }
  .win98-status-bar[data-inline-progress] { flex: 1 1 100%; flex-wrap: nowrap; }
  .win98-status-bar[data-inline-progress] > .win98-status-value { flex: 1; }
}
</style>
