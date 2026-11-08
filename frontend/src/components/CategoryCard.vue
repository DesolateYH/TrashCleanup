<script setup lang="ts">
import { formatBytes, formatCount } from "../lib/format";

defineProps<{
  name: string;
  description: string;
  size?: number;
  files?: number;
  checked: boolean;
  scanned: boolean;
  disabled?: boolean;
  adminRequired?: boolean;
}>();

const emit = defineEmits<{
  (event: "toggle"): void;
  (event: "open"): void;
}>();
</script>

<template>
  <div class="category-card" :class="{ selected: checked }">
    <button class="card-main" @click="emit('open')">
      <div class="card-head">
        <span class="card-name">{{ name }}</span>
        <span v-if="scanned" class="card-size">{{ formatBytes(size ?? 0) }}</span>
        <span v-else class="card-size muted">未扫描</span>
      </div>
      <p class="card-desc">{{ description }}</p>
      <div class="card-foot">
        <span v-if="scanned" class="muted">{{ formatCount(files ?? 0) }} 个文件</span>
        <span v-else class="muted">等待扫描</span>
        <span v-if="adminRequired" class="badge admin">部分需管理员</span>
      </div>
    </button>
    <label class="card-check" @click.stop>
      <input
        type="checkbox"
        :checked="checked"
        :disabled="disabled"
        @change="emit('toggle')"
      />
    </label>
  </div>
</template>
