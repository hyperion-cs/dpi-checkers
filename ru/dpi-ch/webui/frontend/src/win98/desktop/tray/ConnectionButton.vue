<script setup>
import TrayButton from './TrayButton.vue';
// Original 16px connection icons from the Vintage Icons archive.
import connectedIcon from './icons/dial-up-connected.gif?inline';
import stillIcon from './icons/dial-up-connected-still.png?inline';
import disconnectedIcon from './icons/dial-up-disconnected.png?inline';

defineProps({ connected: Boolean });
</script>

<template>
  <TrayButton :label="connected ? 'Connection status: Connected' : 'Connection status: Disconnected'"
    :icon="connected ? connectedIcon : disconnectedIcon" :still-icon="connected ? stillIcon : undefined" />
</template>
