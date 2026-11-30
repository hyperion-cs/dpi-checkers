<script setup>
import { useTemplateRef } from 'vue';
import ScrollArea from '../layout/ScrollArea.vue';

defineProps({ scrollable: { type: Boolean, default: true }, label: { type: String, default: 'Window' }, portId: String });
const scroll = useTemplateRef('scroll');
defineExpose({ reset: () => scroll.value.reset() });
</script>

<template>
  <ScrollArea ref="scroll" class="win98-window-client" port-class="win98-window-scroll"
    :port-id="portId" :label="label" :scrollable="scrollable">
    <div class="win98-window-content"><slot /></div>
  </ScrollArea>
</template>

<style>
.win98-window-client { flex: 1; min-height: 0; }
.win98-window-scroll { overscroll-behavior-y: none; }
.win98-window-content { display: flow-root; }
.win98-window-scroll[data-fixed], .win98-window-scroll[data-fixed] > .win98-window-content { display: flex; flex-direction: column; }
.win98-window-scroll[data-fixed] { overflow: clip; }
.win98-window-scroll[data-fixed] > .win98-window-content { flex: auto; min-height: 0; }
</style>
