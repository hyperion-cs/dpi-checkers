<script setup>
import { computed } from 'vue';
import { reportDownloads } from '../api-paths.js';
import { useAppState } from '../session/app-state.js';
import Toolbar from 'win98/Toolbar';
import StatusText from 'win98/StatusText';
import Button from 'win98/Button';

const props = defineProps({ run: Object });
const { canStop, connected, loading, stop } = useAppState();
const downloads = computed(() => reportDownloads(props.run));
</script>

<template>
  <Toolbar :keep-actions-inline="run?.status === 'running'">
    <h2 id="dp-run-title">
      <StatusText :busy="!run && (!connected || loading)">
        {{ run?.title ?? (!connected ? 'Connecting to server...' : loading ? 'Loading run...' : 'Run unavailable') }}
      </StatusText>
    </h2>
    <template v-if="run?.status === 'running' || downloads.length" #actions>
      <Button v-if="run?.status === 'running'" id="dp-stop" variant="secondary"
        label="Cancel" :disabled="!canStop" @click="stop(run)" />
      <Button v-else v-for="{ format, ...link } in downloads" :key="format" v-bind="link" as="a"
        :id="format === 'json' ? 'dp-download' : 'dp-download-yaml'" :variant="format === 'json' ? 'primary' : 'secondary'" />
    </template>
  </Toolbar>
</template>
