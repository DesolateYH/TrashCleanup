<script setup lang="ts">
import { AlertTriangle } from "lucide-vue-next";

defineProps<{
  open: boolean;
  title: string;
  confirmText?: string;
  busy?: boolean;
}>();

const emit = defineEmits<{
  (event: "confirm"): void;
  (event: "cancel"): void;
}>();
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="modal-backdrop" @click.self="!busy && emit('cancel')">
      <div class="modal" role="dialog" aria-modal="true">
        <div class="modal-head">
          <AlertTriangle :size="20" />
          <h3>{{ title }}</h3>
        </div>
        <div class="modal-body">
          <slot />
        </div>
        <div class="modal-actions">
          <button class="btn ghost" :disabled="busy" @click="emit('cancel')">取消</button>
          <button class="btn danger" :disabled="busy" @click="emit('confirm')">
            {{ busy ? "处理中..." : (confirmText ?? "确认清理") }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
