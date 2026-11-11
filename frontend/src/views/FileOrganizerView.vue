<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { CheckCircle2, Loader2, ScanLine, ShieldAlert, Trash2 } from "lucide-vue-next";
import { ListDrives, OpenInExplorer } from "../../wailsjs/go/main/App";
import type { maintenance } from "../../wailsjs/go/models";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { useMaintenanceStore } from "../stores/maintenance";
import { formatBytes, formatCount } from "../lib/format";

type ModuleId = "files.emptyfolders" | "files.brokenshortcuts" | "files.oldinstallers";

interface CardDef {
  id: ModuleId;
  title: string;
  description: string;
  defaultRootHint: string;
  emptyLabel: string;
  showDays: boolean;
}

interface CardState {
  rootInput: string;
  days: number;
  canceled: boolean;
  selection: Set<string>;
  previewing: boolean;
  executing: boolean;
  showConfirm: boolean;
  previewText: string;
  request: maintenance.ExecuteRequest | null;
  confirmItems: maintenance.Item[];
  report: maintenance.Report | null;
  reportItems: Record<string, string>;
  message: string;
  notice: string;
  error: string;
}

const ACTION_RECYCLE = "recycle";
const DEFAULT_OLDER_THAN_DAYS = 90;

const cards: CardDef[] = [
  {
    id: "files.emptyfolders",
    title: "空文件夹",
    description: "找出用户目录中不再包含任何文件的空文件夹并移入回收站。",
    defaultRootHint: "留空则扫描桌面、文档、下载、图片、视频和音乐目录",
    emptyLabel: "未发现空文件夹。",
    showDays: false,
  },
  {
    id: "files.brokenshortcuts",
    title: "失效快捷方式",
    description: "找出目标已不存在的快捷方式并移入回收站。",
    defaultRootHint: "留空则扫描桌面、开始菜单和快速启动目录",
    emptyLabel: "未发现失效快捷方式。",
    showDays: false,
  },
  {
    id: "files.oldinstallers",
    title: "旧安装包",
    description: "找出下载等目录中超过指定天数未修改的安装包并移入回收站。",
    defaultRootHint: "留空则扫描下载目录",
    emptyLabel: "未发现符合条件的旧安装包。",
    showDays: true,
  },
];

const skipReasons: Record<string, string> = {
  unknown_item: "条目已不在本次扫描结果中",
  already_gone: "文件或目录已不存在",
  not_a_file: "路径已不是普通文件",
  not_a_directory: "路径已不是目录",
  not_a_shortcut: "文件已不是快捷方式",
  not_installer: "扩展名不是受支持的安装包",
  not_old_enough: "修改时间不再早于阈值",
  not_empty: "目录已不再为空",
  reparse_point: "路径是重解析点或符号链接",
  read_failed: "无法读取文件或目录",
  excluded: "路径被排除项覆盖",
  protected_path: "位于受保护的系统位置",
  outside_allowed_root: "路径不在本次扫描目录内",
  requires_admin: "需要管理员权限",
  recycle_failed: "移入回收站失败",
  target_exists: "快捷方式目标仍然存在",
  unverified_target: "无法再次确认快捷方式目标状态",
  internal_error: "内部错误",
};

const store = useMaintenanceStore();
const appStore = useAppStore();

const drives = ref<string[]>([]);
const loading = ref(true);
const elevating = ref(false);
const elevateError = ref("");
const scanningCardId = ref<ModuleId | "">("");

// Each preview request gets a token so a late response from an older request
// can never open or overwrite a confirmation dialog for a different card.
let previewToken = 0;

function makeState(): CardState {
  return {
    rootInput: "",
    days: DEFAULT_OLDER_THAN_DAYS,
    canceled: false,
    selection: new Set<string>(),
    previewing: false,
    executing: false,
    showConfirm: false,
    previewText: "",
    request: null,
    confirmItems: [],
    report: null,
    reportItems: {},
    message: "",
    notice: "",
    error: "",
  };
}

const states = reactive<Record<ModuleId, CardState>>({
  "files.emptyfolders": makeState(),
  "files.brokenshortcuts": makeState(),
  "files.oldinstallers": makeState(),
});

const views = computed(() =>
  cards.map((card) => ({
    card,
    state: states[card.id],
    result: store.results[card.id] ?? null,
    items: store.results[card.id]?.items ?? [],
  })),
);

const busy = computed(
  () =>
    store.scanning ||
    views.value.some((view) => view.state.previewing || view.state.executing),
);

onMounted(async () => {
  // The parent App also initializes the app store, but a deep link can mount
  // this page before that request finishes, so wait for the configuration.
  await store.init();
  if (!appStore.config) await appStore.init();
  loadConfig();
  try {
    drives.value = await ListDrives();
  } catch {
    // Drive suggestions are optional; the root fields still accept any path.
  }
  loading.value = false;
});

function loadConfig() {
  const config = appStore.config;
  if (!config) return;
  for (const card of cards) {
    const state = states[card.id];
    state.rootInput = (config.moduleRoots?.[card.id] ?? []).join("; ");
    const days = Number(config.oldInstallerDays);
    if (card.showDays && Number.isFinite(days) && days > 0) {
      state.days = Math.floor(days);
    }
  }
}

function parseRoots(raw: string): string[] {
  return raw
    .split(/[\n;；]/)
    .map((part) => part.trim())
    .filter(Boolean);
}

function daysValue(card: CardDef): number {
  return Math.max(1, Math.floor(Number(states[card.id].days) || DEFAULT_OLDER_THAN_DAYS));
}

async function persistConfig(card: CardDef) {
  if (!appStore.config) return;
  const roots = parseRoots(states[card.id].rootInput);
  const moduleRoots = { ...(appStore.config.moduleRoots ?? {}) };
  if (roots.length) moduleRoots[card.id] = roots;
  else delete moduleRoots[card.id];

  const patch: { moduleRoots: Record<string, string[]>; oldInstallerDays?: number } = {
    moduleRoots,
  };
  if (card.showDays) patch.oldInstallerDays = daysValue(card);
  try {
    await appStore.saveConfig(patch);
  } catch (error) {
    states[card.id].error = `保存扫描设置失败：${String(error)}`;
  }
}

function isScanning(card: CardDef) {
  return scanningCardId.value === card.id && store.scanning;
}

function canSelect(item: maintenance.Item) {
  return appStore.admin || !item.requiresAdmin;
}

function selectableItems(card: CardDef) {
  return (store.results[card.id]?.items ?? []).filter(canSelect);
}

function selectedItems(card: CardDef) {
  const state = states[card.id];
  return (store.results[card.id]?.items ?? []).filter((item) =>
    state.selection.has(item.id),
  );
}

function selectedBytes(card: CardDef) {
  return selectedItems(card).reduce((total, item) => total + item.bytes, 0);
}

function allSelected(card: CardDef) {
  const selectable = selectableItems(card);
  return (
    selectable.length > 0 &&
    selectable.every((item) => states[card.id].selection.has(item.id))
  );
}

function toggleItem(card: CardDef, item: maintenance.Item) {
  if (!canSelect(item) || busy.value) return;
  const state = states[card.id];
  const next = new Set(state.selection);
  if (next.has(item.id)) next.delete(item.id);
  else next.add(item.id);
  state.selection = next;
}

function toggleAll(card: CardDef) {
  if (busy.value) return;
  const selectable = selectableItems(card);
  if (!selectable.length) return;
  const state = states[card.id];
  const next = new Set(state.selection);
  const all = selectable.every((item) => next.has(item.id));
  for (const item of selectable) {
    if (all) next.delete(item.id);
    else next.add(item.id);
  }
  state.selection = next;
}

function progressText(card: CardDef) {
  if (!isScanning(card)) return "";
  const progress = store.progress;
  if (!progress) return "正在扫描...";
  const detail = progress.currentItem || progress.message;
  return detail ? `正在扫描：${detail}` : "正在扫描...";
}

async function scanCard(card: CardDef, keepReport = false) {
  if (store.scanning) return;
  const state = states[card.id];
  state.error = "";
  state.notice = "";
  state.canceled = false;
  state.request = null;
  state.confirmItems = [];
  state.selection = new Set();
  if (!keepReport) {
    state.report = null;
    state.reportItems = {};
    state.message = "";
  }

  scanningCardId.value = card.id;
  try {
    await persistConfig(card);
    const options: Record<string, string> = {};
    if (card.showDays) options.olderThanDays = String(daysValue(card));
    const result = await store.scan([card.id], parseRoots(state.rootInput), options, true);
    if (!result) {
      state.error = store.error || "扫描失败，请重试。";
    } else if (result.canceled) {
      // A cancelled scan still resolves with a normal ScanResult where the
      // module may be missing or only partially populated. Discard that card's
      // result so stale or partial items are never presented as a completed
      // scan, and explain the state explicitly.
      state.canceled = true;
      state.notice = "扫描已取消，本次扫描未完成，结果未保留。";
      state.selection = new Set();
      store.clearResult(card.id);
    } else if (!store.results[card.id]) {
      state.error = "扫描结果中没有该模块，请检查模块是否已启用。";
    }
  } finally {
    if (scanningCardId.value === card.id) scanningCardId.value = "";
  }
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

async function requestExecute(card: CardDef) {
  const state = states[card.id];
  if (busy.value) return;
  const items = selectedItems(card);
  if (!items.length) return;

  const request = {
    moduleId: card.id,
    itemIds: items.map((item) => item.id),
    action: ACTION_RECYCLE,
    options: {},
  } as maintenance.ExecuteRequest;
  const token = ++previewToken;

  state.previewing = true;
  state.error = "";
  state.message = "";
  state.report = null;
  state.reportItems = {};
  try {
    const text = await store.preview(request);
    if (token !== previewToken) return;
    state.request = request;
    state.confirmItems = items;
    state.previewText = text;
    state.showConfirm = true;
  } catch {
    if (token !== previewToken) return;
    state.request = null;
    state.previewText = "";
    state.confirmItems = [];
    state.showConfirm = false;
    state.error = store.error || "生成预览失败，请重新扫描后再试。";
  } finally {
    if (token === previewToken) state.previewing = false;
  }
}

function closeConfirm(card: CardDef) {
  const state = states[card.id];
  if (state.executing) return;
  state.showConfirm = false;
  state.request = null;
  state.previewText = "";
  state.confirmItems = [];
}

function confirmBytes(card: CardDef) {
  return states[card.id].confirmItems.reduce((total, item) => total + item.bytes, 0);
}

function skipReason(reason: string) {
  return skipReasons[reason] ?? reason;
}

function stateLabel(state: string) {
  const labels: Record<string, string> = {
    unknown: "状态未知",
    ready: "可处理",
  };
  return labels[state] ?? state;
}

function unavailableLabel(reason: string) {
  return reason || "当前系统不支持该模块";
}

async function confirmExecute(card: CardDef) {
  const state = states[card.id];
  const request = state.request;
  if (!request) return;

  const itemPaths: Record<string, string> = {};
  for (const item of state.confirmItems) itemPaths[item.id] = item.path;

  state.executing = true;
  state.error = "";
  try {
    const report = await store.execute(request);
    state.report = report;
    state.reportItems = itemPaths;
    state.showConfirm = false;
    state.request = null;
    state.previewText = "";
    state.confirmItems = [];
    state.selection = new Set();

    const skipped = report.skipped?.length ?? 0;
    if (report.affected > 0) {
      state.message =
        `已将 ${formatCount(report.affected)} 项移入回收站` +
        (report.freedBytes ? `，释放 ${formatBytes(report.freedBytes)}` : "") +
        (skipped ? `，跳过 ${formatCount(skipped)} 项` : "") +
        "。";
    } else if (skipped) {
      state.message = `没有项目被移入回收站，${formatCount(skipped)} 项被跳过。`;
    } else {
      state.message = "操作完成，没有项目被移动。";
    }

    // Refresh this card so the list reflects what is actually left on disk.
    await scanCard(card, true);
  } catch {
    state.error = store.error || "执行失败，请重新扫描后再试。";
  } finally {
    state.executing = false;
  }
}

async function locate(card: CardDef, path: string) {
  try {
    await OpenInExplorer(path);
  } catch (error) {
    states[card.id].error = `无法在资源管理器中定位：${String(error)}`;
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>文件整理</h1>
        <p class="muted">
          清理空文件夹、失效快捷方式和旧安装包；所有操作只会移入回收站，不会永久删除
        </p>
      </div>
    </header>

    <div class="banner">
      <p>三类项目均只移入 Windows 回收站，可在回收站中还原；本页不提供永久删除。</p>
      <p class="tiny muted">
        扫描和清理前都会再次检查路径与项目状态，不符合条件的项目会跳过并列入报告。
      </p>
    </div>

    <div v-if="!appStore.admin" class="banner warning">
      <p>
        部分位于公共开始菜单的快捷方式需要管理员权限；相关条目会标记“需管理员”且无法勾选。
      </p>
      <button class="btn small ghost" :disabled="elevating || busy" @click="elevate">
        <ShieldAlert :size="13" />
        {{ elevating ? "正在重启..." : "以管理员身份重启" }}
      </button>
      <p v-if="elevateError" class="tiny">{{ elevateError }}</p>
    </div>

    <div v-if="loading" class="org-empty">正在加载文件整理模块...</div>

    <div v-else class="organizer-cards">
      <article v-for="view in views" :key="view.card.id" class="org-card">
        <div class="org-head">
          <div>
            <div class="org-title-row">
              <h2>{{ view.card.title }}</h2>
              <span v-if="view.result" class="badge">
                {{ formatCount(view.result.itemCount) }} 项
              </span>
              <span
                v-if="view.result && view.result.bytes > 0"
                class="badge"
              >
                {{ formatBytes(view.result.bytes) }}
              </span>
            </div>
            <p class="muted org-desc">{{ view.card.description }}</p>
          </div>
        </div>

        <div class="org-toolbar">
          <label class="field grow">
            <span>扫描目录（可用分号分隔多个）</span>
            <input
              v-model="view.state.rootInput"
              list="file-organizer-drive-list"
              :placeholder="view.card.defaultRootHint"
              :title="view.card.defaultRootHint"
              :disabled="busy"
            />
          </label>
          <label v-if="view.card.showDays" class="field">
            <span>超过天数</span>
            <input
              v-model.number="view.state.days"
              type="number"
              min="1"
              step="10"
              :disabled="busy"
            />
          </label>
          <button
            v-if="isScanning(view.card)"
            class="btn ghost"
            @click="cancelScan"
          >
            <Loader2 class="spin" :size="16" /> 取消扫描
          </button>
          <button
            v-else
            class="btn primary"
            :disabled="busy"
            @click="scanCard(view.card)"
          >
            <ScanLine :size="16" />
            {{ view.result ? "重新扫描" : "开始扫描" }}
          </button>
        </div>

        <div v-if="isScanning(view.card)" class="banner">
          <p class="ellipsis">{{ progressText(view.card) }}</p>
          <p v-if="store.progress" class="muted">
            已处理 {{ formatCount(store.progress.scannedItems) }} 项 ·
            {{ formatBytes(store.progress.scannedBytes) }}
          </p>
        </div>

        <div v-if="view.state.error" class="banner danger">{{ view.state.error }}</div>
        <div v-if="view.state.notice" class="banner warning">{{ view.state.notice }}</div>
        <div v-if="view.result && view.result.available === false" class="banner warning">
          模块不可用：{{ unavailableLabel(view.result.unavailableReason) }}
        </div>
        <div v-if="view.result?.errors?.length" class="banner danger">
          <p v-for="(error, index) in view.result.errors" :key="'error-' + index">
            {{ error }}
          </p>
        </div>
        <p
          v-for="(warning, index) in view.result?.warnings ?? []"
          :key="'warning-' + index"
          class="tiny muted"
        >
          {{ warning }}
        </p>

        <div
          v-if="view.state.canceled && !isScanning(view.card)"
          class="org-empty"
        >
          <p>扫描已取消。</p>
          <p class="tiny muted">
            本次扫描未完成，未保留结果；可调整设置后重新扫描。
          </p>
        </div>
        <div v-else-if="!view.result && !isScanning(view.card)" class="org-empty">
          <p>尚未扫描{{ view.card.title }}。</p>
          <p class="tiny muted">
            可以选择扫描目录后点击“开始扫描”；留空时使用默认目录。
          </p>
        </div>
        <div
          v-else-if="isScanning(view.card) && !view.items.length"
          class="org-empty"
        >
          正在扫描{{ view.card.title }}...
        </div>
        <div
          v-else-if="view.result && view.result.available === false"
          class="org-empty"
        >
          {{ view.card.title }}模块当前不可用。
        </div>
        <div
          v-else-if="view.result && !view.items.length"
          class="org-empty"
        >
          {{ view.card.emptyLabel }}
        </div>

        <div v-if="view.items.length && !isScanning(view.card)">
          <div class="org-list-head">
            <label class="select-all">
              <input
                type="checkbox"
                :checked="allSelected(view.card)"
                :disabled="busy || !selectableItems(view.card).length"
                @change="toggleAll(view.card)"
              />
              全选
            </label>
            <span class="muted tiny">
              已选 {{ formatCount(selectedItems(view.card).length) }} 项<template
                v-if="selectedBytes(view.card) > 0"
              >
                · {{ formatBytes(selectedBytes(view.card)) }}</template
              >
            </span>
          </div>

          <div class="org-list">
            <div v-for="item in view.items" :key="item.id" class="org-item">
              <input
                type="checkbox"
                :checked="view.state.selection.has(item.id)"
                :disabled="busy || !canSelect(item)"
                :title="canSelect(item) ? item.name : '需要管理员权限，请先提权'"
                :aria-label="item.name"
                @change="toggleItem(view.card, item)"
              />
              <div class="org-item-main">
                <div class="org-item-title">
                  <span class="name-text" :title="item.name">{{ item.name }}</span>
                  <span v-if="item.requiresAdmin" class="badge admin">
                    <ShieldAlert :size="12" /> 需管理员
                  </span>
                  <span
                    v-if="item.state && item.state !== 'ready'"
                    class="badge"
                  >
                    {{ stateLabel(item.state) }}
                  </span>
                </div>
                <p class="entry-path tiny muted" :title="item.path">
                  {{ item.path }}
                </p>
                <p v-if="item.detail" class="tiny muted clip" :title="item.detail">
                  {{ item.detail }}
                </p>
              </div>
              <span class="org-item-size">
                {{ item.bytes > 0 ? formatBytes(item.bytes) : "—" }}
              </span>
              <button class="btn small ghost" @click="locate(view.card, item.path)">
                定位
              </button>
            </div>
          </div>
        </div>

        <div v-if="view.items.length && !isScanning(view.card)" class="org-actions">
          <span class="muted tiny">操作只会移入回收站，可在回收站中还原。</span>
          <button
            class="btn danger"
            :disabled="!selectedItems(view.card).length || busy"
            @click="requestExecute(view.card)"
          >
            <Loader2 v-if="view.state.previewing" class="spin" :size="16" />
            <Trash2 v-else :size="16" />
            {{
              view.state.previewing
                ? "正在生成预览..."
                : view.state.executing
                  ? "正在移入回收站..."
                  : "移到回收站"
            }}
          </button>
        </div>

        <div v-if="view.state.report" class="result-card report-card">
          <CheckCircle2 :size="20" />
          <div class="report-body">
            <strong>{{ view.state.message || "操作完成" }}</strong>
            <p class="muted">
              处理 {{ formatCount(view.state.report.affected) }} 项 · 释放
              {{ formatBytes(view.state.report.freedBytes) }} · 跳过
              {{ formatCount(view.state.report.skipped?.length ?? 0) }} 项
            </p>
            <p v-if="view.state.report.canceled" class="muted">
              操作已取消，已完成的部分仍然生效。
            </p>
            <details v-if="view.state.report.skipped?.length">
              <summary>
                查看跳过明细（{{ view.state.report.skipped.length }}）
              </summary>
              <ul class="report-skipped">
                <li v-for="item in view.state.report.skipped" :key="item.id">
                  <span
                    class="entry-path"
                    :title="view.state.reportItems[item.id] || item.id"
                  >
                    {{ view.state.reportItems[item.id] || item.id }}
                  </span>
                  <span class="muted">{{ skipReason(item.reason) }}</span>
                </li>
              </ul>
            </details>
            <p v-if="view.state.report.errors?.length" class="tiny muted">
              {{ view.state.report.errors.join("；") }}
            </p>
          </div>
        </div>

        <ConfirmDialog
          :open="view.state.showConfirm"
          :title="'确认移入回收站：' + view.card.title"
          confirm-text="移到回收站"
          :busy="view.state.executing"
          @cancel="closeConfirm(view.card)"
          @confirm="confirmExecute(view.card)"
        >
          <div v-if="view.state.error" class="banner danger">
            {{ view.state.error }}
          </div>
          <p class="muted">
            已选 {{ formatCount(view.state.confirmItems.length) }} 项<template
              v-if="confirmBytes(view.card) > 0"
            >
              · {{ formatBytes(confirmBytes(view.card)) }}</template
            >
          </p>
          <div class="preview-box">
            <p class="tiny muted">后端预览（只读）</p>
            <pre class="preview-text">{{
              view.state.previewText || "（后端未返回预览文本）"
            }}</pre>
          </div>
          <p class="banner warning">
            执行后会将这些项目移入回收站，可在回收站中还原；不会永久删除。
          </p>
          <p class="tiny muted">
            执行前会再次检查项目状态，不符合条件的项目会跳过并写入报告。
          </p>
        </ConfirmDialog>
      </article>
    </div>

    <datalist id="file-organizer-drive-list">
      <option v-for="drive in drives" :key="drive" :value="drive" />
    </datalist>
  </section>
</template>

<style scoped>
.organizer-cards {
  display: flex;
  flex-direction: column;
  gap: 18px;
}
.org-card {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px 18px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  box-shadow: var(--shadow);
}
.org-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}
.org-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.org-title-row h2 {
  margin: 0;
  font-size: 17px;
}
.org-desc {
  margin: 6px 0 0;
  font-size: 12px;
  line-height: 1.5;
}
.org-toolbar {
  display: flex;
  align-items: flex-end;
  gap: 14px;
  flex-wrap: wrap;
  padding: 14px 0;
  border-top: 1px solid var(--border);
  border-bottom: 1px solid var(--border);
}
.org-toolbar .field {
  min-width: 220px;
}
.org-empty {
  padding: 28px 12px;
  text-align: center;
  color: var(--muted);
  border: 1px dashed var(--border);
  border-radius: 10px;
}
.org-empty p {
  margin: 0;
}
.org-empty p + p {
  margin-top: 6px;
}
.org-list-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-bottom: 6px;
}
.org-list {
  display: flex;
  flex-direction: column;
  max-height: 360px;
  overflow: auto;
  border-top: 1px solid var(--border);
}
.org-item {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr) auto auto;
  gap: 12px;
  align-items: center;
  padding: 9px 0;
  border-bottom: 1px solid var(--border);
}
.org-item:last-child {
  border-bottom: none;
}
.org-item input[type="checkbox"] {
  width: 17px;
  height: 17px;
  accent-color: var(--primary);
}
.org-item-main {
  min-width: 0;
}
.org-item-title {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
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
.org-item-size {
  white-space: nowrap;
  color: var(--muted);
  font-size: 12px;
}
.org-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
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
</style>
