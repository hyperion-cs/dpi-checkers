import { computed, ref } from 'vue';
import { useMediaQuery } from '../../layout/lifecycle.js';
import { finePointerQuery } from '../../layout/pointer-drag.js';

export const themes = [
  { id: 'windows-standard', label: 'Light' },
  { id: 'high-contrast-black', label: 'Dark' },
];
const defTheme = themes[0].id;
const defDesktopScale = 100;
const defTouchScale = 130;

export const scaleRange = { min: 80, max: 160, step: 10 };

export const useDisplaySettings = storagePrefix => {
  const themeKey = storagePrefix + '.theme';
  const scaleKey = storagePrefix + '.scale';
  const desktop = useMediaQuery(finePointerQuery);
  const coarse = useMediaQuery('(pointer: coarse)');
  const defaults = computed(() => ({ theme: defTheme, scale: coarse.value ? defTouchScale : defDesktopScale }));
  const read = () => {
    const automatic = { theme: defTheme, scale: null };
    if (!storagePrefix) return automatic;
    try {
      const theme = localStorage.getItem(themeKey);
      const scale = Number(localStorage.getItem(scaleKey));
      const { min, max, step } = scaleRange;
      return {
        theme: themes.some(item => item.id === theme) ? theme : defaults.value.theme,
        scale: scale >= min && scale <= max && scale % step === 0 ? scale : null,
      };
    } catch {
      return automatic;
    }
  };

  const settings = ref(read());
  const scale = computed(() => (desktop.value ? 1.5 : 1) * (settings.value.scale ?? defaults.value.scale) / 100);

  const set = value => {
    settings.value = value;
    if (!storagePrefix) return;
    try {
      if (value.theme === defTheme) localStorage.removeItem(themeKey);
      else localStorage.setItem(themeKey, value.theme);
      if (value.scale === null) localStorage.removeItem(scaleKey);
      else localStorage.setItem(scaleKey, String(value.scale));
    } catch {
      // The settings still apply to this desktop when storage is unavailable.
    }
  };

  return { settings, set, defaults, scale, coarse };
};
