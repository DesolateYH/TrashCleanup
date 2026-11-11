<script setup lang="ts">
import { computed } from "vue";
import { ShieldAlert } from "lucide-vue-next";
import type { maintenance } from "../../wailsjs/go/models";
import { formatBytes, formatCount } from "../lib/format";

const props = defineProps<{
  meta: maintenance.Meta;
  result: maintenance.ModuleResult | null;
  selected: Set<string>;
  isAdmin: boolean;
  busy: boolean;
  previewing: boolean;
  locked: boolean;
  scanning: boolean;
}>();

const emit = defineEmits<{
  (event: "toggle-item", id: string): void;
  (event: "toggle-all"): void;
  (event: "execute", action: string): void;
}>();

const items = computed<maintenance.Item[]>(() => props.result?.items ?? []);
const actions = computed(() => props.meta.actions ?? []);
const selectableItems = computed(() => items.value.filter(canSelect));
const selectedItems = computed(() => items.value.filter((item) => props.selected.has(item.id)));
const selectedBytes = computed(() =>
  selectedItems.value.reduce((total, item) => total + item.bytes, 0),
);
const allSelected = computed(
  () =>
    selectableItems.value.length > 0 &&
    selectableItems.value.every((item) => props.selected.has(item.id)),
);
const executeDisabled = computed(
  () =>
    !selectedItems.value.length ||
    props.busy ||
    props.previewing ||
    props.locked ||
    !props.result?.available ||
    (props.meta.requiresAdmin && !props.isAdmin),
);
const footerHint = computed(() => {
  if (!items.value.length || props.previewing) return "";
  if (props.result && !props.result.available) return "模块当前不可用。";
  if (props.meta.requiresAdmin && !props.isAdmin) return "此模块需要管理员权限，执行前请先提权。";
  if (!selectedItems.value.length) return "请勾选要处理的条目。";
  return "";
});
const unavailableLabel = computed(() => {
  const reason = props.result?.unavailableReason ?? "";
  const labels: Record<string, string> = {
    requires_admin: "需要管理员权限",
    unsupported: "当前系统不支持该模块",
  };
  return labels[reason] ?? (reason || "当前系统不支持该模块");
});

function canSelect(item: maintenance.Item) {
  return props.isAdmin || !item.requiresAdmin;
}

function riskLabel(risk: string) {
  if (risk === "high") return "高风险";
  if (risk === "medium") return "中风险";
  return "低风险";
}

function riskClass(risk: string) {
  return risk === "high" || risk === "medium" || risk === "low" ? `risk-${risk}` : "";
}

function stateLabel(state: string) {
  const labels: Record<string, string> = {
    enabled: "已启用",
    disabled: "已禁用",
    unknown: "状态未知",
    ready: "可处理",
  };
  return labels[state] ?? state;
}
</script>

<template>
  <article class="module-card">
    <div class="module-head">
      <div class="module-info">
        <div class="rule-title">
          <strong>{{ meta.name }}</strong>
          <span class="badge" :class="riskClass(meta.risk)">{{ riskLabel(meta.risk) }}</span>
          <span v-if="meta.requiresAdmin" class="badge admin">
            <ShieldAlert :size="12" /> 需管理员
          </span>
          <span v-if="meta.supportsBackup" class="badge">支持备份</span>
          <span v-if="meta.defaultScan" class="badge">快速扫描</span>
        </div>
        <p class="muted module-desc">{{ meta.description }}</p>
      </div>
      <div class="module-size">
        <template v-if="result">
          <strong>{{ formatBytes(result.bytes) }}</strong>
          <span class="muted"> · {{ formatCount(result.itemCount) }} 项</span>
        </template>
        <span v-else class="muted">{{ scanning ? "扫描中..." : "未扫描" }}</span>
      </div>
    </div>

    <div v-if="result && !result.available" class="banner warning">
      模块不可用：{{ unavailableLabel }}
    </div>
    <p v-for="(warning, index) in result?.warnings ?? []" :key="'warning-' + index" class="tiny muted">
      {{ warning }}
    </p>
    <div v-if="result?.errors?.length" class="banner danger">
      <p v-for="(error, index) in result.errors" :key="'error-' + index">{{ error }}</p>
    </div>

    <p v-if="result && result.available && !items.length" class="tiny muted">
      未发现需要处理的项目。
    </p>

    <div v-if="items.length" class="module-items">
      <div class="module-items-head">
        <label class="select-all">
          <input
            type="checkbox"
            :checked="allSelected"
            :disabled="!selectableItems.length"
            @change="emit('toggle-all')"
          />
          全选本模块
        </label>
        <span class="muted tiny">
          已选 {{ formatCount(selectedItems.length) }} 项 · {{ formatBytes(selectedBytes) }}
        </span>
      </div>
      <div v-for="item in items" :key="item.id" class="module-item">
        <input
          type="checkbox"
          :checked="selected.has(item.id)"
          :disabled="!canSelect(item)"
          :title="canSelect(item) ? item.name : '需要管理员权限'"
          :aria-label="item.name"
          @change="emit('toggle-item', item.id)"
        />
        <div class="module-item-main">
          <div class="rule-title">
            <span>{{ item.name }}</span>
            <span
              v-if="item.risk === 'high' || item.risk === 'medium'"
              class="badge"
              :class="riskClass(item.risk)"
            >
              {{ riskLabel(item.risk) }}
            </span>
            <span v-if="item.requiresAdmin" class="badge admin">
              <ShieldAlert :size="12" /> 需管理员
            </span>
            <span v-if="item.state && item.state !== 'ready'" class="badge">
              {{ stateLabel(item.state) }}
            </span>
          </div>
          <p
            v-if="item.path || item.detail"
            class="entry-path tiny muted"
            :title="item.path || item.detail"
          >
            {{ item.path || item.detail }}
          </p>
          <p v-if="item.path && item.detail" class="tiny muted">{{ item.detail }}</p>
        </div>
        <span class="rule-size">{{ formatBytes(item.bytes) }}</span>
      </div>
    </div>

    <div v-if="result?.available && items.length" class="module-actions">
      <span class="muted tiny">操作只作用于本模块已勾选的条目</span>
      <div class="module-action-buttons">
        <button
          v-for="action in actions"
          :key="action.name"
          class="btn small danger"
          :disabled="executeDisabled"
          @click="emit('execute', action.name)"
        >
          {{ previewing ? "正在生成预览..." : busy ? "正在执行..." : action.label }}
        </button>
      </div>
    </div>
    <p v-if="footerHint" class="hint">{{ footerHint }}</p>
  </article>
</template>

<style scoped>
.module-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 16px 18px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  box-shadow: var(--shadow);
}
.module-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}
.module-info {
  min-width: 0;
}
.module-desc {
  margin: 8px 0 0;
  font-size: 12px;
  line-height: 1.5;
}
.module-size {
  flex-shrink: 0;
  text-align: right;
  font-size: 13px;
  white-space: nowrap;
}
.module-size strong {
  display: block;
  color: var(--primary-strong);
}
.module-items {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: 320px;
  overflow: auto;
  padding-top: 8px;
  border-top: 1px solid var(--border);
}
.module-items-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-bottom: 6px;
}
.module-item {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr) auto;
  gap: 10px;
  align-items: center;
  padding: 7px 0;
  border-bottom: 1px solid var(--border);
}
.module-item:last-child {
  border-bottom: none;
}
.module-item input[type="checkbox"] {
  width: 17px;
  height: 17px;
  accent-color: var(--primary);
}
.module-item-main {
  min-width: 0;
}
.module-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
}
.module-action-buttons {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
</style>
