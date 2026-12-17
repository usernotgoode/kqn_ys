<script setup lang="ts">
import MqttTargetsView from "@ihmeng/touch-ui/components/MqttTargetsView.vue";
import { api, messageOf } from "../console/backend";
import { notify } from "../console/state";
</script>
<template><MqttTargetsView :api="api" :message-of="messageOf" :notify="notify" topic-placeholder="例如：air/air1/telemetry" /></template>
