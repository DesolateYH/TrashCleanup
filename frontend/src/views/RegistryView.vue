<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { RouterLink } from "vue-router";
import {
  CheckCircle2,
  Loader2,
  ScanLine,
  ShieldAlert,
  Wrench,
} from "lucide-vue-next";
import type { maintenance } from "../../wailsjs/go/models";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { useMaintenanceStore } from "../stores/maintenance";
import { formatCount } from "../lib/format";

const MODULE_ID = "registry.residue";
const ACTION_CLEAN = "clean";

const kindOrder = ["uninstall", "appPath"];
const kindLabels: Record<string, string> = {
  uninstall: "失效卸载项",
  appPath: "失效 App Paths",
};

const reasonLabels: Record<string, string> = {
  uninstall_target_missing: "卸载程序不存在",
  msi_product_missing: "MSI 产品未安装",
  app_path_default_missing: "默认值指向的程序不存在",
  app_path_path_missing: "Path 指向的位置不存在",
};

const skipReasonLabels: Record<string, string> = {
  unknown_item: "条目已不存在",
  requires_admin: "需要管理员权限",
  backup_failed: "备份失败，未删除",
  item_not_found: "未找到目标",
  internal_error: "内部错误",
};

const store = useMaintenanceStore();
const appStore = useAppStore();

// The setting only controls the reminder shown in the confirmation dialog;
// creating a restore point stays a manual, explicit user action.
const restorePointPrompt = computed(
  () => appStore.config?.registryRestorePointPrompt !== false,
);

const loading = ref(true);
const scanned = ref(false);
const selected = ref<Set<string>>(new Set());
const previewing = ref(false);
const executing = ref(false);
const elevating = ref(false);
const showConfirm = ref(false);
const activeRequest = ref<maintenance.ExecuteRequest | null>(null);
const previewText = ref("");
const acknowledged = ref(false);
const confirmError = ref("");
const lastReport = ref<maintenance.Report | null>(null);
const elevateError = ref("");

// Every preview request gets a token so a late response can never open a stale
// confirmation dialog for a different selection.
let previewToken = 0;

const result = computed<maintenance.ModuleResult | null>(
  () => store.results[MODULE_ID] ?? null,
);
const items = computed(() => result.value?.items ?? []);
const busy = computed(() => store.scanning || previewing.value || executing.value);

const groups = computed(() => {
  const buckets = new Map<string, maintenance.Item[]>();
  for (const item of items.value) {
    const kind = item.meta?.kind ?? "";
    const bucket = buckets.get(kind);
    if (bucket) bucket.push(item);
    else buckets.set(kind, [item]);
  }
  const known = new Set(kindOrder);
  const otherKinds = Array.from(buckets.keys())
    .filter((kind) => !known.has(kind))
    .sort();
  return [...kindOrder, ...otherKinds]
    .filter((kind) => (buckets.get(kind)?.length ?? 0) > 0)
    .map((kind) => ({
      kind,
      label: kindLabels[kind] ?? "其他注册表残留",
      items: buckets.get(kind) ?? [],
    }));
});

const selectedItems = computed(() =>
  items.value.filter((item) => selected.value.has(item.id)),
);
const selectedCount = computed(() => selectedItems.value.length);
const adminRequiredCount = computed(
  () => items.value.filter((item) => item.requiresAdmin).length,
);

const progressText = computed(() => {
  const progress = store.progress;
  if (!progress) return "正在扫描注册表残留...";
  const detail = progress.currentItem || progress.message;
  return detail ? `正在扫描：${detail}` : "正在扫描注册表残留...";
});

const unavailableLabel = computed(() => {
  const reason = result.value?.unavailableReason ?? "";
  const labels: Record<string, string> = {
    requires_admin: "需要管理员权限",
    unsupported: "当前系统不支持注册表残留扫描",
  };
  return labels[reason] ?? (reason || "当前系统不支持注册表残留扫描");
});

// Backups are listed oldest first. Every maintenance module shares the same
// local backup root, so the newest backup shows the real location even before
// this page has created its own first backup.
const latestBackup = computed(() => {
  const backups = store.backups;
  return backups.length ? backups[backups.length - 1] : null;
});
const backupLocation = computed(() => {
  const dir = latestBackup.value?.dir ?? "";
  if (!dir) return "本地备份目录（首次修复时创建）";
  return dir.replace(/[\\/][^\\/]+$/, "");
});
const selectedKindSummary = computed(() => {
  const counts = new Map<string, number>();
  for (const item of selectedItems.value) {
    const kind = item.meta?.kind ?? "";
    counts.set(kind, (counts.get(kind) ?? 0) + 1);
  }
  const parts = [...kindOrder, ...Array.from(counts.keys()).filter((kind) => !kindOrder.includes(kind))]
    .filter((kind) => (counts.get(kind) ?? 0) > 0)
    .map((kind) => `${kindLabels[kind] ?? "其他残留"} ${formatCount(counts.get(kind) ?? 0)} 项`);
  return parts.join(" · ");
});

onMounted(async () => {
  // The module registry and the backup list are both needed by this page. The
  // registry result survives navigation because it lives in the shared store.
  await store.init();
  await store.refreshBackups();
  scanned.value = Boolean(store.results[MODULE_ID]);
  loading.value = false;
});

function canSelect(item: maintenance.Item) {
  return appStore.admin || !item.requiresAdmin;
}

function displayPath(item: maintenance.Item) {
  return item.meta?.displayPath || item.path || "—";
}

function reasonLabel(item: maintenance.Item) {
  const reason = item.meta?.reason ?? "";
  return reasonLabels[reason] ?? (item.detail || "原因未知");
}

function reasonDetail(item: maintenance.Item) {
  const label = reasonLabel(item);
  return item.detail && item.detail !== label ? item.detail : "";
}

function scopeLabel(item: maintenance.Item) {
  return item.meta?.scope ?? (item.requiresAdmin ? "系统" : "用户");
}

function riskLabel(risk: string) {
  if (risk === "high") return "高风险";
  if (risk === "medium") return "中风险";
  return "低风险";
}

function riskClass(risk: string) {
  return risk === "high" || risk === "medium" || risk === "low" ? `risk-${risk}` : "";
}

function skipReason(reason: string) {
  return skipReasonLabels[reason] ?? reason;
}

function groupSelectable(group: { items: maintenance.Item[] }) {
  return group.items.filter(canSelect);
}

function groupAllSelected(group: { items: maintenance.Item[] }) {
  const selectable = groupSelectable(group);
  return selectable.length > 0 && selectable.every((item) => selected.value.has(item.id));
}

function groupSelectedCount(group: { items: maintenance.Item[] }) {
  return group.items.filter((item) => selected.value.has(item.id)).length;
}

function toggleItem(item: maintenance.Item) {
  if (!canSelect(item) || busy.value) return;
  const next = new Set(selected.value);
  if (next.has(item.id)) next.delete(item.id);
  else next.add(item.id);
  selected.value = next;
}

function toggleGroup(group: { items: maintenance.Item[] }) {
  if (busy.value) return;
  const selectable = groupSelectable(group);
  if (!selectable.length) return;
  const next = new Set(selected.value);
  const allSelected = selectable.every((item) => next.has(item.id));
  for (const item of selectable) {
    if (allSelected) next.delete(item.id);
    else next.add(item.id);
  }
  selected.value = next;
}

async function runScan(clearReport = true) {
  if (store.scanning || previewing.value || executing.value) return;
  if (clearReport) lastReport.value = null;
  selected.value = new Set();
  await store.scanRegistry();
  scanned.value = store.lastScan !== null;
}

function scan() {
  void runScan(true);
}

async function cancelScan() {
  await store.cancel();
}

async function elevate() {
  if (elevating.value) return;
  elevating.value = true;
  elevateError.value = "";
  try {
    await appStore.elevate();
  } catch (error) {
    elevateError.value = String(error);
  } finally {
    elevating.value = false;
  }
}

async function requestClean() {
  if (busy.value) return;
  const itemIds = selectedItems.value.filter(canSelect).map((item) => item.id);
  if (!itemIds.length) return;

  const request = {
    moduleId: MODULE_ID,
    itemIds,
    action: ACTION_CLEAN,
    options: {},
  } as maintenance.ExecuteRequest;
  const token = ++previewToken;

  previewing.value = true;
  confirmError.value = "";
  acknowledged.value = false;
  lastReport.value = null;
  try {
    // Refresh the backup list together with the preview so the dialog can show
    // the real local backup root and the current number of stored backups.
    const [text] = await Promise.all([store.preview(request), store.refreshBackups()]);
    if (token !== previewToken) return;
    activeRequest.value = request;
    previewText.value = text;
    showConfirm.value = true;
  } catch {
    if (token !== previewToken) return;
    activeRequest.value = null;
    previewText.value = "";
    showConfirm.value = false;
  } finally {
    if (token === previewToken) previewing.value = false;
  }
}

function closeConfirm() {
  if (executing.value) return;
  showConfirm.value = false;
  activeRequest.value = null;
  previewText.value = "";
  acknowledged.value = false;
  confirmError.value = "";
}

async function confirmExecute() {
  const request = activeRequest.value;
  if (!request) return;
  if (!acknowledged.value) {
    confirmError.value = "请先勾选确认项再继续。";
    return;
  }

  executing.value = true;
  confirmError.value = "";
  let succeeded = false;
  try {
    const report = await store.execute(request);
    lastReport.value = report;
    showConfirm.value = false;
    activeRequest.value = null;
    previewText.value = "";
    acknowledged.value = false;
    succeeded = true;
  } catch {
    confirmError.value = store.error || "修复失败，请重新扫描后再试。";
  } finally {
    executing.value = false;
  }
  if (succeeded) {
    // Re-scan after execution so the list reflects the registry's real state.
    selected.value = new Set();
    await runScan(false);
    void store.refreshBackups();
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>注册表残留</h1>
        <p class="muted">
          查找失效的卸载项和 App Paths 项，修复前会先写入可恢复的 JSON 备份
        </p>
      </div>
      <div class="head-actions">
        <button
          v-if="!store.scanning"
          class="btn primary"
          :disabled="loading || previewing || executing"
          @click="scan"
        >
          <ScanLine :size="16" /> {{ scanned ? "重新扫描" : "扫描注册表残留" }}
        </button>
        <button v-else class="btn ghost" @click="cancelScan">
          <Loader2 class="spin" :size="16" /> 取消扫描
        </button>
      </div>
    </header>

    <div class="banner">
      <p>只处理高置信度残留：卸载程序已不存在，或 App Paths 指向的程序/位置已不存在。</p>
      <p class="tiny muted">
        每个条目都会在删除前单独写入并校验 JSON 备份；备份失败的条目会跳过且不会修改注册表。
      </p>
    </div>

    <div v-if="!appStore.admin" class="banner warning">
      <p>
        当前以普通权限运行。HKLM 下的卸载项和 App Paths 需要管理员权限；相关条目仍会显示，但提权后才能修复。
      </p>
      <button class="btn small ghost" :disabled="elevating" @click="elevate">
        <ShieldAlert :size="13" />
        {{ elevating ? "正在重启..." : "以管理员身份重启" }}
      </button>
      <p v-if="elevateError" class="tiny">{{ elevateError }}</p>
    </div>

    <div v-if="store.error" class="banner danger">{{ store.error }}</div>
    <div v-if="store.lastScan?.canceled" class="banner warning">
      扫描已取消，结果可能不完整。
    </div>
    <div v-if="previewing" class="banner">
      <p><Loader2 class="spin" :size="14" /> 正在生成预览，请稍候...</p>
    </div>
    <div v-if="store.scanning" class="banner">
      <p class="ellipsis">{{ progressText }}</p>
      <p v-if="store.progress" class="muted">
        已检查 {{ formatCount(store.progress.scannedItems) }} 项注册表条目
      </p>
    </div>

    <div v-if="result && result.available === false" class="banner warning">
      注册表残留模块不可用：{{ unavailableLabel }}
    </div>
    <div v-if="result?.errors?.length" class="banner danger">
      <p v-for="(error, index) in result.errors" :key="'error-' + index">{{ error }}</p>
    </div>
    <div v-if="result?.warnings?.length" class="banner">
      <p
        v-for="(warning, index) in result.warnings"
        :key="'warning-' + index"
        class="tiny muted"
      >
        {{ warning }}
      </p>
    </div>

    <div v-if="scanned && !store.scanning" class="toolbar">
      <span class="muted">
        共 {{ formatCount(items.length) }} 项 · 已选 {{ formatCount(selectedCount) }} 项
        <template v-if="selectedKindSummary"> · {{ selectedKindSummary }}</template>
      </span>
      <span v-if="!appStore.admin && adminRequiredCount" class="badge admin">
        <ShieldAlert :size="12" /> {{ formatCount(adminRequiredCount) }} 项需管理员
      </span>
    </div>

    <div v-if="loading" class="empty-state">正在加载注册表残留模块...</div>
    <div v-else-if="store.error && !scanned && !store.scanning" class="empty-state">
      扫描失败，请查看上方错误信息后重试。
    </div>
    <div v-else-if="!scanned && !store.scanning" class="empty-state">
      <p>尚未扫描注册表残留。</p>
      <p class="tiny muted">
        点击“扫描注册表残留”检查失效的卸载项和 App Paths；扫描不会修改任何内容。
      </p>
    </div>
    <div v-else-if="store.scanning && !items.length" class="empty-state">
      正在扫描注册表残留...
    </div>
    <div
      v-else-if="scanned && result && result.available === false"
      class="empty-state"
    >
      注册表残留模块当前不可用。
    </div>
    <div v-else-if="scanned && !items.length" class="empty-state">
      <p>未发现高置信度残留</p>
      <p class="tiny muted">
        当前没有可安全识别的失效卸载项或 App Paths。
      </p>
    </div>

    <div v-if="!loading && !store.scanning" class="registry-groups">
      <section v-for="group in groups" :key="group.kind" class="group-card">
        <div class="group-head">
          <label class="select-all">
            <input
              type="checkbox"
              :checked="groupAllSelected(group)"
              :disabled="busy || !groupSelectable(group).length"
              @change="toggleGroup(group)"
            />
            <span class="group-title">{{ group.label }}</span>
          </label>
          <span class="muted tiny">
            共 {{ formatCount(group.items.length) }} 项 · 已选
            {{ formatCount(groupSelectedCount(group)) }} 项
          </span>
        </div>

        <div class="table-wrap">
          <table class="data-table registry-table">
            <thead>
              <tr>
                <th class="check-col" aria-label="选择"></th>
                <th>名称</th>
                <th>注册表路径</th>
                <th>原因</th>
                <th>风险</th>
                <th>权限</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="item in group.items"
                :key="item.id"
                :class="{ 'row-locked': !canSelect(item) }"
              >
                <td class="check-col">
                  <input
                    type="checkbox"
                    :checked="selected.has(item.id)"
                    :disabled="busy || !canSelect(item)"
                    :title="canSelect(item) ? item.name : '需要管理员权限，请先提权'"
                    :aria-label="item.name"
                    @change="toggleItem(item)"
                  />
                </td>
                <td>
                  <span class="name-text" :title="item.name">{{ item.name }}</span>
                </td>
                <td>
                  <span class="path-cell clip" :title="displayPath(item)">
                    {{ displayPath(item) }}
                  </span>
                </td>
                <td>
                  <div class="cell-stack">
                    <span>{{ reasonLabel(item) }}</span>
                    <span
                      v-if="reasonDetail(item)"
                      class="tiny muted clip"
                      :title="reasonDetail(item)"
                    >
                      {{ reasonDetail(item) }}
                    </span>
                  </div>
                </td>
                <td>
                  <span class="badge" :class="riskClass(item.risk)">
                    {{ riskLabel(item.risk) }}
                  </span>
                </td>
                <td>
                  <div class="cell-stack">
                    <span class="badge">{{ scopeLabel(item) }}</span>
                    <span v-if="item.requiresAdmin" class="badge admin">
                      <ShieldAlert :size="12" /> 需管理员
                    </span>
                    <button
                      v-if="item.requiresAdmin && !appStore.admin"
                      class="btn small ghost"
                      :disabled="elevating"
                      title="以管理员身份重启"
                      @click="elevate"
                    >
                      <ShieldAlert :size="13" /> 提权
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>

    <div v-if="lastReport" class="result-card report-card">
      <CheckCircle2 :size="20" />
      <div class="report-body">
        <strong>注册表残留修复完成</strong>
        <p class="muted">
          处理 {{ formatCount(lastReport.affected) }} 项 · 跳过
          {{ formatCount(lastReport.skipped.length) }} 项
        </p>
        <p v-if="lastReport.canceled" class="muted">
          操作已取消，已完成的部分仍然生效。
        </p>
        <p v-if="lastReport.rebootRequired" class="banner warning">
          需要重启才能完成。
        </p>
        <p v-if="lastReport.backupId" class="muted">
          备份：{{ lastReport.backupId }}
          <template v-if="lastReport.restoreHint"> · {{ lastReport.restoreHint }}</template>
        </p>
        <p class="muted">
          可在 <RouterLink to="/settings">设置 → 备份与恢复</RouterLink>
          中查看备份并恢复。
        </p>
        <details v-if="lastReport.skipped?.length">
          <summary>查看跳过明细（{{ lastReport.skipped.length }}）</summary>
          <ul class="report-skipped">
            <li v-for="item in lastReport.skipped" :key="item.id">
              <span class="entry-path" :title="item.id">{{ item.id }}</span>
              <span class="muted">{{ skipReason(item.reason) }}</span>
            </li>
          </ul>
        </details>
        <p v-if="lastReport.errors?.length" class="tiny muted">
          {{ lastReport.errors.join("；") }}
        </p>
      </div>
    </div>

    <div v-if="scanned && items.length && !store.scanning" class="action-bar">
      <div>
        <strong>已选 {{ formatCount(selectedCount) }} 项</strong>
        <p class="tiny muted">
          默认不勾选任何条目；全选后仍需在确认框中确认高风险操作。
        </p>
      </div>
      <button
        class="btn primary"
        :disabled="!selectedCount || busy"
        @click="requestClean"
      >
        <Loader2 v-if="previewing" class="spin" :size="16" />
        <Wrench v-else :size="16" />
        {{ previewing ? "正在生成预览..." : "备份并修复" }}
      </button>
    </div>

    <ConfirmDialog
      :open="showConfirm"
      title="确认备份并修复注册表残留"
      confirm-text="备份并修复"
      :busy="executing"
      @cancel="closeConfirm"
      @confirm="confirmExecute"
    >
      <div v-if="confirmError" class="banner danger">{{ confirmError }}</div>
      <p class="muted">
        已选 {{ formatCount(selectedCount) }} 项
        <template v-if="selectedKindSummary"> · {{ selectedKindSummary }}</template>
      </p>
      <div class="preview-box">
        <p class="tiny muted">后端预览（只读）</p>
        <pre class="preview-text">{{ previewText || "（后端未返回预览文本）" }}</pre>
      </div>
      <div class="backup-info">
        <p><strong>备份位置：</strong>{{ backupLocation }}</p>
        <p class="tiny muted">
          每一项都会在删除前写入并校验 JSON 备份；备份失败的条目会跳过且不会修改。
        </p>
        <p>
          <strong>恢复入口：</strong>
          <RouterLink to="/settings" @click="closeConfirm">设置 → 备份与恢复</RouterLink>
        </p>
      </div>
      <p v-if="restorePointPrompt" class="banner warning">
        建议先手动创建系统还原点（开始菜单搜索“创建还原点”，或运行 rstrui），再执行注册表修复。应用不会自动创建还原点。
      </p>
      <p class="banner danger">
        删除注册表项属于高风险操作，可能影响已安装软件或系统组件，且错误删除可能无法撤销。
      </p>
      <label class="select-all">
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
.registry-groups {
  display: flex;
  flex-direction: column;
  gap: 18px;
}
.group-card {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  box-shadow: var(--shadow);
  overflow: hidden;
}
.group-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 12px 16px;
  background: var(--surface-2);
  border-bottom: 1px solid var(--border);
}
.group-title {
  font-weight: 600;
  color: var(--text);
}
.table-wrap {
  overflow-x: auto;
}
.registry-table {
  border: none;
  border-radius: 0;
  min-width: 860px;
  table-layout: fixed;
}
.registry-table th:nth-child(1) {
  width: 34px;
}
.registry-table th:nth-child(2) {
  width: 17%;
}
.registry-table th:nth-child(3) {
  width: 30%;
}
.registry-table th:nth-child(4) {
  width: 25%;
}
.registry-table th:nth-child(5) {
  width: 8%;
}
.registry-table th:nth-child(6) {
  width: 12%;
}
.cell-stack {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
  min-width: 0;
}
.name-text {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}
.clip {
  display: block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.path-cell {
  max-width: 100%;
  font-family: Consolas, "Courier New", monospace;
  font-size: 12px;
}
.row-locked .name-text {
  color: var(--muted);
}
.action-bar p {
  margin: 3px 0 0;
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
.backup-info {
  margin: 10px 0;
  padding: 10px 12px;
  background: var(--surface-2);
  border: 1px solid var(--border);
  border-radius: 10px;
}
.backup-info p {
  margin: 0 0 4px;
  word-break: break-all;
}
.backup-info p:last-child {
  margin-bottom: 0;
}
.action-bar .btn:disabled {
  transform: none;
}
</style>
