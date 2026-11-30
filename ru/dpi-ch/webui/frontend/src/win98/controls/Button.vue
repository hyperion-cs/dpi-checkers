<script setup>
import '../theme/primitives.css';
import '../theme/font.css';
import { computed } from 'vue';
import PixelText from '../theme/PixelText.vue';

const props = defineProps({
  as: String,
  href: String,
  download: [String, Boolean],
  variant: { type: String, default: 'secondary' },
  type: { type: String, default: 'button' },
  label: String,
});

const tag = computed(() => props.as ?? (props.href ? 'a' : 'button'));
const downloadAttr = computed(() =>
  props.download != null && props.download !== false ? (props.download === true ? '' : props.download) : undefined);
</script>

<template>
  <component class="win98-button" :is="tag"
    :type="tag === 'button' ? type : undefined"
    :href="href"
    :download="downloadAttr"
    :target="href && downloadAttr == null ? '_blank' : undefined"
    :rel="href ? 'noopener' : undefined"
    :class="variant === 'plain' ? undefined : 'win98-' + variant">
    <span v-if="!['plain', 'link'].includes(variant)" class="win98-face"><slot /><PixelText v-if="label != null">{{ label }}</PixelText></span>
    <template v-else><slot /><PixelText v-if="label != null">{{ label }}</PixelText></template>
  </component>
</template>

<style>
:where(.win98-button) { padding: 0; border: 0; border-radius: 0; background: none; }
.win98-button { color: inherit; cursor: var(--cursor, pointer); }
.win98-button:disabled { color: var(--disabled-text, #7f7f7f); cursor: var(--cursor-arrow, default); }
.win98-button :where(.win98-face) { box-sizing: border-box; }

.win98-primary,
.win98-secondary {
  display: inline-flex;
  align-items: center;
  justify-content: flex-start;
  justify-self: start;
  text-decoration: none;
}

.win98-face {
  position: relative;
  display: inline-flex;
  min-height: 23px;
  min-width: 75px;
  align-items: center;
  justify-content: center;
  padding: 2px 8px;
  border: 0;
  box-shadow: var(--raised-bevel, var(--win98-default-raised-bevel));
  background: var(--face, #c0c0c0);
}
.win98-primary .win98-face, .win98-secondary:focus-visible .win98-face { box-shadow: var(--preferred-bevel, var(--win98-default-preferred-bevel)); }
:where(.win98-primary, .win98-secondary):focus-visible { outline: none; }
:where(.win98-primary, .win98-secondary):focus-visible .win98-face::after {
  position: absolute;
  inset: 4px 5px 5px;
  background:
    repeating-linear-gradient(90deg, var(--text, #000) 0 1px, transparent 1px 2px) top / 100% 1px no-repeat,
    repeating-linear-gradient(90deg, var(--text, #000) 0 1px, transparent 1px 2px) bottom / 100% 1px no-repeat,
    repeating-linear-gradient(0deg, var(--text, #000) 0 1px, transparent 1px 2px) left / 1px 100% no-repeat,
    repeating-linear-gradient(0deg, transparent 0 1px, var(--text, #000) 1px 2px) right / 1px 100% no-repeat;
  pointer-events: none;
  content: "";
}
:is(.win98-primary, .win98-secondary):active .win98-face {
  padding: 3px 7px 1px 9px;
  box-shadow: var(--pressed-bevel, var(--win98-default-pressed-bevel));
}

.win98-link { text-align: start; text-decoration: underline; }
.win98-link:focus-visible { outline-offset: 1px; }
</style>
