<script setup>
import { ref, useId } from 'vue';
import Button from '../controls/Button.vue';
import Radio from '../controls/Radio.vue';
import BusyIndicator from '../feedback/BusyIndicator.vue';
import MessageIcon from '../feedback/MessageIcon.vue';
import PixelText from '../theme/PixelText.vue';
import Dialog from '../windows/Dialog.vue';
import { shutDownTitle } from './system-actions.js';

const choices = [
  { id: 'shutdown', label: 'Shut down' },
  { id: 'restart', label: 'Restart' },
];
const defAction = 'restart';

const props = defineProps({ icon: String, id: String, perform: Function });
const open = defineModel('open', { type: Boolean });
const actionGroup = useId();

const action = ref(defAction);
const stopping = ref(false);
const error = ref('');

const reset = () => {
  action.value = defAction;
  error.value = '';
};

const confirm = async event => {
  if (event.defaultPrevented || event.submitter?.value !== 'confirm') return;
  event.preventDefault();
  stopping.value = true;
  error.value = '';
  try {
    await props.perform(action.value);
    open.value = false;
  } catch (err) {
    error.value = err instanceof Error ? err.message : String(err);
  } finally {
    stopping.value = false;
  }
};
</script>

<template>
  <Dialog v-model:open="open" :width="340" :id="id" :title="shutDownTitle"
    close-label="Dismiss Shut Down" :close-disabled="stopping"
    @submit="confirm" @close="reset">
    <div class="win98-shutdown-content">
      <img v-if="icon" class="win98-app-icon" :src="icon" width="32" height="32" alt="" draggable="false">
      <p v-if="stopping" role="status"><BusyIndicator /><PixelText>Shutting down...</PixelText></p>
      <fieldset v-else>
        <legend><PixelText>What do you want to do?</PixelText></legend>
        <Radio v-for="choice in choices" :key="choice.id" v-model="action" :name="actionGroup"
          :value="choice.id" :autofocus="choice.id === defAction">
          <PixelText>{{ choice.label }}</PixelText>
        </Radio>
        <p v-if="error" role="alert"><MessageIcon kind="error" /><PixelText>{{ error }}</PixelText></p>
      </fieldset>
    </div>
    <template #actions>
      <Button type="submit" value="confirm" variant="primary" label="OK" :disabled="stopping" />
      <Button type="submit" value="cancel" variant="secondary" label="Cancel" :disabled="stopping" />
    </template>
  </Dialog>
</template>

<style>
.win98-shutdown-content {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr);
  align-items: start;
  gap: 14px;
  margin: 12px;
}
.win98-shutdown-content fieldset { min-width: 0; margin: 0; padding: 0; border: 0; }
.win98-shutdown-content legend { margin-bottom: 6px; padding: 0; }
.win98-shutdown-content p[role="alert"] { margin-top: 4px; }
</style>
