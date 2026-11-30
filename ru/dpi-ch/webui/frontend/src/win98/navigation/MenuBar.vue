<script setup>
import '../theme/primitives.css';
import { onMounted, useId, useTemplateRef } from 'vue';
import Button from '../controls/Button.vue';
import { useLifetime } from '../layout/lifecycle.js';
import PopupMenu from './PopupMenu.vue';
import { contextCommands, vContextCommands } from './context-commands.js';
import { attachContextMenu } from './context-menu.js';

defineProps({ items: { type: Array, required: true } });
const root = useTemplateRef('root');
const popup = useTemplateRef('popup');
const id = useId();
const { signal } = useLifetime();
onMounted(() => {
  attachContextMenu(root.value, popup.value.element, {
    commandsFor: target => contextCommands(target, root.value),
    menuButtons: () => [...root.value.querySelectorAll('[data-menu-trigger]')],
    signal,
  });
});
</script>

<template>
  <nav ref="root" class="win98-menu-bar" data-window-menu aria-label="Window commands">
    <Button v-for="item in items" :key="item.id" variant="plain" data-menu-trigger v-context-commands="() => item.commands" :label="item.label"
      aria-haspopup="menu" aria-expanded="false" :aria-controls="id" />
    <PopupMenu ref="popup" :id="id" class="win98-context-menu" role="menu" aria-label="Window commands"
      tabindex="-1" manual />
  </nav>
</template>

<style>
.win98-menu-bar {
  display: flex;
  flex: none;
  gap: 1px;
  padding: 1px 3px;
  border-bottom: 1px solid var(--edge-shadow, #7f7f7f);
  box-shadow: 0 1px var(--edge-highlight, #fff);
}
.win98-menu-bar > button {
  min-height: 18px;
  padding: 0 6px;
  --cursor: var(--cursor-arrow);
}
.win98-menu-bar > button:not([aria-expanded="true"]):hover { box-shadow: var(--raised-bevel, var(--win98-default-raised-bevel)); }
.win98-menu-bar > button[aria-expanded="true"] { box-shadow: var(--pressed-bevel, var(--win98-default-pressed-bevel)); }
</style>
