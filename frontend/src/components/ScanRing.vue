<script setup lang="ts">
import { computed } from "vue";
import { formatBytes } from "../lib/format";

const props = withDefaults(defineProps<{ bytes: number; scanning?: boolean }>(), {
  scanning: false,
});

const circumference = 2 * Math.PI * 86;
const offset = computed(() => (props.scanning ? circumference * 0.72 : circumference * 0.06));
</script>

<template>
  <div class="scan-ring" :class="{ scanning }">
    <svg viewBox="0 0 200 200" role="img" aria-label="可清理空间">
      <defs>
        <linearGradient id="ring-gradient" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stop-color="var(--primary)" />
          <stop offset="100%" stop-color="#38bdf8" />
        </linearGradient>
      </defs>
      <circle class="ring-track" cx="100" cy="100" r="86" />
      <circle
        class="ring-value"
        cx="100"
        cy="100"
        r="86"
        :stroke-dasharray="circumference"
        :stroke-dashoffset="offset"
      />
    </svg>
    <div class="ring-center">
      <strong>{{ formatBytes(bytes) }}</strong>
      <span>{{ scanning ? "正在扫描" : "可清理" }}</span>
    </div>
  </div>
</template>
