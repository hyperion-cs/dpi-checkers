<script setup>
import { computed } from 'vue';
import StatusText from 'win98/StatusText';
import FactTable from '../fields/FactTable.vue';
import { useAppState } from '../session/app-state.js';

const { connected, serverInfo } = useAppState();

const rows = computed(() => {
  const info = serverInfo.value;
  if (!info) return [];
  const started = new Date(info.started_at);
  return [
    { label: 'Config path', value: info.config_path || undefined, kind: 'copyable' },
    { label: 'Data path', value: info.data_path || undefined, kind: 'copyable' },
    { label: 'Started at', value: Number.isFinite(started.getTime()) ? formatStartedAt(started) : undefined },
  ];
});

const pad = value => String(value).padStart(2, '0');
const formatStartedAt = date => {
  const offset = -date.getTimezoneOffset();
  const abs = Math.abs(offset);
  const mins = abs % 60;
  const tz = offset === 0 ? 'UTC' : `UTC${offset > 0 ? '+' : '-'}${Math.floor(abs / 60)}${mins ? ':' + pad(mins) : ''}`;
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())} ${tz}`;
};
</script>

<template>
  <section class="dp-content" aria-label="Server">
    <FactTable v-if="rows.length" :rows="rows" aria-label="Server information" />
    <p v-else role="status">
      <StatusText busy>{{ connected ? 'Loading server information...' : 'Connecting to server...' }}</StatusText>
    </p>
  </section>
</template>
