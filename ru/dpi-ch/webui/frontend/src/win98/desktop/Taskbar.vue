<script setup>
import { onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue';
import { vContextCommands } from '../navigation/context-commands.js';
import Button from '../controls/Button.vue';
import PixelText from '../theme/PixelText.vue';

defineProps({ id: String, tasks: Array, startCommands: Function });
defineEmits(['toggle-task']);
const element = useTemplateRef('element');
const clock = ref(new Date());
const millisecondsPerMinute = 60_000;
const timeFormat = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
let clockTimer;

const tick = () => {
  clock.value = new Date();
  clockTimer = setTimeout(tick, millisecondsPerMinute - clock.value.getTime() % millisecondsPerMinute);
};
onMounted(tick);
onBeforeUnmount(() => clearTimeout(clockTimer));
const focusTask = id => {
  element.value.querySelector('#' + CSS.escape(id))?.focus({ preventScroll: true });
};
defineExpose({ element, focusTask });
</script>

<template>
  <div ref="element" class="win98-taskbar" data-context-surface="taskbar" role="group" aria-label="Taskbar">
    <Button variant="plain" class="win98-task-button" :id="id + 'start-button'" data-system-start v-context-commands="startCommands" aria-label="Start" :popovertarget="id + 'start-menu'">
      <span class="win98-task-face"><span class="win98-start-icon" aria-hidden="true"></span><PixelText>Start</PixelText></span>
    </Button>
    <Button variant="plain" v-for="entry in tasks" :key="entry.id"
      class="win98-task-button win98-task-window" :id="entry.id" data-task data-window-action="task"
      v-context-commands="entry.commands" :aria-controls="entry.panel" :aria-pressed="entry.active"
      @click="$emit('toggle-task', entry.key)">
      <span class="win98-task-face">
        <img v-if="entry.icon" class="win98-app-icon" :src="entry.icon" width="16" height="16" alt="" draggable="false">
        <PixelText>{{ entry.label }}</PixelText>
      </span>
    </Button>
    <div class="win98-tray" data-context-surface="tray">
      <slot name="tray" />
      <time :datetime="clock.toISOString()"><PixelText>{{ timeFormat.format(clock) }}</PixelText></time>
    </div>
  </div>
</template>

<style>
.win98-taskbar {
  position: absolute;
  z-index: calc(var(--program-count, 1) + 5);
  container: taskbar / inline-size;
  --task-face-height: 22px;
  inset: auto 0 0;
  height: calc(var(--desktop-bottom) / var(--window-scale));
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 1px var(--taskbar-edge-padding);
  padding-left: max(var(--taskbar-edge-padding), calc(3px + var(--safe-area-left) / var(--window-scale)));
  padding-right: max(var(--taskbar-edge-padding), calc(3px + var(--safe-area-right) / var(--window-scale)));
  padding-bottom: calc(1px + var(--safe-area-bottom) / var(--window-scale));
  background: var(--face);
  box-shadow: inset 0 1px var(--edge-highlight), inset 0 2px var(--edge-light);
}
.win98-task-button {
  display: flex;
  align-items: center;
  height: 100%;
}
.win98-task-face {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
  height: var(--task-face-height);
  padding: 0 5px;
  background: var(--face);
  box-shadow: var(--raised-bevel);
}
.win98-task-window { flex: 0 1 144px; min-width: 26px; }
.win98-task-window .win98-task-face { min-width: 0; overflow: hidden; }
.win98-task-window .win98-pixel-text { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.win98-task-window[aria-pressed="true"] .win98-task-face {
  background: var(--task-selection);
  font-weight: 600;
  --pixel-text-filter: var(--caption-filter, none);
}
.win98-task-window[aria-pressed="true"] .win98-task-face,
.win98-task-button:active .win98-task-face,
.win98-taskbar:has(+ .win98-start-menu:popover-open) [data-system-start] .win98-task-face {
  box-shadow: var(--pressed-bevel);
  padding: 1px 4px 0 6px;
}
.win98-task-button:focus-visible { outline: none; }
.win98-task-button:focus-visible .win98-task-face { outline: 1px dotted var(--text); outline-offset: -4px; }
.win98-start-icon {
  flex: none;
  width: 16px;
  height: 16px;
  background: url("./icons/start.png") center / 100% 100% no-repeat;
  image-rendering: pixelated;
}
.win98-tray {
  position: relative;
  isolation: isolate;
  display: flex;
  align-items: center;
  flex: none;
  gap: 2px;
  height: 100%;
  margin-left: auto;
  padding: 0 5px;
}
.win98-tray::before {
  position: absolute;
  inset: 50% 0 auto;
  height: var(--task-face-height);
  margin-top: calc(var(--task-face-height) / -2);
  border: 1px solid;
  border-color: var(--edge-shadow) var(--edge-highlight) var(--edge-highlight) var(--edge-shadow);
  box-sizing: border-box;
  z-index: -1;
  content: "";
}
.win98-tray time { min-width: 34px; margin-left: 2px; text-align: center; }
@container taskbar (max-width: 229px) {
  [data-system-start] .win98-pixel-text { display: none; }
  .win98-tray { gap: 1px; padding-inline: 2px; }
  .win98-tray time { min-width: 0; }
}
@container taskbar (max-width: 172px) {
  .win98-tray [data-tray-secondary] { display: none; }
}
</style>
