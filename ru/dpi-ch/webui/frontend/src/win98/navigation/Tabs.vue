<script setup>
import Button from '../controls/Button.vue';
import PixelText from '../theme/PixelText.vue';

defineProps({ items: { type: Array, required: true }, label: String, active: String });
const emit = defineEmits(['select']);
</script>

<template>
  <nav class="win98-nav" :aria-label="label">
    <Button variant="plain" v-for="item in items" :key="item.id" :data-view="item.id"
      :aria-current="active === item.id ? 'page' : undefined"
      @click="active !== item.id && emit('select', item.id)">
      <span class="win98-tab"><span><PixelText>{{ item.label }}</PixelText></span></span>
    </Button>
  </nav>
  <div class="win98-tab-panel"><slot /></div>
</template>

<style>
.win98-nav {
  --tab-height: 18px;
  --active-tab-height: calc(var(--tab-height) + 3px);
  container: program-tabs / inline-size;
  position: relative;
  z-index: 1;
  display: flex;
  flex: none;
  flex-wrap: wrap;
  align-items: flex-end;
  padding: 0 5px;
  margin: 3px 3px 0;
}
.win98-nav button {
  position: relative;
  display: flex;
  align-items: flex-end;
  min-height: var(--target-height, 23px);
  padding: 0;
  border: 0;
  background: none;
}
.win98-tab {
  position: relative;
  isolation: isolate;
  display: grid;
  place-items: center;
  min-width: 60px;
  height: var(--tab-height);
  padding-inline: 7px;
}
@container program-tabs (width < 244px) {
  .win98-tab { min-width: 0; padding-inline: 5px; }
}
.win98-tab::before {
  position: absolute;
  inset: 0;
  z-index: -1;
  clip-path: polygon(0 2px, 1px 2px, 1px 1px, 2px 1px, 2px 0,
    calc(100% - 2px) 0, calc(100% - 2px) 1px, calc(100% - 1px) 1px,
    calc(100% - 1px) 2px, 100% 2px, 100% 100%, 0 100%);
  background:
    linear-gradient(var(--edge-highlight, #fff), var(--edge-highlight, #fff)) center top / calc(100% - 4px) 1px no-repeat,
    linear-gradient(var(--edge-highlight, #fff), var(--edge-highlight, #fff)) left 1px top 1px / 1px 1px no-repeat,
    linear-gradient(var(--edge-dark, #000), var(--edge-dark, #000)) right 1px top 1px / 1px 1px no-repeat,
    linear-gradient(var(--edge-highlight, #fff), var(--edge-highlight, #fff)) left bottom / 1px calc(100% - 2px) no-repeat,
    linear-gradient(var(--edge-shadow, #7f7f7f), var(--edge-shadow, #7f7f7f)) right 1px bottom / 1px calc(100% - 2px) no-repeat,
    linear-gradient(var(--edge-dark, #000), var(--edge-dark, #000)) right bottom / 1px calc(100% - 2px) no-repeat,
    var(--face, #c0c0c0);
  content: "";
}
.win98-nav [aria-current] {
  z-index: 1;
  --cursor: var(--cursor-arrow);
}
.win98-nav [aria-current] .win98-tab { height: var(--active-tab-height); }
.win98-nav [aria-current] .win98-tab::before { inset: 0 -2px -1px; }
.win98-nav button:focus-visible { outline: none; }
.win98-nav button:focus-visible .win98-tab > span { outline: 1px dotted currentColor; outline-offset: 1px; }

.win98-tab-panel {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
  margin: 0 3px 3px;
  border: 1px solid var(--edge-shadow, #7f7f7f);
  border-top-color: var(--edge-highlight, #fff);
  border-left-color: var(--edge-highlight, #fff);
}

@media (pointer: coarse) {
  .win98-nav { --tab-height: 24px; }
  .win98-nav button { min-height: var(--active-tab-height); }
}
</style>
