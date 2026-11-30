<script setup>
import { ref, useId, useTemplateRef } from 'vue';
import Scrollbar from './Scrollbar.vue';

defineProps({
  portId: String,
  label: { type: String, required: true },
  portClass: [String, Array],
  scrollable: { type: Boolean, default: true },
});
const port = useTemplateRef('port');
const id = useId();
const overflowing = ref(false);
defineExpose({ reset: () => { if (port.value) port.value.scrollTop = 0; } });
</script>

<template>
  <div class="win98-scroll-area">
    <div :id="portId ?? id" ref="port" class="win98-scroll-port" :class="portClass" :data-fixed="scrollable ? undefined : ''"
      :data-overflow="scrollable && overflowing ? '' : undefined"><slot /></div>
    <Scrollbar v-if="scrollable && port" :port="port" :label="label" @overflow="overflowing = $event" />
  </div>
</template>

<style>
.win98-scroll-area {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
}
.win98-scroll-port {
  min-width: 0;
  min-height: 0;
  overflow: auto;
  scrollbar-width: none;
}
.win98-scroll-port::-webkit-scrollbar { display: none; }
</style>
