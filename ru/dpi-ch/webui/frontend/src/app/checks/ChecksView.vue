<script setup>
import { computed } from 'vue';
import { useRouter } from 'vue-router';
import { useAppState } from '../session/app-state.js';
import { vContextCommands } from 'win98/contextCommands';
import StatusText from 'win98/StatusText';
import Button from 'win98/Button';
import Table from 'win98/Table';
import TableScrollArea from 'win98/TableScrollArea';
import PixelText from 'win98/PixelText';

const router = useRouter();
const { checks, canStart, connected, loading, liveRun, start } = useAppState();
const runningRun = computed(() => liveRun.value?.status === 'running' ? liveRun.value : undefined);
const openRun = () => void router.push({ name: 'run' });

const commandsFor = check => [
  { label: 'Run Check', action: canStart.value ? () => start(check) : undefined },
];
</script>

<template>
  <section class="dp-content" data-screen="checks" aria-labelledby="dp-checks-title">
    <h2 id="dp-checks-title"><PixelText>Select what you want to check.</PixelText></h2>
    <p v-if="!connected" role="status"><StatusText busy>Connecting to server...</StatusText></p>
    <p v-else-if="loading" role="status"><StatusText busy>Loading checks...</StatusText></p>
    <p v-else-if="runningRun" class="dp-running-notice" role="status">
      <StatusText busy>
        <template #action>
          <PixelText>Running: </PixelText><Button variant="link" class="dp-running-link" :label="runningRun.title || runningRun.check" @click="openRun" />
        </template>
      </StatusText>
    </p>
    <TableScrollArea fill class="dp-check-list" port-id="dp-checks-scroll" label="Checks">
      <Table layout="actions" class="dp-check-table" aria-label="Checks" :columns="['Check', 'Description']">
        <tbody role="rowgroup">
          <tr role="row" v-for="check in checks" :key="check.id" v-context-commands="() => commandsFor(check)" @click="start(check)">
            <th scope="row" role="rowheader">
              <Button variant="plain" :data-start="check.id" :disabled="!canStart">
                <PixelText bold>{{ check.title }}</PixelText>
              </Button>
            </th>
            <td role="cell"><PixelText>{{ check.description }}</PixelText></td>
          </tr>
        </tbody>
      </Table>
    </TableScrollArea>
  </section>
</template>

<style>
.dp-content[data-screen="checks"] { display: flex; flex-direction: column; flex: auto; min-height: 0; }
.dp-check-list { min-height: 0; }
.dp-running-link { color: var(--win98-link-text); }
</style>
