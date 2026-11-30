import { onMounted, watch } from 'vue';
import { observeResize, useLifetime } from '../layout/lifecycle.js';
import { planCompactColumns } from './compact-columns.js';

export const useCompactColumns = (container, table, headings) => {
  const { signal, onCleanup } = useLifetime();
  let frame;
  let lastWidth;

  const fit = () => {
    frame = undefined;
    const containerEl = container.value;
    const tableEl = table.value;
    if (signal.aborted || !containerEl || !tableEl) return;

    const tableWidth = containerEl.clientWidth;
    if (!(tableWidth > 0)) {
      lastWidth = 0;
      return;
    }
    lastWidth = Math.round(tableWidth);

    if (getComputedStyle(tableEl).display !== 'table') {
      clearFitAttributes(tableEl);
      return;
    }

    const { columnCount, compactCols } = collectCompactCols(tableEl, headings.value);
    if (!compactCols.length) {
      clearFitAttributes(tableEl);
      return;
    }

    applyCompactPlan(compactCols, planCompactColumns({
      tableWidth,
      flexibleCount: columnCount - compactCols.length,
      columns: measureCompactCols(containerEl, tableEl, tableWidth, compactCols),
    }));
  };

  const schedule = () => {
    if (!signal.aborted) frame ??= requestAnimationFrame(fit);
  };

  watch(headings, schedule);
  onCleanup(() => { if (frame !== undefined) cancelAnimationFrame(frame); });

  onMounted(() => {
    observeResize(onCleanup, [container.value], () => {
      if ((container.value ? Math.round(container.value.clientWidth) : undefined) !== lastWidth) schedule();
    });
    if (typeof MutationObserver === 'function' && table.value) {
      const mutationObserver = new MutationObserver(schedule);
      mutationObserver.observe(table.value, { childList: true, subtree: true, characterData: true });
      onCleanup(() => mutationObserver.disconnect());
    }
    schedule();
    document.fonts?.ready?.then(schedule);
  });
};

const clearFitAttributes = root => {
  for (const el of root.querySelectorAll('[data-compact-fit]')) el.removeAttribute('data-compact-fit');
};

const collectCompactCols = (tableEl, headings) => {
  let columnCount = 0;
  const compactCols = [];

  if (headings) {
    columnCount = headings.length;
    const headerRow = tableEl.tHead?.rows[0];
    headings.forEach((col, i) => {
      if (col?.compact) compactCols.push({ index: i, headerCell: headerRow?.children[i] ?? null, cells: [] });
    });
  } else {
    let firstRow = null;
    for (const tbody of tableEl.tBodies) {
      firstRow = Array.from(tbody.rows, row => Array.from(row.children))
        .find(cells => cells.length > 0 && cells.every(cell => cell.colSpan === 1)) ?? null;
      if (firstRow) break;
    }
    if (firstRow) {
      columnCount = firstRow.length;
      firstRow.forEach((cell, i) => {
        if (cell.hasAttribute('data-compact')) compactCols.push({ index: i, headerCell: null, cells: [] });
      });
    }
  }

  if (!compactCols.length) return { columnCount, compactCols };

  const byIndex = new Map(compactCols.map(col => [col.index, col]));
  Array.from(tableEl.tHead?.rows[0]?.children ?? []).forEach((cell, i) => {
    if (!byIndex.has(i)) cell.removeAttribute('data-compact-fit');
  });

  for (const tbody of tableEl.tBodies) {
    for (const row of tbody.rows) {
      const cells = Array.from(row.children);
      if (cells.length !== columnCount || cells.some(cell => cell.colSpan > 1)) {
        for (const cell of cells) cell.removeAttribute('data-compact-fit');
        continue;
      }
      cells.forEach((cell, i) => {
        const col = byIndex.get(i);
        if (col) col.cells.push(cell);
        else cell.removeAttribute('data-compact-fit');
      });
    }
  }
  return { columnCount, compactCols };
};

const measureCompactCols = (containerEl, tableEl, tableWidth, compactCols) => {
  const setProbe = on => {
    tableEl.toggleAttribute('data-compact-measuring', on);
    for (const col of compactCols) {
      col.headerCell?.toggleAttribute('data-compact-probe', on);
      for (const cell of col.cells) cell?.toggleAttribute('data-compact-probe', on);
    }
  };
  setProbe(true);
  try {
    const rectWidth = containerEl.getBoundingClientRect().width;
    const zoom = rectWidth > 0 ? rectWidth / tableWidth : 1;
    const range = document.createRange();
    const measure = cell => {
      range.selectNodeContents(cell);
      const style = getComputedStyle(cell);
      const insets = ['paddingLeft', 'paddingRight', 'borderLeftWidth', 'borderRightWidth']
        .reduce((sum, prop) => sum + (parseFloat(style[prop]) || 0), 0);
      return Math.ceil(range.getBoundingClientRect().width / zoom + insets);
    };
    return compactCols.map(col => ({
      index: col.index,
      headerWidth: col.headerCell ? measure(col.headerCell) : 0,
      cellWidths: col.cells.map(measure),
    }));
  } finally {
    setProbe(false);
  }
};

const applyCompactPlan = (compactCols, plan) => {
  const setFit = (el, on) => {
    const next = on ? 'on' : 'off';
    if (el.getAttribute('data-compact-fit') !== next) el.setAttribute('data-compact-fit', next);
  };
  compactCols.forEach((col, i) => {
    if (col.headerCell) setFit(col.headerCell, plan[i].headerCompact);
    col.cells.forEach((cell, r) => setFit(cell, plan[i].cellCompact[r]));
  });
};
