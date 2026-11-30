<script setup>
import { computed, inject } from 'vue';
import CheckStatus from './CheckStatus.vue';
import Button from 'win98/Button';
import { resultDetailsDialogId, resultDialogsKey } from '../dialogs/ResultDialogs.vue';
import { statusPresentation } from './status.js';

const props = defineProps({ status: Object, success: String, markSuccess: Boolean, compact: Boolean, webhostCheck: String, check: String, cidr: Boolean, subject: String, summary: Object });
const { showDetails } = inject(resultDialogsKey);
const presentation = computed(() => statusPresentation(props.status, {
  success: props.success,
  markSuccess: props.markSuccess,
  webhostCheck: props.webhostCheck,
  cidr: props.cidr,
}));

const inspect = () => {
  const { label, details } = presentation.value;
  const detailLabel = details.label ?? label;
  const outcome = !props.summary || props.summary.label === detailLabel
    ? (details.cause ?? '')
    : [detailLabel, details.cause].filter(Boolean).join('; ');
  showDetails({
    label: detailLabel,
    ...details,
    outcome,
    context: [props.check, props.subject].filter(Boolean).join('; '),
  });
};
</script>

<template>
  <CheckStatus :align-icons="!!webhostCheck" :compact="compact" :tone="summary ? summary.tone : presentation.tone"
    :icon="summary ? undefined : presentation.icon">
    <template v-if="presentation.details" #action>
      <Button variant="link" :label="summary?.label ?? presentation.label" aria-haspopup="dialog"
        :aria-controls="resultDetailsDialogId" @click.stop="inspect" />
    </template>
    {{ summary?.label ?? presentation.label }}
  </CheckStatus>
</template>
