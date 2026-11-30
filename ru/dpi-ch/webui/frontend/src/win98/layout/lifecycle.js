import { onBeforeUnmount, ref } from 'vue';

export const useLifetime = () => {
  const controller = new AbortController();
  onBeforeUnmount(() => controller.abort());
  return {
    signal: controller.signal,
    onCleanup: fn => controller.signal.addEventListener('abort', fn, { once: true }),
  };
};

export const useMediaQuery = (query, onChange) => {
  const list = matchMedia(query);
  const matches = ref(list.matches);
  const { signal } = useLifetime();
  list.addEventListener('change', () => {
    matches.value = list.matches;
    onChange?.(list.matches);
  }, { signal });
  return matches;
};

export const observeResize = (onCleanup, targets, callback) => {
  if (typeof ResizeObserver !== 'function') return;
  const observer = new ResizeObserver(callback);
  for (const el of targets) if (el) observer.observe(el);
  onCleanup(() => observer.disconnect());
  return observer;
};
