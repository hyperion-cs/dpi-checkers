<script setup>
import Button from '../controls/Button.vue';

defineProps({
  action: { type: String, required: true },
  label: { type: String, required: true },
});
</script>

<template>
  <Button variant="plain" class="win98-caption-button"
    :data-window-action="action === 'restore' ? 'maximize' : action"
    :data-restore="action === 'restore' ? '' : undefined" :aria-label="label" />
</template>

<style>
.win98-caption-button {
  display: grid;
  place-items: center;
  width: var(--caption-width, 16px);
  height: var(--caption-height, 14px);
  --cursor: var(--cursor-arrow);
}
/* Caption glyphs and bevels follow the theme's native metrics. */
.win98-caption-button::before,
.win98-caption-button::after {
  grid-area: 1 / 1;
  width: var(--caption-width, 16px);
  height: var(--caption-height, 14px);
  content: "";
}
.win98-caption-button::before {
  background: var(--face, #c0c0c0);
  box-shadow: var(--caption-bevel, var(--raised-bevel, var(--win98-default-raised-bevel)));
}
.win98-caption-button::after {
  background: var(--text, #000);
  mask: var(--caption-glyphs, url("./icons/caption-glyphs.png"))
    calc(-1 * var(--caption-width, 16px) * var(--caption-index, 0)) 0 /
    calc(4 * var(--caption-width, 16px)) var(--caption-height, 14px) no-repeat;
  image-rendering: pixelated;
}
.win98-caption-button:disabled::after { background: var(--disabled-text, #7f7f7f); }
.win98-caption-button:active::before { box-shadow: var(--pressed-bevel, var(--win98-default-pressed-bevel)); }
.win98-caption-button[data-window-action="maximize"] { --caption-index: 1; }
.win98-caption-button[data-window-action="maximize"][data-restore] { --caption-index: 2; }
.win98-window-controls > .win98-caption-button[data-window-action="close"]:not(:first-child) { margin-left: 2px; }
.win98-caption-button[data-window-action="close"] { --caption-index: 3; }

@media (forced-colors: active) {
  .win98-caption-button::after { forced-color-adjust: none; background: ButtonText; }
  .win98-caption-button:disabled::after { background: GrayText; }
}
</style>
