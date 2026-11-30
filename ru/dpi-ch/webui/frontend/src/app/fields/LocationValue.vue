<script setup>
import flagAliases from './flag-aliases.json';
import PixelText from 'win98/PixelText';
import { computed, ref, watch } from 'vue';
const props = defineProps({ code: String });
const unavailable = ref(false);
const flag = computed(() => {
  if (!/^[a-z]{2}$/i.test(props.code)) return '';
  const code = props.code.toLowerCase();
  return `${import.meta.env.BASE_URL}flags18x12/${flagAliases[code] ?? code}.png`;
});
watch(flag, () => { unavailable.value = false; });
</script>

<template>
  <span v-if="flag" class="dp-location"><img v-if="!unavailable" :src="flag" width="18" height="12" alt="" @error="unavailable = true"><PixelText>{{ code }}</PixelText></span>
  <PixelText v-else>{{ code || '—' }}</PixelText>
</template>

<style>
.dp-location {
  display: inline-flex;
  align-items: baseline;
  gap: 3px;
}
.dp-location img {
  align-self: center;
  flex: none;
  image-rendering: pixelated;
}
</style>
