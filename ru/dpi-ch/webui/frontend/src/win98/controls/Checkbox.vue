<script setup>
defineProps({ disabled: Boolean, name: String });
const checked = defineModel({ type: Boolean, default: false });
</script>

<template>
  <label class="win98-checkbox-option">
    <input v-model="checked" class="win98-checkbox-input" type="checkbox" :disabled="disabled" :name="name">
    <span class="win98-checkbox" aria-hidden="true"></span>
    <span class="win98-checkbox-label"><slot /></span>
  </label>
</template>

<style>
.win98-checkbox-option {
  position: relative;
  display: flex;
  align-items: center;
  gap: 4px;
  --cursor: var(--cursor-select);
}
.win98-checkbox-input, .win98-checkbox { width: 13px; height: 13px; }
.win98-checkbox-input { position: absolute; inset-inline-start: 0; margin: 0; opacity: 0; }
.win98-checkbox {
  display: grid;
  place-items: center;
  flex: none;
  border: 1px solid;
  border-color: var(--edge-shadow, #7f7f7f) var(--edge-highlight, #fff) var(--edge-highlight, #fff) var(--edge-shadow, #7f7f7f);
  background: var(--field, #fff);
  box-shadow: inset 1px 1px var(--edge-dark, #000), inset -1px -1px var(--edge-light, #dfdfdf);
}
.win98-checkbox-option:active .win98-checkbox { background: var(--face, #c0c0c0); }
.win98-checkbox-input:checked + .win98-checkbox::before {
  width: 7px;
  height: 7px;
  /* The classic stepped checkmark on a seven-pixel grid. */
  background:
    linear-gradient(var(--text, #000) 0 0) 0 2px / 1px 3px,
    linear-gradient(var(--text, #000) 0 0) 1px 3px / 1px 3px,
    linear-gradient(var(--text, #000) 0 0) 2px 4px / 1px 3px,
    linear-gradient(var(--text, #000) 0 0) 3px 3px / 1px 3px,
    linear-gradient(var(--text, #000) 0 0) 4px 2px / 1px 3px,
    linear-gradient(var(--text, #000) 0 0) 5px 1px / 1px 3px,
    linear-gradient(var(--text, #000) 0 0) 6px 0 / 1px 3px;
  background-repeat: no-repeat;
  content: "";
}
.win98-checkbox-option:has(input:disabled) {
  color: var(--disabled-text, #7f7f7f);
  --cursor: var(--cursor-arrow);
}
.win98-checkbox-option:active:has(input:disabled) .win98-checkbox { background: var(--field, #fff); }
.win98-checkbox-input:disabled + .win98-checkbox { --text: var(--disabled-text, #7f7f7f); }
.win98-checkbox-input:focus-visible ~ .win98-checkbox-label { outline: 1px dotted currentColor; }
</style>
