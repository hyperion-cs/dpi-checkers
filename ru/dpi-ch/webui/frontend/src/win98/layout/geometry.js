export const workAreaKey = Symbol('window work area');
export const modalOpenKey = Symbol('desktop modal open');

export const clamp = (value, low, high) => Math.max(low, Math.min(value, high));

export const viewportArea = () => ({ top: 0, left: 0, right: window.innerWidth, bottom: window.innerHeight });

export const sameArea = (a, b) => Boolean(
  a && b && a.left === b.left && a.top === b.top && a.right === b.right && a.bottom === b.bottom,
);

export const fitPosition = (rect, area) => ({
  left: clamp(rect.left, area.left, area.right - rect.width),
  top: clamp(rect.top, area.top, area.bottom - rect.height),
});

export const readSafeArea = element => {
  const style = getComputedStyle(element);
  const inset = side => Number.parseFloat(style.getPropertyValue(`--safe-area-${side}`)) || 0;
  return { top: inset('top'), right: inset('right'), bottom: inset('bottom'), left: inset('left') };
};
