<script setup>
import PixelText from 'win98/PixelText';
import CopyValue from 'win98/CopyValue';
import PropertyTable from 'win98/PropertyTable';
import CheckStatus from '../results/status/CheckStatus.vue';
import LocationValue from './LocationValue.vue';

defineProps({
  rows: { type: Array, required: true },
  columns: Array,
  bodyId: String,
});
</script>

<template>
  <PropertyTable :rows="rows" :columns="columns" :body-id="bodyId">
    <template #value="{ row: { label, value, display, kind, tone, icon } }">
      <LocationValue v-if="kind === 'location'" :code="value" />
      <CopyValue v-else-if="kind === 'copyable' && value" :value="value" :display="display" :label="'Copy ' + label.toLowerCase()" />
      <CheckStatus v-else-if="kind === 'status'" compact :tone="tone" :icon="icon">{{ value }}</CheckStatus>
      <PixelText v-else>{{ value == null || value === '' ? '—' : value }}</PixelText>
    </template>
  </PropertyTable>
</template>
