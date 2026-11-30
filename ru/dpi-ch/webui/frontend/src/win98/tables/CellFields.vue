<script setup>
// Paired children are alternating labels and values. Other fields flow together in card view.
defineProps({ paired: Boolean });
</script>

<template>
  <div :data-cell-grid="paired ? '' : undefined" :data-cell-meta="paired ? undefined : ''"><slot /></div>
</template>
