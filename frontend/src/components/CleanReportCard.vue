<script setup lang="ts">
import { CheckCircle2 } from "lucide-vue-next";
import type { cleaner } from "../../wailsjs/go/models";
import { formatBytes, formatCount, formatDuration } from "../lib/format";

defineProps<{ report: cleaner.CleanReport; title?: string }>();
</script>

<template>
  <div class="result-card report-card">
    <CheckCircle2 :size="20" />
    <div class="report-body">
      <strong>{{ title ?? "已释放" }} {{ formatBytes(report.freedBytes) }}</strong>
      <p class="muted">
        删除 {{ formatCount(report.deletedFiles) }} 个文件，跳过
        {{ formatCount(report.skippedCount) }} 项 ·
        {{ formatDuration(report.durationMs) }}
      </p>
      <p v-if="report.canceled" class="muted">操作已取消，已完成的部分仍然生效。</p>
      <details v-if="report.skipped?.length">
        <summary>查看跳过明细（{{ report.skipped.length }} / {{ report.skippedCount }}）</summary>
        <ul class="report-skipped">
          <li v-for="item in report.skipped" :key="item.path + item.reason">
            <span class="entry-path" :title="item.path">{{ item.path }}</span>
            <span class="muted">{{ item.reason }}</span>
          </li>
        </ul>
      </details>
      <p v-if="report.errors?.length" class="tiny muted">{{ report.errors.join("；") }}</p>
    </div>
  </div>
</template>
