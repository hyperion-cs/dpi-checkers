<script setup>
import { computed } from 'vue';
import DisclosureGroup from 'win98/DisclosureGroup';
import PixelText from 'win98/PixelText';
import ProgressBar from 'win98/ProgressBar';
import StatusBar from 'win98/StatusBar';
import FactTable from '../fields/FactTable.vue';
import { useAppState } from '../session/app-state.js';
import DnsResults from './dns/DnsResults.vue';
import ResultDisclosure from './ResultDisclosure.vue';
import { runPresentation } from './run-presentation.js';
import CheckStatus from './status/CheckStatus.vue';
import StatusValue from './status/StatusValue.vue';
import HostGroup from './webhost/HostGroup.vue';

const { run } = defineProps({ run: Object });
const { checks, connected, loading } = useAppState();

const view = computed(() => runPresentation(run, checks.value));
const isAll = computed(() => run?.kind === 'all');
const isWebhost = computed(() => run?.kind === 'webhost');
const lastEvent = computed(() => runEventText(run?.last_event));

const taskName = ({ kind, part, group }) =>
  kind === 'dns' ? `dns:${part}` : kind === 'webhost' ? `webhost[${group}]` : kind === 'cidr' ? 'cidrwhitelist' : kind;

const runEventText = event => {
  switch (event?.code) {
    case 'started': return 'started';
    case 'task_ready': return `${taskName(event)} ready`;
    case 'resolver': return `${taskName(event)} result received`;
    case 'provider':
    case 'host': return `${taskName(event)}: "${event.subject}" ready`;
    default: return undefined;
  }
};
</script>

<template>
  <section :key="run?.id" class="dp-content" data-screen="run"
    :aria-labelledby="run?.imported ? 'dp-run-id' : 'dp-run-title'">
    <template v-if="run && view">
      <StatusBar :stretch="!!view.progress && !run.imported">
        <code id="dp-run-id" :title="run.imported ? undefined : run.id">
          <PixelText>{{ run.imported ? run.fileName : 'Run ' + run.id.slice(0, 7) }}</PixelText>
        </code>
        <template #status>
          <StatusValue v-if="view.headerIssue && !view.running" id="dp-run-status"
            :status="view.headerIssue" :summary="view.summary" :check="view.headerCheck" />
          <CheckStatus v-else id="dp-run-status" :tone="run.imported ? undefined : view.summary.tone"
            :busy="view.running" mark-success>
            {{ view.statusText }}
          </CheckStatus>
        </template>
        <template v-if="view.progressText" #progress>
          <ProgressBar id="dp-run-meter" v-bind="view.progress" />
        </template>
      </StatusBar>
      <p v-if="!connected && view.running" role="status"><CheckStatus busy>Disconnected. Reconnecting...</CheckStatus></p>
      <p v-if="!view.results.length && !view.running && run.status === 'done'">
        <PixelText>No checks configured.</PixelText>
      </p>
      <div v-if="view.results.length" class="dp-list" :data-single-group="isWebhost ? '' : undefined" aria-label="Check results">
        <template v-for="result in view.results" :key="result.kind">
          <component v-if="result.kind === 'dns' || result.kind === 'webhost'"
            :is="isAll ? ResultDisclosure : 'section'" :data-result="result.kind" :aria-label="result.title"
            :class="{ 'dp-disclosure-group': isAll }"
            v-bind="isAll ? { ...result, group: true, available: true } : {}">
            <DisclosureGroup v-if="result.kind === 'dns'" class="dp-dns-parts" :items="view.dns"
              :default-open="!isAll" :reset-key="run.id" v-slot="{ item: part, expanded, setOpen }">
              <ResultDisclosure
                :title="(isAll ? '' : 'DNS ') + part.label"
                :data-part="part.id" :state="part.state" :tone="part.tone" :progress-text="part.progressText"
                :issue="part.issue" :verdict="part.verdict" :busy="part.busy" available :start-collapsed="isAll"
                :expanded="expanded" @update:expanded="setOpen">
                <DnsResults :section="part" />
              </ResultDisclosure>
            </DisclosureGroup>
            <div v-else id="dp-host-groups" aria-label="Webhost groups">
              <HostGroup v-for="group in view.groups" :key="group.name" :group="group" :nested="isAll" />
            </div>
          </component>
          <ResultDisclosure v-else v-bind="result" :title="isAll ? result.title : 'Result'"
            :start-collapsed="isAll" :state="isAll ? result.state : undefined">
            <StatusValue v-if="result.kind === 'cidr'" id="dp-cidr-result" check="CIDR whitelist" cidr
              :status="view.cidrStatus" />
            <FactTable v-else :aria-label="result.title" body-id="dp-whoami-result" :rows="view.whoamiRows" />
          </ResultDisclosure>
        </template>
      </div>
      <p v-if="isAll && view.running && lastEvent" class="dp-run-event" role="status">
        <PixelText>{{ lastEvent }}</PixelText>
      </p>
    </template>
    <p v-else-if="connected && !loading"><PixelText>Start a check from Menu or import a result file.</PixelText></p>
  </section>
</template>

<style>
.dp-list {
  min-width: 0;
  margin-top: 2px;
  border: 1px solid;
  border-color: var(--win98-edge-shadow) var(--win98-edge-highlight) var(--win98-edge-highlight) var(--win98-edge-shadow);
  background: var(--win98-field);
}
.dp-list > * + * { border-top: 1px solid var(--win98-table-divider); }
.dp-run-event { overflow-wrap: anywhere; }
#dp-cidr-result { --status-ink: var(--win98-text); --status-swatch: inline-block; }
.dp-list[data-single-group] { margin-top: 0; border: 0; background: transparent; }
</style>
