<script setup>
import { useTemplateRef } from 'vue';
import { vContextCommands } from '../navigation/context-commands.js';
import { displayPropertiesTitle, shutDownMenuLabel } from './system-actions.js';
import PopupMenu from '../navigation/PopupMenu.vue';
import Button from '../controls/Button.vue';
import PixelText from '../theme/PixelText.vue';
import displayMenuIcon from './icons/display-properties-32.png';
import shutdownIcon from './icons/shutdown.png';

defineProps({ id: String, entries: Array, title: String, commandsFor: Function, menuCommands: Function });
defineEmits(['select', 'display', 'shutdown']);
const popup = useTemplateRef('popup');
const close = () => {
  const menu = popup.value?.element;
  if (menu?.matches(':popover-open')) menu.hidePopover();
};
defineExpose({ close });
</script>

<template>
  <PopupMenu ref="popup" v-context-commands="menuCommands" class="win98-start-menu" :style="{ '--start-rows': entries.length + 2 }" :id="id + 'start-menu'">
    <span class="win98-start-brand" aria-hidden="true"><PixelText>{{ title }}</PixelText></span>
    <Button variant="plain" v-for="(entry, index) in entries" :autofocus="index === 0" :key="entry.id" :label="entry.label"
      :data-start-link="entry.id" v-context-commands="() => commandsFor(entry)" :href="entry.href" @click="$emit('select', entry)">
      <img v-if="entry.icon" class="win98-app-icon" :src="entry.icon" width="16" height="16" alt="" draggable="false">
    </Button>
    <hr v-if="entries.length">
    <Button variant="plain" :id="id + 'open-display'" :label="displayPropertiesTitle" aria-haspopup="dialog" :aria-controls="id + 'display-properties'" @click="$emit('display')">
      <img class="win98-app-icon" :src="displayMenuIcon" width="32" height="32" alt="" draggable="false">
    </Button>
    <hr>
    <Button variant="plain" :id="id + 'open-shutdown'" :label="shutDownMenuLabel" aria-haspopup="dialog" :aria-controls="id + 'shutdown'" @click="$emit('shutdown')">
      <img class="win98-app-icon" :src="shutdownIcon" width="32" height="32" alt="" draggable="false">
    </Button>
  </PopupMenu>
</template>

<style>
.win98-start-menu {
  --start-max-height: calc((var(--desktop-height, 100dvh) - var(--desktop-bottom) - var(--safe-area-top)) / var(--window-scale));
  --start-row-height: clamp(24px, calc((var(--start-max-height) - 20px) / var(--start-rows)), 32px);
  --start-icon-size: min(24px, calc(var(--start-row-height) - 6px));
  inset: auto auto calc((var(--desktop-bottom) + var(--desktop-inset-bottom, 0px)) / var(--window-scale))
    calc(2px + (var(--safe-area-left) + var(--desktop-inset-left, 0px)) / var(--window-scale));
  max-height: var(--start-max-height);
  overflow-y: auto;
  padding-inline-start: 23px;
}
.win98-start-menu:popover-open { display: grid; }
.win98-start-menu > :is(button, a) {
  display: grid;
  grid-template-columns: var(--start-icon-size) auto;
  gap: 6px;
  width: auto;
  min-height: var(--start-row-height);
}
.win98-start-menu .win98-app-icon { width: var(--start-icon-size); height: var(--start-icon-size); }
.win98-start-brand {
  position: absolute;
  inset: 3px auto 3px 3px;
  width: 19px;
  padding: 4px 1px;
  color: var(--selection-text);
  background: var(--start-brand-background);
  image-rendering: pixelated;
  writing-mode: vertical-rl;
  transform: rotate(180deg);
  user-select: none;
}
.win98-start-menu hr {
  height: 2px;
  margin: 2px 0;
  border: 0;
  border-top: 1px solid var(--edge-shadow);
  border-bottom: 1px solid var(--edge-highlight);
}
</style>
