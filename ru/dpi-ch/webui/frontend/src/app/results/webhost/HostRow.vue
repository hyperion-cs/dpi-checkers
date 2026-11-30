<script setup>
import { computed, inject } from 'vue';
import { hostDetailsDialogId, resultDialogsKey } from '../dialogs/ResultDialogs.vue';
import { certificatePreview, hostChecks } from './hosts.js';
import { ipKindLabel } from '../address-fields.js';
import LocationValue from '../../fields/LocationValue.vue';
import CellFields from 'win98/CellFields';
import CellNumber from 'win98/CellNumber';
import PixelText from 'win98/PixelText';
import TableCell from 'win98/TableCell';
import CheckStatus from '../status/CheckStatus.vue';
import StatusValue from '../status/StatusValue.vue';
import Button from 'win98/Button';
import { formatHostTiming, hostCertWarningSummary, hostTotalTimingMs } from './host-details.js';

const props = defineProps({ host: Object });
const { showHostDetails } = inject(resultDialogsKey);
const ipKind = computed(() => ipKindLabel(props.host.IpKind));
const cert = computed(() => certificatePreview(props.host.Tls));
const certWarning = computed(() => hostCertWarningSummary(props.host));
const subject = computed(() => [props.host.Group, props.host.IP].filter(Boolean).join('; '));
const hasNetwork = computed(() => Boolean(props.host.Org || props.host.AS || props.host.Location || props.host.Prefix));
const hasTls = computed(() => Boolean(props.host.Tls?.V || certWarning.value || cert.value.cn || cert.value.san));
const totalTimingMs = computed(() => hostTotalTimingMs(props.host));
const timingDetail = computed(() => formatHostTiming(props.host));
</script>

<template>
  <tr class="dp-host" :data-ip="host.IP" role="row">
    <TableCell header split>
      <div class="dp-host-id">
        <PixelText bold>{{ host.Group || '—' }}</PixelText>
        <div v-if="host.IP" class="dp-host-ip">
          <CheckStatus v-if="ipKind" compact tone="warning" icon="warning">{{ host.IP }}</CheckStatus>
          <PixelText v-else>{{ host.IP }}</PixelText>
        </div>
      </div>
      <Button variant="link" class="dp-host-details" label="Details"
        aria-label="Show host details" aria-haspopup="dialog" :aria-controls="hostDetailsDialogId"
        @click="showHostDetails(host, 'general')" />
    </TableCell>
    <TableCell :empty="!hasNetwork">
      <template v-if="hasNetwork">
        <div v-if="host.Org"><PixelText>{{ host.Org }}</PixelText></div>
        <CellFields v-if="host.AS || host.Location || host.Prefix">
          <div v-if="host.AS || host.Location" class="dp-host-network-id">
            <PixelText v-if="host.AS">{{ host.AS }}</PixelText>
            <LocationValue v-if="host.Location" :code="host.Location" />
          </div>
          <div v-if="host.Prefix"><PixelText>Prefix {{ host.Prefix }}</PixelText></div>
        </CellFields>
      </template>
    </TableCell>
    <TableCell class="dp-host-tls" :empty="!hasTls"
      :style="cert.moreLabel ? { '--cert-more-chars': cert.moreLabel.length } : undefined">
      <template v-if="hasTls">
        <div v-if="host.Tls?.V || certWarning" class="dp-host-tls-head">
          <PixelText v-if="host.Tls?.V">TLS {{ host.Tls.V }}</PixelText>
          <CheckStatus v-if="certWarning" compact tone="warning" icon="warning">
            <template #action>
              <Button variant="link" :label="certWarning" aria-haspopup="dialog"
                :aria-controls="hostDetailsDialogId"
                @click="showHostDetails(host, 'certificate')" />
            </template>
          </CheckStatus>
        </div>
        <div v-if="cert.cn" :class="{ 'dp-host-cert-more-pad': cert.moreLabel && !cert.san }">
          <PixelText>CN {{ cert.cn }}</PixelText>
        </div>
        <div v-if="cert.san" :class="{ 'dp-host-cert-more-pad': cert.moreLabel }">
          <PixelText>SAN {{ cert.san }}</PixelText>
        </div>
        <Button variant="link" v-if="cert.moreLabel" class="dp-cert-more" :label="cert.moreLabel"
          aria-label="Show all certificate names" aria-haspopup="dialog" :aria-controls="hostDetailsDialogId"
          @click="showHostDetails(host, 'certificate')" />
      </template>
    </TableCell>
    <TableCell>
      <CellFields paired>
        <template v-for="{ label, field, kind, success } in hostChecks" :key="field">
          <PixelText>{{ label }}</PixelText>
          <StatusValue :status="host[field]" :success="success" :webhost-check="kind" :check="label" :subject="subject" />
        </template>
      </CellFields>
    </TableCell>
    <TableCell :empty="totalTimingMs == null" :title="timingDetail || undefined" align="middle" card-label="Timing">
      <CellNumber v-if="totalTimingMs != null">{{ totalTimingMs }} ms</CellNumber>
    </TableCell>
  </tr>
</template>

<style>
.dp-host-ip { display: block; }
.dp-host-details { display: block; white-space: nowrap; }
.dp-host-network-id { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0 7px; }
.dp-host-tls { position: relative; }
.dp-host-tls-head { display: flex; flex-wrap: wrap; align-items: flex-start; gap: 0 7px; }
/* Leave room for the expand link even when the last cert line reaches the bottom of the cell. */
.dp-host-cert-more-pad { padding-inline-end: calc(var(--cert-more-chars) * 1ch + 0.5em); }
.dp-cert-more { position: absolute; inset-inline-end: 4px; inset-block-end: 1px; white-space: nowrap; }
</style>
