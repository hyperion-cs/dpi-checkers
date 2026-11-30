<script setup>
import { computed } from 'vue';
import InlineList from 'win98/InlineList';
import PixelText from 'win98/PixelText';
import PropertyCell from 'win98/PropertyCell';
import Table from 'win98/Table';
import LocationValue from '../../fields/LocationValue.vue';
import { addressColumns, addressFields, ipKindLabel } from '../address-fields.js';
import CheckStatus from '../status/CheckStatus.vue';
import StatusValue from '../status/StatusValue.vue';
import { orderLeakAddresses } from './addresses.js';

const providerColumns = [{ label: 'Provider', compact: true }, 'Result'];
const leakHeadings = addressColumns.map(({ label, compact }) => ({ label, compact: !!compact }));

const props = defineProps({ section: { type: Object, required: true } });

const leakRows = computed(() => orderLeakAddresses(props.section.report?.Items ?? []).map(address => ({
  ip: address.Ip ?? '',
  ipKind: ipKindLabel(address.IpKind),
  fields: addressFields(address),
})));
</script>

<template>
  <template v-if="section.id === 'system'">
    <InlineList v-if="section.statuses?.length" :items="section.statuses" v-slot="{ item: status }">
      <StatusValue :status="status" success="Not detected" mark-success compact check="DNS System (default)" />
    </InlineList>
    <CheckStatus v-else-if="section.busy" busy compact>Checking...</CheckStatus>
    <PixelText v-else>—</PixelText>
  </template>
  <template v-else-if="section.id === 'leak'">
    <Table v-if="leakRows.length" layout="pairs" class="dp-dns-leak" role="table" aria-label="DNS leak resolvers" :columns="leakHeadings">
      <tbody role="rowgroup">
        <tr v-for="{ ip, ipKind, fields } in leakRows" :key="ip" role="row">
          <PropertyCell v-for="({ key, label, value, kind }, index) in fields" :key="key"
            :label="label" :row-header="index === 0">
            <LocationValue v-if="kind === 'location'" :code="value" />
            <PixelText v-else>{{ value == null || value === '' ? '—' : value }}<template v-if="index === 0 && ipKind">; {{ ipKind }}</template></PixelText>
          </PropertyCell>
        </tr>
      </tbody>
    </Table>
    <p v-else><PixelText>{{ section.busy ? 'Waiting for resolvers...' : 'No resolvers reported' }}</PixelText></p>
  </template>
  <template v-else>
    <Table v-if="section.rows.length" class="dp-dns-table" :aria-label="section.label + ' DNS providers'" :columns="providerColumns">
      <tbody>
        <tr v-for="{ name, statuses } in section.rows" :key="name">
          <th scope="row"><PixelText>{{ name }}</PixelText></th>
          <td>
            <InlineList v-if="statuses?.length" :items="statuses" v-slot="{ item: status }">
              <StatusValue :status="status" success="Not detected" mark-success compact :check="'DNS ' + section.label" :subject="name" />
            </InlineList>
            <CheckStatus v-else-if="section.busy" busy compact>Checking...</CheckStatus>
            <PixelText v-else>—</PixelText>
          </td>
        </tr>
      </tbody>
    </Table>
    <p v-else-if="section.noProvidersConfigured"><PixelText>No providers configured</PixelText></p>
    <p v-else><PixelText>{{ section.busy ? 'Waiting for providers...' : 'No providers reported' }}</PixelText></p>
  </template>
</template>
