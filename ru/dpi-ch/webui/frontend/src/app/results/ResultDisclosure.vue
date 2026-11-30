<script setup>
import CheckStatus from './status/CheckStatus.vue';
import StatusValue from './status/StatusValue.vue';
import Disclosure from 'win98/Disclosure';
import { computed } from 'vue';
import { resultSummary } from './status/status.js';
const props = defineProps({
  kind: String, title: String, state: String, tone: String, busy: Boolean, available: Boolean, issue: Object, verdict: Object,
  startCollapsed: Boolean,
  group: Boolean,
  progressText: String,
});
const expanded = defineModel('expanded', { type: Boolean, default: undefined });
const summary = computed(() => resultSummary(props.state, props.tone));
</script>

<template>
  <Disclosure v-model:expanded="expanded" :title="title" :data-result="kind"
    :available="available" :group="group" :default-open="!startCollapsed">
    <template #status>
      <StatusValue v-if="state && verdict && !issue && !busy" :status="verdict" mark-success :check="title" />
      <StatusValue v-else-if="state && issue && !busy" :status="issue" :summary="summary" :check="title" />
      <CheckStatus v-else-if="state" :tone="summary.tone" :busy="busy" mark-success>
        {{ progressText ?? summary.label }}
      </CheckStatus>
    </template>
    <slot />
  </Disclosure>
</template>
