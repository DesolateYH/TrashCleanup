<script setup lang="ts">
import { onMounted, onUnmounted } from "vue";
import { EventsOff, EventsOn } from "../wailsjs/runtime/runtime";
import type { ScanProgress } from "./stores/app";
import AppSidebar from "./components/AppSidebar.vue";
import { useAppStore } from "./stores/app";

const store = useAppStore();
let media: MediaQueryList | null = null;
const onMediaChange = () => store.applyTheme();

onMounted(async () => {
  EventsOn("scan:progress", (progress: ScanProgress) => {
    store.progress = progress;
  });
  await store.init();
  media = window.matchMedia("(prefers-color-scheme: dark)");
  media.addEventListener("change", onMediaChange);
});

onUnmounted(() => {
  EventsOff("scan:progress");
  media?.removeEventListener("change", onMediaChange);
});
</script>

<template>
  <div class="app-shell">
    <AppSidebar />
    <main class="app-main">
      <div v-if="store.warning" class="banner warning">{{ store.warning }}</div>
      <RouterView :key="$route.path" />
    </main>
  </div>
</template>
