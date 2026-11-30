<script setup>
import { computed, ref } from 'vue';
import FilterLegend from 'win98/FilterLegend';
import PixelText from 'win98/PixelText';
import ProgressBar from 'win98/ProgressBar';
import Table from 'win98/Table';
import ResultDisclosure from '../ResultDisclosure.vue';
import HostRow from './HostRow.vue';
import { compareHostRows, hostOutcomes } from './hosts.js';

const headings = ['Host', 'Network', 'TLS', { label: 'Checks', compact: true }, { label: 'Timing', compact: true }];

const props = defineProps({ group: { type: Object, required: true }, nested: Boolean });
const selected = ref(hostOutcomes.map(({ tone }) => tone));

const visibleRows = computed(() => props.group.rows.filter(row => selected.value.includes(row.outcome)).sort(compareHostRows));
const filterItems = computed(() => hostOutcomes.map(({ tone, label }) => ({
  id: tone,
  label,
  count: props.group.counts[tone],
  color: tone === 'incomplete' ? 'var(--host-possible-color)' : `var(--status-${tone})`,
})));
const disclosureProps = computed(() => props.nested ? {
  title: props.group.name,
  state: props.group.state,
  tone: props.group.tone,
  busy: props.group.busy,
  issue: props.group.issue,
  available: !!(props.group.progressText || props.group.rows.length || props.group.issue || props.group.farmTimeout),
  startCollapsed: true,
  progressText: props.group.progressText,
} : {});
</script>

<template>
  <component class="dp-host-group" :is="nested ? ResultDisclosure : 'div'" v-bind="disclosureProps">
    <ProgressBar v-if="nested && group.progressText" v-bind="group.progress" />
    <p v-if="group.farmTimeout" class="dp-group-notice"><PixelText>Check timed out before all hosts finished.</PixelText></p>
    <FilterLegend v-if="!nested || group.rows.length" v-model="selected" :items="filterItems" label="Filter hosts by result" />
    <div v-if="group.rows.length" class="dp-host-results">
      <Table layout="cards" class="dp-hosts" :aria-label="group.name + ' hosts'" :columns="headings">
        <tbody role="rowgroup">
          <tr v-if="!visibleRows.length" role="row">
            <td role="cell" :colspan="headings.length"><PixelText>No hosts match the selected filters.</PixelText></td>
          </tr>
          <HostRow v-for="{ host, index } in visibleRows" :key="index" :host="host" />
        </tbody>
      </Table>
    </div>
    <p v-else-if="group.available && !group.progressText && !group.farmTimeout" class="dp-group-notice">
      <PixelText>{{ group.busy ? 'Waiting for hosts...' : 'No hosts reported.' }}</PixelText>
    </p>
  </component>
</template>

<style>
.dp-group-notice { margin-top: 4px; }
.dp-host-results { margin-top: 4px; border: 1px solid var(--win98-edge-shadow); background: var(--win98-field); }
.dp-disclosure-group .dp-host-results { border: 0; }
.dp-host-group + .dp-host-group { border-top: 1px solid var(--win98-table-divider); }
</style>
