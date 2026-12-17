<script setup lang="ts">
import logo from "../assets/company-logo.png";
</script>
<template><span class="company-logo"><img :src="logo" alt="艾环梦公司标志" /></span></template>
<style scoped>
.company-logo { position: relative; display: inline-block; width: 64px; aspect-ratio: 5 / 3; flex-shrink: 0; overflow: hidden; background: transparent; border-radius: 4px; }
.company-logo img { position: absolute; width: 172%; max-width: none; height: auto; left: -35%; top: -91%; }
</style>
