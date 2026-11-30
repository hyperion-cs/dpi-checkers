export const finePointerQuery = '(hover: hover) and (pointer: fine)';

export const pointerOrigin = (event, element) => {
  const { left, top, width, height } = element.getBoundingClientRect();
  return { id: event.pointerId, x: event.clientX, y: event.clientY, left, top, width, height };
};

export const pointerDelta = (event, origin) => ({
  dx: event.clientX - origin.x,
  dy: event.clientY - origin.y,
});

export const usePointerDrag = ({ onStart, onMove, onEnd }) => {
  let drag;
  return {
    start: event => {
      const state = onStart(event);
      if (!state) return;
      drag = { id: event.pointerId, ...state };
      const capture = state.capture ?? event.currentTarget;
      if (state.captureNow ?? true) capture?.setPointerCapture(event.pointerId);
    },
    move: event => {
      if (drag?.id !== event.pointerId) return;
      onMove(event, drag);
    },
    end: event => {
      if (drag?.id !== event.pointerId) return;
      const finished = drag;
      drag = undefined;
      onEnd?.(event, finished);
    },
    reset: () => { drag = undefined; },
  };
};
