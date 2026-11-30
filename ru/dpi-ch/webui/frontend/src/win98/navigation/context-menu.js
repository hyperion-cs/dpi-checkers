import { Fragment, h, render } from 'vue';
import Button from '../controls/Button.vue';
import { fitPosition, readSafeArea, viewportArea } from '../layout/geometry.js';

const holdDelay = 550;
const holdMovementThreshold = 8;
const holdTargetSelector = 'button, a, summary, [data-context-hold]';

export const attachContextMenu = (root, menu, { commandsFor, beforeOpen, onShortcut, signal, desktop = false, menuButtons }) => {
  let previousFocus;
  let menuTrigger;
  let hold;
  let suppressClick = false;
  const triggerFor = target => menuButtons?.().find(button => button.contains(target));

  const cancelHold = () => {
    if (!hold) return;
    clearTimeout(hold.timer);
    hold = undefined;
  };

  const close = (restoreFocus = false) => {
    if (menu.matches(':popover-open')) {
      menu.hidePopover();
      menuTrigger?.setAttribute('aria-expanded', 'false');
      menuTrigger = undefined;
      if (restoreFocus) previousFocus?.focus({ preventScroll: true });
    }
    if (desktop && menu.parentElement !== root) root.append(menu);
  };

  const open = (target, x, y, fromKeyboard = false) => {
    if (!(target instanceof Element) || menu.contains(target)) return;
    const commands = commandsFor(target, window.getSelection()?.toString().trim());
    if (!commands?.length) return;
    const preservedFocus = menu.matches(':popover-open') && menu.contains(document.activeElement) ? previousFocus : undefined;
    close(false);
    beforeOpen?.();
    menuTrigger = triggerFor(target);
    menuTrigger?.setAttribute('aria-expanded', 'true');
    const shortcut = target.closest('[data-shortcut]');
    menu.toggleAttribute('data-shortcut-menu', Boolean(shortcut));
    if (shortcut) onShortcut?.(shortcut);
    previousFocus = menuTrigger ?? shortcut ?? preservedFocus ?? document.activeElement;
    if (desktop) (target.closest('dialog[open]') ?? root).append(menu);
    render(h(Fragment, null, commands.map(({ label, action, href, download }) => h(Button, {
      key: label, variant: 'plain', role: 'menuitem', tabindex: -1, label, disabled: !action && !href, href, download,
      onClick: () => {
        close(true);
        action?.();
      },
    }))), menu);
    menu.showPopover();
    positionMenu(menu, root, x, y, desktop);
    (!menuTrigger || fromKeyboard ? menu.querySelector('button:enabled, a') ?? menu : menu).focus({ preventScroll: true });
  };

  const openFromButton = (button, fromKeyboard) => {
    const { left, bottom } = button.getBoundingClientRect();
    open(button, left, bottom, fromKeyboard);
  };

  document.addEventListener('pointerdown', event => {
    cancelHold();
    suppressClick = false;
    if (menu.contains(event.target) || menuTrigger?.contains(event.target)) return;
    close();
    if ((desktop && event.target.closest('[data-window-menu]')) || !root.contains(event.target) ||
        event.pointerType !== 'touch' || !event.isPrimary || !event.target.closest(holdTargetSelector)) return;
    const { clientX, clientY, pointerId, target } = event;
    hold = {
      pointerId, clientX, clientY,
      timer: setTimeout(() => {
        suppressClick = true;
        open(target, clientX, clientY);
      }, holdDelay),
    };
  }, { signal, capture: true });

  document.addEventListener('pointermove', event => {
    if (hold?.pointerId === event.pointerId && Math.hypot(event.clientX - hold.clientX, event.clientY - hold.clientY) > holdMovementThreshold) {
      cancelHold();
    }
  }, { signal, capture: true });
  document.addEventListener('pointerup', cancelHold, { signal, capture: true });
  document.addEventListener('pointercancel', cancelHold, { signal, capture: true });
  document.addEventListener('click', event => {
    if (!suppressClick || !root.contains(event.target)) return;
    suppressClick = false;
    event.preventDefault();
    event.stopImmediatePropagation();
  }, { signal, capture: true });

  if (menuButtons) {
    root.addEventListener('click', event => {
      const button = triggerFor(event.target);
      if (!button) return;
      if (button === menuTrigger) close(true);
      else openFromButton(button, event.detail === 0);
    }, { signal });
    root.addEventListener('keydown', event => {
      const button = triggerFor(event.target);
      if (event.key !== 'ArrowDown' || !button) return;
      event.preventDefault();
      openFromButton(button, true);
    }, { signal });
  }

  root.addEventListener('contextmenu', event => {
    if (event.defaultPrevented) return;
    event.preventDefault();
    const isTouch = event.pointerType === 'touch' || Boolean(hold);
    cancelHold();
    if (isTouch && suppressClick) return;
    suppressClick = isTouch;
    open(event.target, event.clientX, event.clientY);
  }, { signal });

  root.addEventListener('keydown', event => {
    if (event.defaultPrevented || (event.key !== 'ContextMenu' && !(event.shiftKey && event.key === 'F10'))) return;
    event.preventDefault();
    const { left, bottom } = event.target.getBoundingClientRect();
    open(event.target, left, bottom, true);
  }, { signal });

  menu.addEventListener('keydown', event => {
    if (event.key === 'Enter' || event.key === ' ') suppressClick = false;
    if (event.key === 'Escape' || event.key === 'Tab') {
      if (event.key === 'Escape') event.preventDefault();
      close(true);
      return;
    }
    if (menuTrigger && (event.key === 'ArrowLeft' || event.key === 'ArrowRight')) {
      event.preventDefault();
      const buttons = menuButtons();
      openFromButton(buttons[(buttons.indexOf(menuTrigger) + (event.key === 'ArrowRight' ? 1 : -1) + buttons.length) % buttons.length], true);
      return;
    }
    const buttons = [...menu.querySelectorAll('button:enabled, a')];
    const current = buttons.indexOf(document.activeElement);
    const next = {
      ArrowDown: (current + 1) % buttons.length,
      ArrowUp: current > 0 ? current - 1 : buttons.length - 1,
      Home: 0,
      End: buttons.length - 1,
    };
    if (!Object.hasOwn(next, event.key)) return;
    event.preventDefault();
    buttons[next[event.key]]?.focus({ preventScroll: true });
  }, { signal });

  menu.addEventListener('pointermove', event => {
    event.target.closest('button:enabled, a')?.focus({ preventScroll: true });
  }, { signal });

  window.addEventListener('resize', () => close(), { signal });
  document.addEventListener('scroll', event => {
    if (menuTrigger && root.contains(event.target)) close();
  }, { signal, capture: true });
  signal.addEventListener('abort', () => {
    cancelHold();
    close();
    if (desktop) root.append(menu);
    render(null, menu);
  }, { once: true });
};

const positionMenu = (menu, root, x, y, desktop) => {
  const scale = menu.currentCSSZoom ?? (Number(getComputedStyle(menu).getPropertyValue('--window-scale')) || 1);
  const safe = readSafeArea(root);
  const { width, height } = menu.getBoundingClientRect();
  const bounds = desktop ? root.getBoundingClientRect() : viewportArea();
  const { left, top } = fitPosition({ left: x, top: y, width, height }, {
    left: bounds.left + safe.left + 2,
    top: bounds.top + safe.top + 2,
    right: bounds.right - safe.right - 2,
    bottom: bounds.bottom - safe.bottom - 2,
  });
  menu.style.setProperty('--menu-x', `${left / scale}px`);
  menu.style.setProperty('--menu-y', `${top / scale}px`);
};
