<script setup lang="ts">
import LockScreen from "@ihmeng/touch-ui/components/LockScreen.vue";
import { login, messageOf, backend } from "../console/backend";
import { homeLogo } from "../console/state";
defineProps<{ now: Date }>();
const emit = defineEmits<{ unlock: [] }>();
</script>
<template><LockScreen :now="now" :name="backend.lockScreenName" :logo-mode="homeLogo.mode.value" :authenticate="login" :error-message="messageOf" @unlock="emit('unlock')" /></template>
