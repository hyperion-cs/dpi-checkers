<script setup>
import { computed } from 'vue';
import Checkbox from '../controls/Checkbox.vue';
import PixelText from '../theme/PixelText.vue';

const props = defineProps({ items: { type: Array, required: true }, label: { type: String, required: true } });
const selected = defineModel({ type: Array, required: true });

const segments = computed(() => props.items.filter(item => item.count > 0));

const select = (id, visible) => {
  if (visible === selected.value.includes(id)) return;
  selected.value = visible ? [...selected.value, id] : selected.value.filter(value => value !== id);
};
</script>

<template>
  <div class="win98-filter-legend">
    <div class="win98-distribution" aria-hidden="true">
      <span v-for="item in segments" :key="item.id"
        :style="{ flexGrow: item.count, background: item.color }"></span>
    </div>
    <ul :aria-label="label">
      <li v-for="item in items" :key="item.id">
        <Checkbox :model-value="selected.includes(item.id)" @update:model-value="select(item.id, $event)">
          <PixelText :style="{ textDecorationColor: item.color }">{{ item.count }} {{ item.label }}</PixelText>
        </Checkbox>
      </li>
    </ul>
  </div>
</template>

<style>
.win98-filter-legend { container: filter-legend / inline-size; }
.win98-distribution { display: flex; gap: 1px; height: 7px; }
.win98-filter-legend ul { display: flex; flex-wrap: wrap; gap: 1px 8px; margin: 3px 0; padding: 0; list-style: none; }
.win98-filter-legend .win98-pixel-text {
  text-decoration-line: underline;
  text-decoration-thickness: 2px;
  text-decoration-skip-ink: none;
  text-underline-offset: 2px;
}
@container filter-legend (max-width: 430px) {
  .win98-filter-legend ul { column-gap: 3px; }
  .win98-filter-legend .win98-checkbox-option { gap: 2px; }
}
</style>
