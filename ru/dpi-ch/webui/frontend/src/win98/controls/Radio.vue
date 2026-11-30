<script setup>

const selected = defineModel({ required: true });
defineProps({ name: String, value: { required: true }, autofocus: Boolean, disabled: Boolean });
</script>

<template>
  <label class="win98-radio-option">
    <input v-model="selected" class="win98-radio" type="radio" :name="name" :value="value" :autofocus="autofocus" :disabled="disabled">
    <slot />
  </label>
</template>

<style>
.win98-radio-option {
  display: flex;
  align-items: center;
  gap: 5px;
  min-height: 20px;
  --cursor: var(--cursor-select);
}
.win98-radio {
  --radio-shadow: var(--pressed-shadow, #808080);
  --radio-dark: var(--edge-dark, #000);
  --radio-highlight: var(--edge-highlight, #fff);
  --radio-light: var(--edge-light, #dfdfdf);
  --radio-fill: var(--field, #fff);
  --radio-side: linear-gradient(90deg, var(--radio-shadow) 1px,
    var(--radio-dark) 0 2px, var(--radio-fill) 0 8px, var(--radio-light) 0 9px, var(--radio-highlight) 0);
  display: grid;
  place-items: center;
  appearance: none;
  flex: none;
  width: 12px;
  height: 12px;
  margin: 0;
  border: 0;
  padding: 0;
  outline: none;
  /* Rows of the Windows 98 radio bitmap, in unscaled pixels. */
  background:
    linear-gradient(var(--radio-shadow) 0 0) 4px 0 / 4px 1px,
    linear-gradient(90deg, var(--radio-shadow) 2px, var(--radio-dark) 0 6px,
      var(--radio-shadow) 0) 2px 1px / 8px 1px,
    linear-gradient(90deg, var(--radio-shadow) 1px, var(--radio-dark) 0 3px,
      var(--radio-fill) 0 7px, var(--radio-dark) 0 9px, var(--radio-highlight) 0) 1px 2px / 10px 1px,
    var(--radio-side) 1px 3px / 10px 1px,
    linear-gradient(90deg, var(--radio-shadow) 1px, var(--radio-dark) 0 2px,
      var(--radio-fill) 0 10px, var(--radio-light) 0 11px, var(--radio-highlight) 0) 0 4px / 12px 4px,
    var(--radio-side) 1px 8px / 10px 1px,
    linear-gradient(90deg, var(--radio-shadow) 1px, var(--radio-light) 0 3px,
      var(--radio-fill) 0 7px, var(--radio-light) 0 9px, var(--radio-highlight) 0) 1px 9px / 10px 1px,
    linear-gradient(90deg, var(--radio-highlight) 2px, var(--radio-light) 0 6px,
      var(--radio-highlight) 0) 2px 10px / 8px 1px,
    linear-gradient(var(--radio-highlight) 0 0) 4px 11px / 4px 1px;
  background-repeat: no-repeat;
}
.win98-radio:checked::before {
  width: 4px;
  height: 4px;
  background:
    linear-gradient(var(--text, #000) 0 0) center / 2px 4px no-repeat,
    linear-gradient(var(--text, #000) 0 0) center / 4px 2px no-repeat;
  content: "";
}
.win98-radio-option:has(input:disabled) {
  color: var(--disabled-text, #7f7f7f);
  --cursor: var(--cursor-arrow);
}
.win98-radio:disabled { --text: var(--disabled-text, #7f7f7f); }
.win98-radio-option:has(input:enabled:focus-visible) .win98-pixel-text { outline: 1px dotted currentColor; }
</style>
