<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import { CheckCircle2, Loader2, ScanLine, ShieldAlert, Zap } from "lucide-vue-next";
import type { maintenance } from "../../wailsjs/go/models";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import MaintenanceModuleCard from "../components/MaintenanceModuleCard.vue";
import { useAppStore } from "../stores/app";
import { useMaintenanceStore } from "../stores/maintenance";
import { formatBytes, formatCount, formatDuration } from "../lib/format";

const store = useMaintenanceStore();
const appStore = useAppStore();

// The startup module has its own page with item-level acknowledgement for the
// irreversible delete action. Keep it out of the generic batch UI, whose
// module-level confirmation cannot truthfully promise a recoverable backup.
const hiddenModuleIds = new Set(["startup.items"]);

const groupOrder = ["system", "startup", "registry", "files"];
const groupLabels: Record<string, string> = {
  system: "系统",
  startup: "启动项",
  registry: "注册表",
  files: "文件整理",
};

const loading = ref(true);
const selection = ref<Record<string, Set<string>>>({});
const emptySelection = new Set<string>();
const showAllScanConfirm = ref(false);
const showConfirm = ref(false);
const previewing = ref(false);
const previewingModuleId = ref("");
const executing = ref(false);
const executingModuleId = ref("");
const activeMeta = ref<maintenance.Meta | null>(null);
const activeActionLabel = ref("");
const activeRequest = ref<maintenance.ExecuteRequest | null>(null);
const previewText = ref("");
const acknowledged = ref(false);
const confirmError = ref("");

// Every preview request gets a token so a late response from an older request
// can never overwrite or close a newer confirmation dialog.
let previewToken = 0;

const visibleModules = computed(() =>
  store.modules.filter((module) => !hiddenModuleIds.has(module.id)),
);
const groupedModules = computed(() => {
  const groups = groupOrder.map((id) => ({
    id,
    label: groupLabels[id] ?? id,
    modules: visibleModules.value.filter((module) => module.group === id),
  }));
  // Never hide a module because its group is newer than this page knows
  // about; show unknown groups in an explicit fallback bucket instead.
  const knownGroups = new Set(groupOrder);
  const otherModules = visibleModules.value.filter((module) => !knownGroups.has(module.group));
  if (otherModules.length) {
    groups.push({ id: "other", label: "其他", modules: otherModules });
  }
  return groups.filter((group) => group.modules.length > 0);
});
const busy = computed(() => store.scanning || previewing.value || executing.value);
const showProgress = computed(() => store.scanning || store.progress !== null || executing.value);
const canCancel = computed(() => {
  if (store.scanning) return true;
  if (!executing.value) return false;
  // DISM and similar commands cannot report exact progress; the spec asks us
  // not to offer cancellation for those.
  return !store.progress?.indeterminate;
});
const progressText = computed(() => {
  const progress = store.progress;
  if (!progress) {
    return executing.value ? "正在执行，请稍候..." : "正在准备扫描...";
  }
  const moduleName =
    store.modules.find((module) => module.id === progress.moduleId)?.name ?? progress.moduleId;
  const detail = progress.currentItem || progress.message;
  const fallback = progress.phase === "execute" ? "正在执行..." : "正在扫描...";
  return [moduleName, detail || fallback].filter(Boolean).join(" · ");
});
const requiresAcknowledgement = computed(() => {
  if (!activeMeta.value || !activeRequest.value) return false;
  if (activeMeta.value.risk === "high") return true;
  const result = store.results[activeMeta.value.id];
  const selectedIds = new Set(activeRequest.value.itemIds);
  return (result?.items ?? []).some(
    (item) => selectedIds.has(item.id) && item.risk === "high",
  );
});
const activeSelectedCount = computed(() => activeRequest.value?.itemIds.length ?? 0);
const reportModuleName = computed(() => {
  const report = store.lastReport;
  if (!report) return "";
  return store.modules.find((module) => module.id === report.moduleId)?.name ?? report.moduleId;
});
const reportActionLabel = computed(() => {
  const report = store.lastReport;
  if (!report) return "";
  const meta = store.modules.find((module) => module.id === report.moduleId);
  return (
    (meta?.actions ?? []).find((action) => action.name === report.action)?.label ?? report.action
  );
});

onMounted(async () => {
  await store.init();
  syncSelection();
  loading.value = false;
});

function canSelect(item: maintenance.Item) {
  return appStore.admin || !item.requiresAdmin;
}

function defaultSelection(result: maintenance.ModuleResult) {
  return new Set(
    (result.items ?? [])
      .filter(
        (item) => item.selectedByDefault && item.risk !== "high" && canSelect(item),
      )
      .map((item) => item.id),
  );
}

function syncSelection() {
  const next: Record<string, Set<string>> = {};
  for (const [moduleId, result] of Object.entries(store.results)) {
    next[moduleId] = defaultSelection(result);
  }
  selection.value = next;
}

function toggleItem(moduleId: string, itemId: string) {
  const current = selection.value[moduleId] ?? new Set<string>();
  const next = new Set(current);
  if (next.has(itemId)) next.delete(itemId);
  else next.add(itemId);
  selection.value = { ...selection.value, [moduleId]: next };
}

function toggleAll(moduleId: string) {
  const result = store.results[moduleId];
  if (!result) return;
  const selectable = result.items.filter(canSelect);
  const current = selection.value[moduleId] ?? new Set<string>();
  const next = new Set(current);
  const allSelected =
    selectable.length > 0 && selectable.every((item) => current.has(item.id));
  if (allSelected) {
    for (const item of selectable) next.delete(item.id);
  } else {
    for (const item of selectable) next.add(item.id);
  }
  selection.value = { ...selection.value, [moduleId]: next };
}

async function runScan(moduleIds: string[]) {
  if (store.scanning || previewing.value) return;
  selection.value = {};
  await store.scan(moduleIds);
  syncSelection();
}

function quickScan() {
  void runScan([]);
}

async function confirmAllScan() {
  showAllScanConfirm.value = false;
  await runScan(visibleModules.value.map((module) => module.id));
}

async function cancel() {
  await store.cancel();
}

async function elevate() {
  try {
    await appStore.elevate();
  } catch (error) {
    store.error = String(error);
  }
}

async function requestExecute(meta: maintenance.Meta, action: string) {
  if (previewing.value || executing.value) return;
  if (meta.requiresAdmin && !appStore.admin) {
    store.error = "此模块需要管理员权限，请先提权。";
    return;
  }
  const result = store.results[meta.id];
  if (!result) return;
  const selected = selection.value[meta.id] ?? new Set<string>();
  const itemIds = result.items
    .filter((item) => selected.has(item.id) && canSelect(item))
    .map((item) => item.id);
  if (!itemIds.length) return;

  const actionSpec = (meta.actions ?? []).find((candidate) => candidate.name === action);
  const request = {
    moduleId: meta.id,
    itemIds,
    action,
    options: {},
  } as maintenance.ExecuteRequest;
  const token = ++previewToken;

  previewing.value = true;
  previewingModuleId.value = meta.id;
  confirmError.value = "";
  acknowledged.value = false;
  try {
    const text = await store.preview(request);
    // A newer request (or a closed flow) supersedes this one.
    if (token !== previewToken) return;
    activeMeta.value = meta;
    activeActionLabel.value = actionSpec?.label ?? action;
    activeRequest.value = request;
    previewText.value = text;
    showConfirm.value = true;
  } catch {
    // Only the current request may clear the dialog; a late failure from an
    // older preview must not close a newer one.
    if (token !== previewToken) return;
    activeMeta.value = null;
    activeActionLabel.value = "";
    activeRequest.value = null;
    previewText.value = "";
    showConfirm.value = false;
  } finally {
    if (token === previewToken) {
      previewing.value = false;
      previewingModuleId.value = "";
    }
  }
}

function closeConfirm() {
  if (executing.value) return;
  showConfirm.value = false;
  activeMeta.value = null;
  activeRequest.value = null;
  previewText.value = "";
  confirmError.value = "";
  acknowledged.value = false;
}

async function confirmExecute() {
  if (!activeRequest.value || !activeMeta.value) return;
  if (requiresAcknowledgement.value && !acknowledged.value) {
    confirmError.value = "请先勾选确认项再执行。";
    return;
  }
  const request = activeRequest.value;
  const moduleId = activeMeta.value.id;
  confirmError.value = "";
  executing.value = true;
  executingModuleId.value = moduleId;
  try {
    await store.execute(request);
    const next = { ...selection.value };
    next[moduleId] = new Set();
    selection.value = next;
    showConfirm.value = false;
    activeMeta.value = null;
    activeRequest.value = null;
    previewText.value = "";
    acknowledged.value = false;
  } catch {
    confirmError.value = store.error || "执行失败，请重新扫描后再试。";
  } finally {
    executing.value = false;
    executingModuleId.value = "";
  }
}

function riskLabel(risk: string) {
  if (risk === "high") return "高风险";
  if (risk === "medium") return "中风险";
  return "低风险";
}

function skipReason(reason: string) {
  const labels: Record<string, string> = {
    requires_admin: "需要管理员权限",
    missing: "目标不存在",
    changed: "目标已变化",
    unsupported: "当前系统不支持",
  };
  return labels[reason] ?? reason;
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>系统维护</h1>
        <p class="muted">独立扫描系统、注册表与文件整理模块，执行前会显示后端预览</p>
      </div>
      <div class="head-actions">
        <button
          v-if="!busy"
          class="btn primary"
          :disabled="!visibleModules.length"
          @click="quickScan"
        >
          <Zap :size="16" /> 快速扫描
        </button>
        <button
          v-if="!busy"
          class="btn ghost"
          :disabled="!visibleModules.length"
          @click="showAllScanConfirm = true"
        >
          <ScanLine :size="16" /> 全部扫描
        </button>
        <button v-if="canCancel" class="btn ghost" @click="cancel">
          <Loader2 class="spin" :size="16" />
          {{ store.scanning ? "取消扫描" : "取消执行" }}
        </button>
      </div>
    </header>

    <div v-if="store.error" class="banner danger">{{ store.error }}</div>
    <div v-if="!appStore.admin" class="banner warning">
      当前以普通权限运行，需要管理员的模块无法执行。
      <button class="btn small ghost" @click="elevate">以管理员身份重启</button>
    </div>
    <div class="banner">
      <p>
        启动项请在
        <RouterLink to="/startup">「启动项」页面</RouterLink>
        管理；本页不显示启动项模块，避免通用批量操作误删启动项备份。
      </p>
    </div>
    <div v-if="store.lastScan?.canceled" class="banner warning">
      扫描已取消，结果可能不完整。
    </div>
    <div v-if="previewing" class="banner">
      <p><Loader2 class="spin" :size="14" /> 正在生成预览，请稍候...</p>
    </div>

    <div v-if="showProgress" class="banner">
      <p class="ellipsis">{{ progressText }}</p>
      <p v-if="store.progress && !store.progress.indeterminate" class="muted">
        已处理 {{ formatCount(store.progress.scannedItems) }} 项 ·
        {{ formatBytes(store.progress.scannedBytes) }}
      </p>
      <p v-else-if="store.progress?.indeterminate" class="muted">
        该操作无法显示精确进度，请勿关闭应用。
      </p>
    </div>

    <div v-if="store.lastScan && !store.scanning" class="toolbar">
      <span class="muted">
        已扫描 {{ store.lastScan.modules.length }} 个模块 · 共
        {{ formatBytes(store.lastScan.totalBytes) }} ·
        {{ formatCount(store.lastScan.totalItems) }} 项
      </span>
      <span v-if="store.lastScan.adminRequired && !appStore.admin" class="badge admin">
        <ShieldAlert :size="12" /> 部分项目需管理员
      </span>
    </div>

    <div v-if="loading" class="empty-state">正在加载维护模块...</div>
    <div v-else-if="!visibleModules.length" class="empty-state">当前版本没有可用的维护模块。</div>

    <div v-else class="maintenance-groups">
      <section v-for="group in groupedModules" :key="group.id">
        <h2 class="group-title">{{ group.label }}</h2>
        <div class="module-grid">
          <MaintenanceModuleCard
            v-for="meta in group.modules"
            :key="meta.id"
            :meta="meta"
            :result="store.results[meta.id] ?? null"
            :selected="selection[meta.id] ?? emptySelection"
            :is-admin="appStore.admin"
            :busy="executingModuleId === meta.id"
            :previewing="previewingModuleId === meta.id"
            :locked="busy"
            :scanning="store.scanning"
            @toggle-item="(itemId) => toggleItem(meta.id, itemId)"
            @toggle-all="toggleAll(meta.id)"
            @execute="(action) => requestExecute(meta, action)"
          />
        </div>
      </section>
    </div>

    <div v-if="store.lastReport" class="result-card report-card">
      <CheckCircle2 :size="20" />
      <div class="report-body">
        <strong>{{ reportModuleName }} · {{ reportActionLabel }}完成</strong>
        <p class="muted">
          处理 {{ formatCount(store.lastReport.affected) }} 项 · 释放
          {{ formatBytes(store.lastReport.freedBytes) }} · 跳过
          {{ formatCount(store.lastReport.skipped.length) }} 项 ·
          {{ formatDuration(store.lastReport.durationMs) }}
        </p>
        <p v-if="store.lastReport.canceled" class="muted">
          操作已取消，已完成的部分仍然生效。
        </p>
        <p v-if="store.lastReport.rebootRequired" class="banner warning">
          需要重启才能完成。
        </p>
        <p v-if="store.lastReport.backupId" class="muted">
          备份：{{ store.lastReport.backupId }}
          <template v-if="store.lastReport.restoreHint">
            · {{ store.lastReport.restoreHint }}
          </template>
        </p>
        <details v-if="store.lastReport.skipped?.length">
          <summary>查看跳过明细（{{ store.lastReport.skipped.length }}）</summary>
          <ul class="report-skipped">
            <li v-for="item in store.lastReport.skipped" :key="item.id">
              <span class="entry-path" :title="item.id">{{ item.id }}</span>
              <span class="muted">{{ skipReason(item.reason) }}</span>
            </li>
          </ul>
        </details>
        <p v-if="store.lastReport.errors?.length" class="tiny muted">
          {{ store.lastReport.errors.join("；") }}
        </p>
      </div>
    </div>

    <ConfirmDialog
      :open="showAllScanConfirm"
      title="全部扫描"
      confirm-text="开始全部扫描"
      @cancel="showAllScanConfirm = false"
      @confirm="confirmAllScan"
    >
      <p>全部扫描包含 Windows.old、系统还原点、组件存储等慢速模块，可能需要较长时间。</p>
      <p class="muted">扫描期间可以随时取消。</p>
    </ConfirmDialog>

    <ConfirmDialog
      :open="showConfirm"
      :title="'确认执行：' + (activeMeta?.name ?? '')"
      :confirm-text="activeActionLabel || '确认执行'"
      :busy="executing"
      @cancel="closeConfirm"
      @confirm="confirmExecute"
    >
      <div v-if="confirmError" class="banner danger">{{ confirmError }}</div>
      <div v-if="activeMeta" class="dialog-meta">
        <strong>{{ activeMeta.name }}</strong>
        <span class="badge" :class="'risk-' + activeMeta.risk">
          {{ riskLabel(activeMeta.risk) }}
        </span>
        <span v-if="activeMeta.requiresAdmin" class="badge admin">
          <ShieldAlert :size="12" /> 需管理员
        </span>
        <span v-if="activeMeta.supportsBackup" class="badge">支持备份</span>
      </div>
      <p class="muted">动作：{{ activeActionLabel }} · 已选 {{ activeSelectedCount }} 项</p>
      <div class="preview-box">
        <p class="tiny muted">后端预览（只读）</p>
        <pre class="preview-text">{{ previewText || "（后端未返回预览文本）" }}</pre>
      </div>
      <p v-if="activeMeta?.notice" class="banner warning">{{ activeMeta.notice }}</p>
      <p class="muted">
        风险：{{ riskLabel(activeMeta?.risk ?? "low") }} ·
        {{ activeMeta?.requiresAdmin ? "需要管理员权限" : "无需管理员权限" }}
      </p>
      <p v-if="activeMeta?.supportsBackup" class="muted">
        执行前会自动创建备份，可通过备份恢复。
      </p>
      <p v-else class="banner warning">此操作不提供自动备份，执行后可能无法恢复。</p>
      <p v-if="requiresAcknowledgement" class="banner danger">
        此操作风险较高，可能不可撤销或会改变系统设置。
      </p>
      <label v-if="requiresAcknowledgement" class="select-all">
        <input v-model="acknowledged" type="checkbox" />
        我已了解此操作的风险并确认继续
      </label>
    </ConfirmDialog>
  </section>
</template>

<style scoped>
.head-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.maintenance-groups {
  display: flex;
  flex-direction: column;
  gap: 24px;
}
.group-title {
  margin: 0 0 10px;
  font-size: 14px;
  letter-spacing: 0.04em;
  color: var(--muted);
}
.module-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(430px, 1fr));
  gap: 14px;
  align-items: start;
}
.dialog-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 8px;
}
.preview-box {
  max-height: 220px;
  overflow: auto;
  margin: 10px 0;
  padding: 10px 12px;
  background: var(--surface-2);
  border: 1px solid var(--border);
  border-radius: 10px;
}
.preview-box p {
  margin-bottom: 6px;
}
.preview-text {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
  font-family: Consolas, "Courier New", monospace;
  font-size: 12px;
  line-height: 1.6;
}
@media (max-width: 1100px) {
  .module-grid {
    grid-template-columns: 1fr;
  }
}
</style>
