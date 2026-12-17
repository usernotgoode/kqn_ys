<script setup lang="ts">
import UpdateHandoff from "@ihmeng/touch-ui/components/UpdateHandoff.vue";
import { updateClient, type InstallRequest } from "../console/updateHandoff";
defineProps<{ request: InstallRequest }>();
</script>
<template><UpdateHandoff :client="updateClient" :request="request" /></template>
