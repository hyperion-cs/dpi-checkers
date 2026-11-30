<script setup>
defineProps({ keepActionsInline: Boolean });
</script>

<template>
  <header class="win98-toolbar" :data-inline-actions="keepActionsInline ? '' : undefined">
    <div class="win98-toolbar-title"><slot /></div>
    <div v-if="$slots.actions" class="win98-toolbar-actions"><slot name="actions" /></div>
  </header>
</template>

<style>
.win98-toolbar, .win98-toolbar-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 4px; }
.win98-toolbar {
  flex: none;
  row-gap: 0;
  padding: 2px 6px;
  border-bottom: 1px solid var(--edge-shadow, #7f7f7f);
}
.win98-toolbar-title { flex: 1 1 auto; min-width: 0; overflow-wrap: anywhere; }
.win98-toolbar[data-inline-actions] .win98-toolbar-title { flex-basis: 0; }
.win98-toolbar-actions { margin-inline-start: auto; min-width: 0; }
</style>
