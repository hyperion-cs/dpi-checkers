<script setup>
import '../theme/primitives.css';
import '../theme/font.css';
import { computed, useTemplateRef } from 'vue';
import PixelText from '../theme/PixelText.vue';
import { useCompactColumns } from './use-compact-columns.js';

defineOptions({ inheritAttrs: false });
const props = defineProps({ columns: Array, layout: String });
const headings = computed(() => props.columns?.map(column =>
  typeof column === 'string' ? { label: column } : column));

const container = useTemplateRef('container');
const table = useTemplateRef('table');
useCompactColumns(container, table, headings);
</script>

<template>
  <div ref="container" class="win98-table-columns">
    <!-- Explicit roles preserve table semantics when the responsive layout changes display. -->
    <table ref="table" v-bind="$attrs" class="win98-table" :class="layout === 'actions' ? 'win98-action-table' : 'win98-data-table'" :data-layout="layout" :data-context-table="layout === 'actions' ? undefined : ''" :role="layout ? 'table' : $attrs.role">
      <thead v-if="headings" :role="layout ? 'rowgroup' : undefined">
        <tr :role="layout ? 'row' : undefined">
          <th v-for="(column, index) in headings" :key="index" scope="col"
            :role="layout ? 'columnheader' : undefined" :data-compact="column.compact ? '' : undefined">
            <PixelText>{{ column.label }}</PixelText>
          </th>
        </tr>
      </thead>
      <slot />
    </table>
  </div>
</template>

<style>
.win98-table-columns { container: table-columns / inline-size; min-inline-size: 0; }
.win98-table {
  width: 100%;
  table-layout: auto;
  border-spacing: 0;

  /* Compact columns take their intrinsic width when they fit the table budget. */
  & [data-compact]:not([data-compact-fit="off"]),
  & [data-compact-fit="on"] { width: 1%; white-space: nowrap; }
  & [data-compact-fit="off"] [data-cell-grid] { white-space: normal; }
  &[data-compact-measuring] [data-compact-probe] { white-space: nowrap; }
  &[data-compact-measuring] [data-compact-probe] > * { width: max-content; }
  & :is(th, td) { text-align: start; vertical-align: middle; font-weight: 400; overflow-wrap: anywhere; }
  & thead th { padding: 1px 4px; background: var(--face, #c0c0c0); box-shadow: var(--raised-bevel, var(--win98-default-raised-bevel)); }
  & [data-cell-number] { text-align: end; font-variant-numeric: tabular-nums; }

  &:is([data-layout="pairs"], [data-layout="cards"]) tbody :is(th, td):not(:last-child) {
    border-inline-end: 1px solid var(--table-divider, #c0c0c0);
  }
  &[data-layout="pairs"] [data-cell-label] { display: none; }

  /* In a card, field pairs share a label column and units move next to each value. */
  &[data-layout="cards"] {
    & [data-cell-grid] {
      display: grid;
      grid-template-columns: max-content minmax(min-content, 1fr);
      column-gap: 4px;
      white-space: nowrap;
    }
    & [data-cell-card-label] { display: none; }
    & [data-cell-card-value] { grid-column: 1 / -1; text-align: center; }
  }
}

.win98-action-table tbody {
  & th { padding: 0; }
  & td { padding: 1px 4px; }
  & tr:not(:last-child) > :is(th, td) { border-block-end: 1px solid var(--table-divider, #c0c0c0); }
  & tr:has(button:enabled) td { --cursor: var(--cursor-select); }
  & button { display: block; min-height: var(--list-row-height, 23px); width: 100%; padding: 1px 4px; border: 0; background: none; text-align: inherit; overflow-wrap: anywhere; }
  & tr:has(button:disabled) { color: var(--disabled-text, #7f7f7f); }
  & tr:is(:active, :has(button:focus-visible)):has(button:enabled) { background: var(--selection, #000080); color: var(--selection-text, #fff); }
  & button:focus-visible { outline: 1px dotted var(--selection-text, #fff); outline-offset: -2px; }
}

.win98-data-table {
  background: var(--field, #fff);
  & tbody :is(th, td) { padding: 1px 4px; border-bottom: 1px solid var(--table-divider, #c0c0c0); vertical-align: top; }
  & tbody :is(th, td)[data-cell-align="middle"] { vertical-align: middle; }
  & tbody tr:has(.win98-copy-value) > :is(th, td) { vertical-align: middle; }
  & td { --cursor: var(--cursor-text); }
  & tbody td[data-empty] {
    background: var(--table-empty-cell, repeating-conic-gradient(var(--edge-light, #dfdfdf) 0 25%, var(--field, #fff) 0 50%) 0 0 / 2px 2px);
    --cursor: var(--cursor-arrow);
  }
}

@container table-columns (max-width: 430px) {
  .win98-table[data-layout="actions"] {
    &, & :is(thead, tbody, th, td) { display: block; }
    & tr { display: grid; }
    & thead th + th { display: none; }
    & tbody tr { padding-block: 5px; }
    & tbody tr:not(:last-child) { border-block-end: 1px solid var(--table-divider, #c0c0c0); }
    & tbody tr:not(:last-child) > :is(th, td) { border-block-end: 0; }
    & tbody button { min-height: 0; padding-bottom: 0; }
    & tbody td { padding-top: 0; }
  }
}

@container table-columns (max-width: 650px) {
  .win98-table {
    &:is([data-layout="cards"], [data-layout="pairs"]) :is([data-compact], [data-compact-fit]) { width: auto; white-space: normal; }
    &[data-layout="pairs"] > thead,
    &[data-layout="cards"] > thead th:not(:first-child) {
      position: absolute;
      width: 1px;
      height: 1px;
      padding: 0;
      overflow: hidden;
      clip-path: inset(50%);
    }

    &[data-layout="pairs"] {
      &, & :is(tbody, tbody tr) { display: block; }
      & tbody tr + tr { border-top: 4px solid var(--face, #c0c0c0); }
      & tbody :is(th, td) {
        display: grid;
        grid-template-columns: minmax(0, 36%) minmax(0, 1fr);
        padding: 0;
        border-inline-end: 0;
      }
      & [data-cell-label] { display: block; background: var(--face, #c0c0c0); }
      & [data-cell-label], & [data-cell-value] { padding: 1px 4px; }
    }

    &[data-layout="cards"] {
      &, & > :is(thead, tbody) { display: block; }
      & [data-cell-grid] { white-space: normal; }
      & [data-cell-meta] { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0 7px; }
      & [data-cell-meta] > * { max-inline-size: 100%; }
      & [data-cell-number] { text-align: start; }
      & [data-cell-card-label] { display: inline; }
      & [data-cell-card-value] { grid-column: auto; text-align: start; }
      & [data-cell-split] { display: flex; align-items: flex-start; justify-content: space-between; gap: 6px; }
      & [data-cell-split] > :first-child { min-width: 0; }
      & [data-cell-split] > :last-child { flex: none; }
      & > thead > tr { display: grid; grid-template-columns: minmax(0, 1fr); }
      & > tbody > tr { display: grid; grid-template-columns: max-content minmax(0, 1fr); column-gap: 4px; border-bottom: 1px solid var(--edge-shadow, #7f7f7f); }
      & > tbody > tr > *, & [data-cell-grid] { grid-column: 1 / -1; }
      & > tbody > tr > :has(> [data-cell-grid]), & [data-cell-grid] { display: grid; grid-template-columns: subgrid; }
      & > tbody > tr > :not(:last-child) { border-inline-end: 0; }
      & > tbody > tr > th { background: var(--table-card-heading, var(--edge-light, #dfdfdf)); }
      & td { padding: 0 4px; border-bottom: 0; }
      & > tbody > tr > td[data-empty] { display: none; }
    }
  }
}
</style>
