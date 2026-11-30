<script setup>
import PixelText from '../theme/PixelText.vue';
import Table from './Table.vue';

defineProps({
  rows: { type: Array, required: true },
  columns: Array,
  bodyId: String,
});
</script>

<template>
  <Table class="win98-fact-table" :columns="columns">
    <tbody :id="bodyId">
      <tr v-for="row in rows" :key="row.key ?? row.label">
        <th scope="row" data-compact><PixelText>{{ row.label }}</PixelText></th>
        <td><slot name="value" :row="row"><PixelText>{{ row.value ?? '—' }}</PixelText></slot></td>
      </tr>
    </tbody>
  </Table>
</template>

<style>
.win98-fact-table tbody th { background: var(--face, #c0c0c0); }
.win98-fact-table tbody tr + tr th { border-top: 1px solid var(--edge-light, #dfdfdf); }
</style>
