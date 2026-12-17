<script setup lang="ts">
defineProps<{ name: string }>();
const paths: Record<string, string> = {
  globe: "M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z M3 12h18 M12 3a18 18 0 0 1 0 18 18 18 0 0 1 0-18Z",
  phone: "M8 3H4a1 1 0 0 0-1 1c0 9.4 7.6 17 17 17a1 1 0 0 0 1-1v-4l-5-2-2 3a15 15 0 0 1-7-7l3-2-2-5Z",
  lock: "M6 10h12v11H6Z M8 10V6a4 4 0 0 1 8 0v4 M12 15v2",
  unlock: "M6 10h12v11H6Z M8 10V6a4 4 0 0 1 8 0 M12 15v2",
  devices:
    "M4 4h16v16H4Z M8 8h8v8H8Z M8 1v3 M16 1v3 M8 20v3 M16 20v3 M1 8h3 M20 8h3 M1 16h3 M20 16h3",
  monitor: "M3 4h18v13H3Z M12 17v4 M7 21h10",
  energy: "m13 2-9 12h7l-1 8 10-13h-7l1-7Z",
  save: "M4 3h13l4 4v14H3V3Z M7 3v6h10V3 M7 21v-8h10v8",
  search: "M17 10a7 7 0 1 1-14 0 7 7 0 0 1 14 0Z m-2 5 6 6",
  shield: "m12 2 9 4v6c0 5-9 10-9 10S3 17 3 12V6Z m-5 10 3 3 6-6",
  refresh:
    "M20 7a9 9 0 0 0-15-2L2 8 M2 2v6h6 M4 17a9 9 0 0 0 15 2l3-3 M22 22v-6h-6",
  upload: "M4 16v5h16v-5 M12 16V3 M6 9l6-6 6 6",
  beam: "M3 4h18v4h-6v8h6v4H3v-4h6V8H3Z",
  shed: "M3 10 12 3l9 7v11H3Z M8 21v-8h8v8 M9 8h6",
  overview: "M3 3h7v7H3Z M14 3h7v7h-7Z M3 14h7v7H3Z M14 14h7v7h-7Z",
  history: "M3 12a9 9 0 1 0 3-6.7 M3 4v5h5 M12 7v5l3 2",
  settings: "M4 7h16 M4 17h16 M8 4v6 M16 14v6",
  gear: "M10 2h4l.6 3.2 1.2.7 3.1-1.1 2 3.4-2.5 2.1v1.4l2.5 2.1-2 3.4-3.1-1.1-1.2.7-.6 3.2h-4l-.6-3.2-1.2-.7-3.1 1.1-2-3.4 2.5-2.1v-1.4L3.1 8.2l2-3.4 3.1 1.1 1.2-.7L10 2Z M14.8 11a2.8 2.8 0 1 1-5.6 0 2.8 2.8 0 0 1 5.6 0Z",
  temperature:
    "M10 14.5V5a2 2 0 0 1 4 0v9.5a4 4 0 1 1-4 0Z M12 10v8 M17 6h3 M17 10h2",
  humidity: "M12 3S5 10 5 15a7 7 0 0 0 14 0c0-5-7-12-7-12Z M9 16a3 3 0 0 0 3 3",
  clock: "M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z M12 7v5l3 2",
  play: "m8 4 12 8-12 8Z",
  stop: "M5 5h14v14H5Z",
  valve: "M5 3h14 M12 3v6 M3 9h18v11H3Z M7 9l10 11 M17 9 7 20",
  close: "m6 6 12 12 M18 6 6 18",
  backspace: "M9 5h12v14H9l-6-7 6-7Z M12 9l6 6m0-6-6 6",
  chart: "M3 3v18h18 M6 16l4-6 4 3 6-8",
  bell: "M4 17h16l-2-4V9a6 6 0 0 0-12 0v4Z M9 21h6",
  transport: "M3 6h18v10H3Z M7 16v3 M17 16v3 M5 21h4 M15 21h4 M6 3h12",
  link: "m9 15 6-6 M8 16l-2 2a3 3 0 0 1-4-4l5-5a3 3 0 0 1 4 0 M16 8l2-2a3 3 0 0 1 4 4l-5 5a3 3 0 0 1-4 0",
};
</script>

<template>
  <svg
    class="app-icon"
    width="24"
    height="24"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.8"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <path :d="paths[name] || paths.overview" />
  </svg>
</template>
