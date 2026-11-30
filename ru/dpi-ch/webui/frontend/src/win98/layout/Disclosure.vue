<script>
const disclosureVisibility = Symbol('disclosure visibility');
</script>

<script setup>
import { computed, inject, provide, ref, watch } from 'vue';
import PixelText from '../theme/PixelText.vue';

const props = defineProps({
  title: String,
  available: { type: Boolean, default: true },
  defaultOpen: Boolean,
  group: Boolean,
});
const expanded = defineModel('expanded', { type: Boolean, default: undefined });
const open = computed(() => props.available && (expanded.value ?? props.defaultOpen));

const ancestorVisible = inject(disclosureVisibility, undefined);
const visible = computed(() => open.value && (ancestorVisible?.value ?? true));
const mountedGroup = ref(false);
provide(disclosureVisibility, visible);
watch(visible, shown => {
  if (shown && props.group) mountedGroup.value = true;
}, { immediate: true });

const update = next => {
  if (props.available && next !== open.value) expanded.value = next;
};
</script>

<template>
  <details class="win98-disclosure" :open="open || undefined" :data-ready="available ? '' : undefined"
    @toggle="update($event.currentTarget.open)">
    <summary :tabindex="available ? undefined : -1" @click.prevent="update(!open)">
      <PixelText>{{ title }}</PixelText>
      <slot name="status" />
    </summary>
    <div v-if="visible || mountedGroup" class="win98-disclosure-body" :class="{ 'win98-disclosure-children': group }"><slot /></div>
  </details>
</template>

<style>
.win98-disclosure > summary {
  display: grid;
  grid-template-columns: 9px minmax(0, 1fr) auto;
  align-items: center;
  gap: 4px;
  padding: 1px 4px;
  list-style: none;
  overflow-wrap: anywhere;
}
.win98-disclosure > summary::-webkit-details-marker { display: none; }
.win98-disclosure > summary::before {
  content: "";
  width: 9px;
  height: 9px;
  border: 1px solid var(--edge-shadow, #7f7f7f);
  background:
    linear-gradient(var(--text, #000), var(--text, #000)) center / 5px 1px no-repeat,
    linear-gradient(var(--text, #000), var(--text, #000)) center / 1px 5px no-repeat,
    var(--field, #fff);
}
.win98-disclosure[open] > summary::before { background-size: 5px 1px, 0 0, auto; }
.win98-disclosure:not([data-ready]) > summary { --cursor: var(--cursor-arrow); }
.win98-disclosure:not([data-ready]) > summary::before { visibility: hidden; }
.win98-disclosure-body {
  margin: 0 3px 3px 11px;
  padding: 4px;
  border: 1px solid var(--edge-shadow, #7f7f7f);
  background: var(--face, #c0c0c0);
}
.win98-disclosure-children { margin: 0 0 2px 13px; border: 0; padding: 0; background: transparent; }
</style>
