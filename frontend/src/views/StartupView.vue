<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import {
  CheckCircle2,
  ChevronDown,
  Loader2,
  MoreHorizontal,
  Power,
  ScanLine,
  ShieldAlert,
  Trash2,
} from "lucide-vue-next";
import type { maintenance } from "../../wailsjs/go/models";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { useMaintenanceStore } from "../stores/maintenance";
import { formatCount } from "../lib/format";

const MODULE_ID = "startup.items";

type FilterId = "all" | "user" | "system" | "startupFolder" | "task";
type StartupAction = "disable" | "enable" | "delete";

const filters: { id: FilterId; label: string }[] = [
  { id: "all", label: "全部" },
  { id: "user", label: "用户" },
  { id: "system", label: "系统" },
  { id: "startupFolder", label: "启动文件夹" },
  { id: "task", label: "计划任务" },
];

const sourceLabels: Record<string, string> = {
  run: "注册表 Run",
  runonce: "注册表 RunOnce",
  startupFolder: "启动文件夹",
  task: "计划任务",
};

const skipReasonLabels: Record<string, string> = {
  requires_admin: "需要管理员权限",
  unknown_item: "条目已不存在",
  not_active: "条目当前不是活动状态",
  backup_unavailable: "没有可用的备份",
  item_not_found: "未找到目标",
  internal_error: "内部错误",
};

const store = useMaintenanceStore();
const appStore = useAppStore();

const loading = ref(true);
const filter = ref<FilterId>("all");
const includeMicrosoftTasks = computed({
  get: () => store.startupIncludeMicrosoftTasks,
  set: (value: boolean) => {
    store.startupIncludeMicrosoftTasks = value;
  },
});
const scanned = ref(false);
const openMenuId = ref("");
const previewing = ref(false);
const executing = ref(false);
const elevating = ref(false);
const showConfirm = ref(false);
const activeItem = ref<maintenance.Item | null>(null);
const activeAction = ref<StartupAction | "">("");
const previewText = ref("");
const acknowledged = ref(false);
const confirmError = ref("");
const resultMessage = ref("");
const resultIsError = ref(false);

// Every preview request gets a token so a late response can never open a stale
// confirmation dialog for a different row.
let previewToken = 0;

const result = computed<maintenance.ModuleResult | null>(
  () => store.results[MODULE_ID] ?? null,
);
const items = computed(() => result.value?.items ?? []);
// Show the backend's error text for this page's own report; lastReport is
// shared with the maintenance page, so ignore reports from other modules.
const reportErrors = computed(() => {
  const report = store.lastReport;
  if (!report || report.moduleId !== MODULE_ID) return [];
  return report.errors ?? [];
});
const filteredItems = computed(() => items.value.filter((item) => matchesFilter(item, filter.value)));
const busy = computed(() => store.scanning || previewing.value || executing.value);
const progressText = computed(() => {
  const progress = store.progress;
  if (!progress) return "正在扫描启动项...";
  return `正在扫描：${progress.currentItem || progress.message || "启动项"}`;
});
const requiresAcknowledgement = computed(() => activeAction.value === "delete");
const activeActionLabel = computed(() => labelForAction(activeAction.value));
const confirmTitle = computed(() => {
  if (!activeItem.value) return "确认操作";
  return `${activeActionLabel.value}启动项：${activeItem.value.name}`;
});
const confirmButtonText = computed(() => activeActionLabel.value || "确认");
const unavailableLabel = computed(() => {
  const reason = result.value?.unavailableReason ?? "";
  const labels: Record<string, string> = {
    requires_admin: "需要管理员权限",
    unsupported: "当前系统不支持启动项管理",
  };
  return labels[reason] ?? (reason || "当前系统不支持启动项管理");
});

onMounted(async () => {
  document.addEventListener("click", closeMenu);
  await store.init();
  scanned.value = Boolean(store.results[MODULE_ID]);
  loading.value = false;
});

onUnmounted(() => {
  document.removeEventListener("click", closeMenu);
});

function matchesFilter(item: maintenance.Item, id: FilterId) {
  switch (id) {
    case "user":
      return scopeOf(item) === "用户";
    case "system":
      return scopeOf(item) === "系统";
    case "startupFolder":
      return sourceOf(item) === "startupFolder";
    case "task":
      return sourceOf(item) === "task";
    default:
      return true;
  }
}

function filterCount(id: FilterId) {
  return items.value.filter((item) => matchesFilter(item, id)).length;
}

function sourceOf(item: maintenance.Item) {
  return item.meta?.source ?? "";
}

function scopeOf(item: maintenance.Item) {
  const scope = item.meta?.scope;
  if (scope === "用户" || scope === "系统") return scope;
  return item.requiresAdmin ? "系统" : "用户";
}

function sourceLabel(item: maintenance.Item) {
  return sourceLabels[sourceOf(item)] ?? "未知";
}

function itemCommand(item: maintenance.Item) {
  return item.meta?.command || item.path || item.detail || "—";
}

function stateLabel(state: string) {
  if (state === "enabled") return "已启用";
  if (state === "disabled") return "已禁用";
  return "状态未知";
}

function stateClass(state: string) {
  if (state === "enabled") return "state-on";
  if (state === "disabled") return "state-off";
  return "state-unknown";
}

function backupNote(item: maintenance.Item) {
  if (item.state !== "disabled" || !item.meta?.backupId) return "";
  if (item.meta?.wasEnabled === "false") return "由 TrashCleanup 记录（原本已禁用）";
  return "由 TrashCleanup 禁用";
}

function presenceOf(item: maintenance.Item) {
  if (item.state === "unknown") return "未知";
  if (sourceOf(item) === "task") return "存在";
  if (item.state === "enabled") return "存在";
  // A row backed up by TrashCleanup means the Run value or shortcut was
  // removed from Windows; a disabled StartupApproved entry still exists.
  return item.meta?.backupId ? "不存在" : "存在";
}

function presenceTitle(item: maintenance.Item) {
  if (item.state === "unknown") return "状态未知，无法判断该条目是否仍存在";
  if (sourceOf(item) === "task") return "计划任务仍存在于系统中，禁用只会改变任务状态";
  if (item.state === "disabled" && item.meta?.backupId) {
    return "由 TrashCleanup 禁用后，原始 Run 值或快捷方式已从系统中移除";
  }
  return "启动项当前仍存在于系统中";
}

function presenceClass(item: maintenance.Item) {
  const presence = presenceOf(item);
  if (presence === "不存在") return "presence-missing";
  if (presence === "未知") return "presence-unknown";
  return "";
}

function switchAction(item: maintenance.Item): StartupAction | "" {
  if (item.state === "enabled") return "disable";
  if (
    item.state === "disabled" &&
    item.meta?.backupId &&
    item.meta?.wasEnabled !== "false"
  ) {
    return "enable";
  }
  return "";
}

function actionLabel(item: maintenance.Item) {
  const action = switchAction(item);
  if (action === "disable") return "禁用";
  if (action === "enable") return "启用";
  return "无法操作";
}

function actionBlockedReason(item: maintenance.Item) {
  if (item.state === "unknown") return "状态未知，无法操作";
  if (item.state === "disabled" && item.meta?.wasEnabled === "false") {
    return "该任务原本已禁用，无需启用";
  }
  if (item.state === "disabled" && !item.meta?.backupId) {
    return "系统已禁用，没有 TrashCleanup 备份，无法在本页启用";
  }
  if (item.requiresAdmin && !appStore.admin) return "需要管理员权限";
  if (busy.value) return "正在处理，请稍候";
  return "";
}

function actionDisabled(item: maintenance.Item) {
  return Boolean(actionBlockedReason(item));
}

function actionTitle(item: maintenance.Item) {
  const reason = actionBlockedReason(item);
  if (reason) return reason;
  return switchAction(item) === "enable" ? "重新启用此启动项" : "禁用此启动项";
}

function deleteBlockedReason(item: maintenance.Item) {
  if (item.requiresAdmin && !appStore.admin) return "需要管理员权限，请先提权。";
  if (item.state === "unknown" && !item.meta?.backupId) {
    return "状态未知，无法安全删除。";
  }
  if (busy.value) return "正在处理，请稍候。";
  return "";
}

function deleteDisabled(item: maintenance.Item) {
  return Boolean(deleteBlockedReason(item));
}

function labelForAction(action: StartupAction | "") {
  if (action === "disable") return "禁用";
  if (action === "enable") return "启用";
  if (action === "delete") return "永久删除";
  return "";
}

function skipReason(reason: string) {
  return skipReasonLabels[reason] ?? reason;
}

function toggleMenu(id: string) {
  openMenuId.value = openMenuId.value === id ? "" : id;
}

function closeMenu() {
  openMenuId.value = "";
}

async function runScan(clearMessage = true) {
  if (store.scanning || previewing.value || executing.value) return;
  closeMenu();
  if (clearMessage) {
    resultMessage.value = "";
    resultIsError.value = false;
  }
  await store.scanStartup(includeMicrosoftTasks.value);
  scanned.value = store.lastScan !== null;
}

function scan() {
  void runScan(true);
}

async function cancelScan() {
  await store.cancel();
}

function onIncludeChange(event: Event) {
  const checked = (event.target as HTMLInputElement).checked;
  includeMicrosoftTasks.value = checked;
  // The backend filters Microsoft tasks while scanning, so a change only takes
  // effect after another scan. Rescan automatically once results are visible.
  if (scanned.value) void runScan(true);
}

async function requestToggle(item: maintenance.Item) {
  closeMenu();
  if (actionDisabled(item)) return;
  const action = switchAction(item);
  if (!action) return;
  await requestAction(item, action);
}

async function requestDelete(item: maintenance.Item) {
  closeMenu();
  if (deleteDisabled(item)) return;
  await requestAction(item, "delete");
}

async function requestAction(item: maintenance.Item, action: StartupAction) {
  if (busy.value) return;
  const token = ++previewToken;
  previewing.value = true;
  confirmError.value = "";
  acknowledged.value = false;
  resultMessage.value = "";
  resultIsError.value = false;
  try {
    const text = await store.preview({
      moduleId: MODULE_ID,
      itemIds: [item.id],
      action,
      options: {},
    } as maintenance.ExecuteRequest);
    if (token !== previewToken) return;
    activeItem.value = item;
    activeAction.value = action;
    previewText.value = text;
    showConfirm.value = true;
  } catch {
    if (token !== previewToken) return;
    activeItem.value = null;
    activeAction.value = "";
    previewText.value = "";
    showConfirm.value = false;
  } finally {
    if (token === previewToken) previewing.value = false;
  }
}

function closeConfirm() {
  if (executing.value) return;
  showConfirm.value = false;
  activeItem.value = null;
  activeAction.value = "";
  previewText.value = "";
  acknowledged.value = false;
  confirmError.value = "";
}

async function confirmExecute() {
  const item = activeItem.value;
  const action = activeAction.value;
  if (!item || !action) return;
  if (requiresAcknowledgement.value && !acknowledged.value) {
    confirmError.value = "请先勾选确认项再继续。";
    return;
  }
  const label = labelForAction(action);
  executing.value = true;
  confirmError.value = "";
  let succeeded = false;
  try {
    const report = await store.execute({
      moduleId: MODULE_ID,
      itemIds: [item.id],
      action,
      options: {},
    } as maintenance.ExecuteRequest);
    showConfirm.value = false;
    activeItem.value = null;
    activeAction.value = "";
    previewText.value = "";
    acknowledged.value = false;
    if (report.affected > 0) {
      resultMessage.value = `已${label}“${item.name}”。`;
      resultIsError.value = false;
    } else if ((report.errors ?? []).length) {
      // A failed action must not look like a no-op; the error banner below
      // also renders the backend's error text.
      resultMessage.value = `“${item.name}”${label}失败。`;
      resultIsError.value = true;
    } else {
      const skipped = report.skipped?.[0];
      const reason = skipped ? `（${skipReason(skipped.reason)}）` : "";
      resultMessage.value = `“${item.name}”未发生变化${reason}。`;
      resultIsError.value = false;
    }
    succeeded = true;
  } catch {
    confirmError.value = store.error || "操作失败，请重新扫描后再试。";
  } finally {
    executing.value = false;
  }
  if (succeeded) await runScan(false);
}

async function elevate() {
  if (elevating.value) return;
  elevating.value = true;
  try {
    await appStore.elevate();
  } catch (error) {
    store.error = String(error);
  } finally {
    elevating.value = false;
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>启动项</h1>
        <p class="muted">管理登录 Windows 时自动启动的程序、快捷方式和计划任务</p>
      </div>
      <div class="head-actions">
        <button
          v-if="!store.scanning"
          class="btn primary"
          :disabled="loading || previewing || executing"
          @click="scan"
        >
          <ScanLine :size="16" /> {{ scanned ? "重新扫描" : "扫描启动项" }}
        </button>
        <button v-else class="btn ghost" @click="cancelScan">
          <Loader2 class="spin" :size="16" /> 取消扫描
        </button>
      </div>
    </header>

    <div class="banner">
      <p>禁用会先备份，可在本页直接重新启用，也可在设置 → 备份与恢复中还原。</p>
    </div>

    <div v-if="!appStore.admin" class="banner warning">
      <p>
        当前以普通权限运行，HKLM、公共启动文件夹和系统计划任务需要管理员权限；相关条目仍会显示，但无法操作。
      </p>
      <button class="btn small ghost" :disabled="elevating" @click="elevate">
        <ShieldAlert :size="13" />
        {{ elevating ? "正在重启..." : "以管理员身份重启" }}
      </button>
    </div>

    <div v-if="store.error" class="banner danger">{{ store.error }}</div>
    <div
      v-if="resultMessage"
      class="banner"
      :class="resultIsError || reportErrors.length ? 'danger' : 'success'"
    >
      <ShieldAlert v-if="resultIsError || reportErrors.length" :size="16" />
      <CheckCircle2 v-else :size="16" />
      <div class="result-body">
        <span>{{ resultMessage }}</span>
        <span v-if="reportErrors.length" class="tiny">
          {{ reportErrors.join("；") }}
        </span>
      </div>
    </div>
    <div v-if="store.lastScan?.canceled" class="banner warning">
      扫描已取消，结果可能不完整。
    </div>
    <div v-if="previewing" class="banner">
      <p><Loader2 class="spin" :size="14" /> 正在生成预览，请稍候...</p>
    </div>
    <div v-if="store.scanning" class="banner">
      <p class="ellipsis">{{ progressText }}</p>
      <p v-if="store.progress" class="muted">
        已处理 {{ formatCount(store.progress.scannedItems) }} 项
      </p>
    </div>

    <div class="toolbar-card startup-toolbar">
      <div class="filter-group" role="group" aria-label="启动项筛选">
        <button
          v-for="entry in filters"
          :key="entry.id"
          class="filter-chip"
          :class="{ active: filter === entry.id }"
          @click="filter = entry.id"
        >
          {{ entry.label }}
          <span class="filter-count">{{ filterCount(entry.id) }}</span>
        </button>
      </div>
      <label class="select-all microsoft-toggle">
        <input
          type="checkbox"
          :checked="includeMicrosoftTasks"
          :disabled="busy"
          @change="onIncludeChange"
        />
        包含 Microsoft 计划任务
      </label>
    </div>

    <div v-if="result && result.available === false" class="banner warning">
      启动项模块不可用：{{ unavailableLabel }}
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
        共 {{ formatCount(items.length) }} 项，当前显示 {{ formatCount(filteredItems.length) }} 项
        <template v-if="includeMicrosoftTasks"> · 已包含 Microsoft 计划任务</template>
      </span>
      <span v-if="store.lastScan?.adminRequired && !appStore.admin" class="badge admin">
        <ShieldAlert :size="12" /> 部分条目需管理员
      </span>
    </div>

    <div v-if="loading" class="empty-state">正在加载启动项...</div>
    <div v-else-if="store.error && !scanned && !store.scanning" class="empty-state">
      扫描失败，请查看上方错误信息后重试。
    </div>
    <div v-else-if="!scanned && !store.scanning" class="empty-state">
      <p>尚未扫描启动项。</p>
      <p class="tiny muted">点击“扫描启动项”查看登录 Windows 时自动启动的程序。</p>
    </div>
    <div v-else-if="store.scanning && !items.length" class="empty-state">
      正在扫描启动项...
    </div>
    <div
      v-else-if="scanned && result && result.available === false"
      class="empty-state"
    >
      启动项模块当前不可用。
    </div>
    <div v-else-if="scanned && !items.length" class="empty-state">未发现启动项。</div>
    <div v-else-if="items.length && !filteredItems.length" class="empty-state">
      当前筛选条件下没有启动项。
    </div>

    <div v-if="!loading && filteredItems.length" class="table-wrap">
      <table class="data-table startup-table">
        <thead>
          <tr>
            <th>名称</th>
            <th>命令 / 目标</th>
            <th>来源</th>
            <th>范围</th>
            <th title="根据启动项与备份记录判断该条目是否仍存在于 Windows 中；不检测可执行文件目标是否存在">
              条目是否存在
            </th>
            <th>状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="item in filteredItems"
            :key="item.id"
            :class="{ 'row-disabled': item.state === 'disabled' }"
          >
            <td>
              <div class="cell-stack">
                <span class="name-text" :title="item.name">{{ item.name }}</span>
                <span
                  v-if="backupNote(item)"
                  class="badge backup-badge"
                  :title="item.detail"
                >
                  {{ backupNote(item) }}
                </span>
              </div>
            </td>
            <td>
              <span class="clip" :title="itemCommand(item)">{{ itemCommand(item) }}</span>
            </td>
            <td>{{ sourceLabel(item) }}</td>
            <td>
              <div class="cell-stack">
                <span class="badge" :class="{ admin: scopeOf(item) === '系统' }">
                  {{ scopeOf(item) }}
                </span>
                <span
                  v-if="item.requiresAdmin && !appStore.admin"
                  class="badge admin"
                >
                  <ShieldAlert :size="12" /> 需管理员
                </span>
              </div>
            </td>
            <td>
              <span
                class="presence"
                :class="presenceClass(item)"
                :title="presenceTitle(item)"
              >
                {{ presenceOf(item) }}
              </span>
            </td>
            <td>
              <div class="cell-stack">
                <span class="badge" :class="stateClass(item.state)">
                  {{ stateLabel(item.state) }}
                </span>
                <span v-if="item.state === 'unknown'" class="tiny muted">
                  无法安全操作
                </span>
              </div>
            </td>
            <td class="actions-cell">
              <div class="row-actions">
                <button
                  class="btn small"
                  :class="switchAction(item) === 'enable' ? 'primary' : 'ghost'"
                  :disabled="actionDisabled(item)"
                  :title="actionTitle(item)"
                  @click.stop="requestToggle(item)"
                >
                  <Power :size="13" /> {{ actionLabel(item) }}
                </button>
                <button
                  v-if="item.requiresAdmin && !appStore.admin"
                  class="btn small ghost"
                  :disabled="elevating"
                  title="以管理员身份重启"
                  @click.stop="elevate"
                >
                  <ShieldAlert :size="13" /> 提权
                </button>
                <button
                  class="btn small ghost more-btn"
                  :disabled="busy"
                  :aria-expanded="openMenuId === item.id"
                  title="更多操作"
                  @click.stop="toggleMenu(item.id)"
                >
                  <MoreHorizontal :size="14" /> 更多
                  <ChevronDown
                    :size="12"
                    :class="{ rotated: openMenuId === item.id }"
                  />
                </button>
              </div>
              <p v-if="actionBlockedReason(item)" class="tiny muted action-hint">
                {{ actionBlockedReason(item) }}
              </p>
              <div v-if="openMenuId === item.id" class="more-menu" @click.stop>
                <button
                  class="menu-item danger"
                  :disabled="deleteDisabled(item)"
                  @click="requestDelete(item)"
                >
                  <Trash2 :size="14" /> 永久删除…
                </button>
                <p class="tiny muted menu-hint">
                  {{ deleteBlockedReason(item) || "会同时移除备份，删除后无法恢复。" }}
                </p>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <ConfirmDialog
      :open="showConfirm"
      :title="confirmTitle"
      :confirm-text="confirmButtonText"
      :busy="executing"
      @cancel="closeConfirm"
      @confirm="confirmExecute"
    >
      <div v-if="confirmError" class="banner danger">{{ confirmError }}</div>
      <div v-if="activeItem" class="dialog-meta">
        <strong>{{ activeItem.name }}</strong>
        <span class="badge" :class="stateClass(activeItem.state)">
          {{ stateLabel(activeItem.state) }}
        </span>
        <span v-if="activeItem.requiresAdmin" class="badge admin">
          <ShieldAlert :size="12" /> 需管理员
        </span>
      </div>
      <p v-if="activeItem" class="muted">
        来源：{{ sourceLabel(activeItem) }} · 范围：{{ scopeOf(activeItem) }}
      </p>
      <p
        v-if="activeItem"
        class="muted command-line"
        :title="itemCommand(activeItem)"
      >
        命令 / 目标：{{ itemCommand(activeItem) }}
      </p>
      <div class="preview-box">
        <p class="tiny muted">后端预览（只读）</p>
        <pre class="preview-text">{{ previewText || "（后端未返回预览文本）" }}</pre>
      </div>
      <p v-if="activeAction === 'disable'" class="muted">
        禁用前会先写入并校验备份；禁用后可随时在本页点击“启用”恢复。
      </p>
      <p v-else-if="activeAction === 'enable'" class="muted">
        将从备份恢复原始 Run 值、快捷方式或计划任务状态。
      </p>
      <template v-else-if="activeAction === 'delete'">
        <p class="banner danger">
          永久删除会同时移除该启动项及其备份，操作不可恢复。
        </p>
        <label class="select-all ack">
          <input v-model="acknowledged" type="checkbox" />
          我已了解此操作不可恢复
        </label>
      </template>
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
.banner.success {
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--primary-soft);
  border-color: var(--primary);
  color: var(--primary-strong);
}
.result-body {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.startup-toolbar {
  align-items: center;
  justify-content: space-between;
  gap: 14px;
}
.filter-group {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.filter-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--surface-2);
  color: var(--muted);
  font-size: 12px;
}
.filter-chip:hover {
  border-color: var(--primary);
  color: var(--text);
}
.filter-chip.active {
  border-color: var(--primary);
  background: var(--primary-soft);
  color: var(--primary-strong);
  font-weight: 600;
}
.filter-count {
  display: inline-flex;
  justify-content: center;
  min-width: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--surface);
  font-size: 11px;
}
.filter-chip.active .filter-count {
  background: var(--primary);
  color: #fff;
}
.microsoft-toggle {
  margin-left: auto;
  white-space: nowrap;
}
.table-wrap {
  overflow-x: auto;
}
.startup-table {
  min-width: 820px;
  table-layout: fixed;
}
.startup-table th:nth-child(1) {
  width: 17%;
}
.startup-table th:nth-child(2) {
  width: 25%;
}
.startup-table th:nth-child(3) {
  width: 9%;
}
.startup-table th:nth-child(4) {
  width: 12%;
}
.startup-table th:nth-child(5) {
  width: 9%;
}
.startup-table th:nth-child(6) {
  width: 10%;
}
.startup-table th:nth-child(7) {
  width: 18%;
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
.row-disabled .name-text {
  color: var(--muted);
}
.clip {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.badge.state-on {
  background: var(--primary-soft);
  color: var(--primary-strong);
}
.badge.state-off {
  background: var(--surface-2);
  color: var(--muted);
}
.badge.state-unknown {
  background: var(--warning-soft);
  color: var(--warning);
}
.backup-badge {
  background: var(--warning-soft);
  color: var(--warning);
  font-size: 10px;
}
.presence-missing {
  color: var(--warning);
}
.presence-unknown {
  color: var(--muted);
}
.actions-cell {
  vertical-align: top;
}
.row-actions {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.more-btn {
  white-space: nowrap;
}
.rotated {
  transform: rotate(180deg);
}
.action-hint {
  margin: 6px 0 0;
  line-height: 1.4;
}
.more-menu {
  margin-top: 8px;
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--surface-2);
}
.menu-item {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 6px 8px;
  border: none;
  border-radius: 8px;
  background: transparent;
  font-size: 12px;
  text-align: left;
}
.menu-item.danger {
  color: var(--danger);
}
.menu-item.danger:hover:not(:disabled) {
  background: var(--danger-soft);
}
.menu-item:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.menu-hint {
  margin: 6px 0 0;
  line-height: 1.4;
}
.dialog-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 8px;
}
.command-line {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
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
.ack {
  margin-top: 8px;
  color: var(--text);
}
</style>
