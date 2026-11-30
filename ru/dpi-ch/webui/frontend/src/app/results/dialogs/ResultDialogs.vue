<script>
export const resultDialogsKey = Symbol('result dialogs');
export const resultDetailsDialogId = 'dp-result-details';
export const hostDetailsDialogId = 'dp-host-details';
</script>

<script setup>
import { computed, ref, watch } from 'vue';
import Dialog from 'win98/Dialog';
import PixelText from 'win98/PixelText';
import TableScrollArea from 'win98/TableScrollArea';
import Tabs from 'win98/Tabs';
import FactTable from '../../fields/FactTable.vue';
import { hasHostCertificate, hostCertificateRows, hostDetailRows } from '../webhost/host-details.js';

const certColumns = [{ label: 'Field', compact: true }, 'Value'];
const hostTabs = [
  { id: 'general', label: 'General' },
  { id: 'certificate', label: 'Certificate' },
];

const details = defineModel('details', { type: Object });
const hostModal = defineModel('hostModal', { type: Object });
const activeTab = ref('general');

const host = computed(() => hostModal.value?.host);
const hasCert = computed(() => hasHostCertificate(host.value));
const detailRows = computed(() => hostDetailRows(host.value));
const certRows = computed(() => hostCertificateRows(host.value).map((row, key) => ({ key, ...row })));
const activePanel = computed(() => activeTab.value === 'certificate' && hasCert.value
  ? { scrollId: 'dp-cert-scroll', bodyId: 'dp-cert-names', label: 'Certificate', columns: certColumns, rows: certRows.value, tableClass: 'dp-cert-table' }
  : { scrollId: 'dp-host-general-scroll', bodyId: 'dp-host-general', label: 'Host summary', rows: detailRows.value });

watch(hostModal, modal => {
  if (modal) activeTab.value = modal.tab === 'certificate' && hasHostCertificate(modal.host) ? 'certificate' : 'general';
});
</script>

<template>
  <Dialog :open="!!details" :id="resultDetailsDialogId" center-message-icon :width="340" class="dp-result-details-dialog" title="Result details" title-id="dp-result-details-title"
    :message-icon="details?.icon" close-label="Dismiss result details" ok-label="Close"
    :aria-describedby="details?.outcome ? 'dp-result-details-outcome dp-result-details-message' : 'dp-result-details-message'" @close="details = undefined">
    <template v-if="details">
      <p v-if="details.context"><PixelText>{{ details.context }}</PixelText></p>
      <p v-if="details.outcome" id="dp-result-details-outcome"><PixelText>{{ details.outcome }}</PixelText></p>
      <p id="dp-result-details-message"><PixelText>{{ details.explanation }}</PixelText></p>
      <ul v-if="details.items?.length" class="dp-result-details-list">
        <li v-for="(item, index) in details.items" :key="index"><PixelText>{{ item }}</PixelText></li>
      </ul>
    </template>
  </Dialog>
  <Dialog :open="!!hostModal" :id="hostDetailsDialogId" :width="460" fit-height title="Host details" title-id="dp-host-details-title"
    close-label="Dismiss host details" ok-label="Close" @close="hostModal = undefined">
    <component :is="hasCert ? Tabs : 'div'"
      v-bind="hasCert ? { items: hostTabs, active: activeTab, label: 'Host details tabs', onSelect: tab => { activeTab = tab; } } : { class: 'dp-host-plain' }">
      <TableScrollArea fill :class="hasCert ? 'dp-host-panel-scroll' : 'dp-cert-client'" :port-id="activePanel.scrollId" :label="activePanel.label">
        <FactTable :class="activePanel.tableClass" aria-labelledby="dp-host-details-title" :body-id="activePanel.bodyId"
          :columns="activePanel.columns" :rows="activePanel.rows" />
      </TableScrollArea>
    </component>
  </Dialog>
</template>

<style>
.dp-result-details-dialog p + p { margin-top: 5px; }
.dp-result-details-list { margin: 6px 0 0; padding-left: 16px; overflow-wrap: anywhere; }
.dp-result-details-list li + li { margin-top: 3px; }
.dp-host-plain { display: contents; }
.dp-cert-client { min-height: 0; margin: 6px 6px 0; }
.dp-host-panel-scroll { flex: 1; min-height: 0; margin: 5px; }
</style>
