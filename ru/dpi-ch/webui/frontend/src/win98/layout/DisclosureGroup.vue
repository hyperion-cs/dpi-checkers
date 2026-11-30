<script setup>
import { computed, reactive, useTemplateRef, watch } from 'vue';

defineOptions({ inheritAttrs: false });

const props = defineProps({
  items: { type: Array, required: true },
  defaultOpen: Boolean,
  resetKey: [String, Number],
});
const expanded = reactive(new Map());
const group = useTemplateRef('group');
const isOpen = key => expanded.get(key) ?? props.defaultOpen;

watch(() => [props.resetKey, props.defaultOpen], () => expanded.clear());

const panels = computed(() => {
  const result = [];
  for (let index = 0; index < props.items.length; index++) {
    const item = props.items[index];
    const next = props.items[index + 1];
    if (item.pair && item.pair === next?.pair) {
      result.push({ item, position: 'first', partner: index + 1 }, { item: next, position: 'second', partner: index });
      index++;
    } else {
      result.push({ item, position: 'single' });
    }
  }
  return result;
});

const setOpen = (index, value) => {
  const { item, partner } = panels.value[index];
  expanded.set(item.id, value);
  if (!value || partner === undefined) return;
  // CSS chooses a shared row only when the container has room for both panels.
  const children = group.value.children;
  if (children[index].offsetTop === children[partner].offsetTop) {
    expanded.set(panels.value[partner].item.id, true);
  }
};
</script>

<template>
  <div class="win98-disclosure-space">
    <div ref="group" class="win98-disclosure-pair" v-bind="$attrs">
      <div v-for="({ item, position }, index) in panels" :key="item.id" class="win98-disclosure-item" :data-pair-position="position">
        <slot :item="item" :expanded="isOpen(item.id)"
          :set-open="value => setOpen(index, value)" />
      </div>
    </div>
  </div>
</template>

<style>
.win98-disclosure-space { container: disclosure-space / inline-size; }
.win98-disclosure-item + .win98-disclosure-item { border-block-start: 1px solid var(--table-divider, #c0c0c0); }
.win98-disclosure-item summary { overflow-wrap: anywhere; }
@container disclosure-space (min-width: 580px) {
  .win98-disclosure-pair:has(> [data-pair-position="first"]) {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .win98-disclosure-item[data-pair-position="single"] { grid-column: 1 / -1; }
  .win98-disclosure-item[data-pair-position="second"] { border-inline-start: 1px solid var(--table-divider, #c0c0c0); }
  .win98-disclosure-item[data-pair-position="first"]:first-child + [data-pair-position="second"] { border-block-start: 0; }
}
</style>
