const sources = new WeakMap();

const update = (element, { value }) => {
  sources.set(element, value);
  element.setAttribute('data-context-hold', '');
};

export const vContextCommands = {
  mounted: update,
  updated: update,
  unmounted: element => {
    sources.delete(element);
    element.removeAttribute('data-context-hold');
  },
};

export const contextCommands = (target, root, copy) => {
  for (let element = target; element && element !== root; element = element.parentElement) {
    const commands = sources.get(element)?.(copy);
    if (commands) return commands;
  }
};
