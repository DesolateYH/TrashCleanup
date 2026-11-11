<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { EventsOff, EventsOn } from "../../wailsjs/runtime/runtime";
import { CancelDuplicates, DeleteFiles, ListDrives, OpenInExplorer, ScanDuplicates } from "../../wailsjs/go/main/App";
import type { cleaner, duplicates } from "../../wailsjs/go/models";
import CleanReportCard from "../components/CleanReportCard.vue";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { formatBytes, formatCount } from "../lib/format";

// duplicates.Progress is only used as a Wails event payload in Go, so the
// generator does not emit it into wailsjs/go/models. Mirror its JSON shape.
interface DuplicatesProgress {
  scannedFiles: number;
  hashedFiles: number;
  currentPath: string;
}

const store = useAppStore();
const drives = ref<string[]>([]);
const root = ref("C:\\");
const minSizeMB = ref(1);
const minSizeTouched = ref(false);
const scanning = ref(false);
const deleting = ref(false);
const progress = ref<DuplicatesProgress | null>(null);
const result = ref<duplicates.Result | null>(null);
const selected = ref<Set<string>>(new Set());
const showConfirm = ref(false);
const permanent = ref(false);
const reportPermanent = ref(false);
const errorMessage = ref("");
const warningMessage = ref("");
const report = ref<cleaner.CleanReport | null>(null);

// store.init() may still be in flight on first mount, so apply the configured
// minimum size as soon as it arrives unless the user already edited it.
watch(
  () => store.config?.duplicateMinSizeMB,
  (value) => {
    if (!minSizeTouched.value && typeof value === "number" && value > 0) {
      minSizeMB.value = value;
    }
  },
  { immediate: true },
);

onMounted(async () => {
  // Register before the first await so no progress events are missed while
  // ListDrives is still resolving.
  EventsOn("duplicates:progress", (payload: DuplicatesProgress) => {
    progress.value = payload;
  });
  try {
    drives.value = await ListDrives();
    if (drives.value.length && !drives.value.includes(root.value)) {
      root.value = drives.value[0];
    }
  } catch (error) {
    errorMessage.value = String(error);
  }
});

onUnmounted(() => EventsOff("duplicates:progress"));

// Only files still present in the rendered groups can be selected or deleted,
// so stale paths can never be submitted to the backend session allowlist.
const selectedFiles = computed(() => {
  const files: duplicates.FileRef[] = [];
  for (const group of result.value?.groups ?? []) {
    for (const file of group.files) {
      if (selected.value.has(file.path)) files.push(file);
    }
  }
  return files;
});
const selectedBytes = computed(() =>
  selectedFiles.value.reduce((total, file) => total + file.bytes, 0),
);
const reclaimableBytes = computed(() =>
  (result.value?.groups ?? []).reduce(
    (total, group) => total + group.size * (group.files.length - 1),
    0,
  ),
);
const confirmText = computed(() => (permanent.value ? "永久删除" : "移到回收站"));
const reportTitle = computed(() => (reportPermanent.value ? "已永久删除" : "已移到回收站"));

// The saved preference seeds the checkbox whenever the dialog opens. The
// checkbox stays explicit per operation and is never remembered from a manual
// change, so a one-off permanent deletion cannot silently become the default.
const defaultPermanent = computed(() => store.config?.fileDeleteMode === "permanent");

function toggle(path: string) {
  const next = new Set(selected.value);
  if (next.has(path)) next.delete(path);
  else next.add(path);
  selected.value = next;
}

function groupAllSelected(group: duplicates.Group) {
  return group.files.length > 0 && group.files.every((file) => selected.value.has(file.path));
}

function toggleGroup(group: duplicates.Group) {
  const next = new Set(selected.value);
  if (groupAllSelected(group)) {
    for (const file of group.files) next.delete(file.path);
  } else {
    for (const file of group.files) next.add(file.path);
  }
  selected.value = next;
}

async function scan() {
  if (scanning.value) return;
  if (!root.value.trim()) {
    errorMessage.value = "请填写扫描范围。";
    return;
  }
  errorMessage.value = "";
  warningMessage.value = "";
  scanning.value = true;
  progress.value = null;
  result.value = null;
  selected.value = new Set();
  report.value = null;
  reportPermanent.value = false;
  try {
    result.value = await ScanDuplicates({
      roots: [root.value.trim()],
      minSizeMB: Math.max(1, Math.floor(Number(minSizeMB.value) || 1)),
    });
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    scanning.value = false;
    progress.value = null;
  }
}

async function cancel() {
  try {
    await CancelDuplicates();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

function requestDelete() {
  if (!selectedFiles.value.length) return;
  // Start from the configured default (recycle unless the user chose permanent
  // in settings); the checkbox itself must still be confirmed for this
  // operation and is never remembered from a manual change.
  permanent.value = defaultPermanent.value;
  showConfirm.value = true;
}

function closeConfirm() {
  if (deleting.value) return;
  showConfirm.value = false;
  permanent.value = defaultPermanent.value;
}

async function confirmDelete() {
  // Snapshot the currently selected files from the rendered groups only.
  const submitted = [...selectedFiles.value];
  if (!submitted.length) {
    showConfirm.value = false;
    return;
  }
  const paths = submitted.map((file) => file.path);
  const permanentDelete = permanent.value;
  errorMessage.value = "";
  warningMessage.value = "";
  deleting.value = true;
  try {
    const cleanReport = await DeleteFiles({ paths, permanent: permanentDelete });
    report.value = cleanReport;
    reportPermanent.value = permanentDelete;
    const skippedPaths = new Set((cleanReport.skipped ?? []).map((item) => item.path));
    const skippedDetails = cleanReport.skipped?.length ?? 0;
    const skippedTotal = cleanReport.skippedCount ?? 0;
    // Skip details are truncated by the backend. When the operation was
    // canceled or the detail list is incomplete we cannot tell which paths were
    // actually removed, so keep the groups and selection instead of claiming
    // files were deleted.
    if (cleanReport.canceled || skippedTotal > skippedDetails) {
      warningMessage.value = "部分结果无法确认，请重新扫描后重试。";
    } else {
      const removed = new Set(paths.filter((path) => !skippedPaths.has(path)));
      if (result.value) {
        // Remove only files the backend actually deleted; skipped files stay
        // in their group so a failed deletion is still visible. Groups with
        // fewer than two remaining copies are no longer duplicates and
        // disappear.
        for (const group of result.value.groups) {
          group.files = group.files.filter((file) => !removed.has(file.path));
        }
        result.value.groups = result.value.groups.filter((group) => group.files.length >= 2);
      }
      selected.value = new Set();
    }
    showConfirm.value = false;
    permanent.value = defaultPermanent.value;
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    deleting.value = false;
  }
}

async function locate(path: string) {
  try {
    await OpenInExplorer(path);
  } catch (error) {
    errorMessage.value = String(error);
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>重复文件</h1>
        <p class="muted">按内容哈希找出重复副本，由你决定删除哪些</p>
      </div>
    </header>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
    <div v-if="warningMessage" class="banner warning">{{ warningMessage }}</div>

    <div class="toolbar-card">
      <label class="field grow">
        <span>扫描范围</span>
        <input v-model="root" list="duplicate-drive-list" placeholder="C:\" />
        <datalist id="duplicate-drive-list">
          <option v-for="drive in drives" :key="drive" :value="drive" />
        </datalist>
      </label>
      <label class="field">
        <span>最小文件 (MB)</span>
        <input
          v-model.number="minSizeMB"
          type="number"
          min="1"
          step="1"
          @input="minSizeTouched = true"
        />
      </label>
      <button v-if="!scanning" class="btn primary" @click="scan">开始扫描</button>
      <button v-else class="btn ghost" @click="cancel">取消扫描</button>
    </div>

    <div v-if="result?.canceled" class="banner warning">扫描已取消，结果可能不完整。</div>

    <div v-if="scanning && progress" class="banner">
      <p class="ellipsis">{{ progress.currentPath || "正在准备..." }}</p>
      <p class="muted">
        已扫描 {{ formatCount(progress.scannedFiles) }} 个文件 ·
        已哈希 {{ formatCount(progress.hashedFiles) }} 个文件
      </p>
    </div>

    <div v-if="result" class="toolbar">
      <span class="muted">
        发现 {{ result.groups.length }} 组重复文件，可释放
        {{ formatBytes(reclaimableBytes) }}（共扫描 {{ formatCount(result.scannedFiles) }} 个文件<template
          v-if="result.unreadable > 0"
        >，无法读取 {{ formatCount(result.unreadable) }} 个</template>）
      </span>
    </div>

    <div v-if="result && !result.groups.length && !result.canceled" class="empty-state">
      <template v-if="report">
        <template v-if="report.skippedCount > 0">
          没有剩余重复组；有 {{ formatCount(report.skippedCount) }} 项被跳过，详见下方报告。
        </template>
        <template v-else>重复副本已全部处理。</template>
      </template>
      <template v-else>没有发现大于 {{ minSizeMB }} MB 的重复文件。</template>
    </div>

    <div class="dup-list">
      <div v-for="group in result?.groups ?? []" :key="group.hash" class="dup-group">
        <div class="dup-head">
          <label class="select-all">
            <input
              type="checkbox"
              :checked="groupAllSelected(group)"
              @change="toggleGroup(group)"
            />
            全选本组
          </label>
          <span class="muted">
            {{ group.files.length }} 个副本 · 每个 {{ formatBytes(group.size) }} ·
            可释放 {{ formatBytes(group.size * (group.files.length - 1)) }}
          </span>
        </div>
        <div v-for="file in group.files" :key="file.path" class="dup-file">
          <input
            type="checkbox"
            :checked="selected.has(file.path)"
            @change="toggle(file.path)"
          />
          <span class="entry-path" :title="file.path">{{ file.path }}</span>
          <button class="btn small ghost" @click="locate(file.path)">定位</button>
        </div>
      </div>
    </div>

    <div v-if="selectedFiles.length" class="action-bar">
      <div>
        <strong>已选 {{ selectedFiles.length }} 个副本</strong>
        <span class="muted"> · {{ formatBytes(selectedBytes) }}</span>
      </div>
      <button class="btn danger" :disabled="deleting" @click="requestDelete">
        {{ deleting ? "正在处理..." : "移到回收站" }}
      </button>
    </div>

    <CleanReportCard v-if="report" :report="report" :title="reportTitle" />

    <ConfirmDialog
      :open="showConfirm"
      title="确认处理重复文件"
      :confirm-text="confirmText"
      :busy="deleting"
      @cancel="closeConfirm"
      @confirm="confirmDelete"
    >
      <p v-if="permanent" class="banner danger">
        已勾选永久删除：将永久删除 {{ selectedFiles.length }} 个文件（{{ formatBytes(selectedBytes) }}），操作不可撤销。
      </p>
      <p v-else>
        将把 {{ selectedFiles.length }} 个文件（{{ formatBytes(selectedBytes) }}）移到回收站，可在回收站中还原。
      </p>
      <p class="muted">请确认每组至少保留一个副本。</p>
      <ul class="confirm-list">
        <li v-for="file in selectedFiles.slice(0, 8)" :key="file.path">
          <span class="entry-path" :title="file.path">{{ file.path }}</span>
          <strong>{{ formatBytes(file.bytes) }}</strong>
        </li>
      </ul>
      <p v-if="selectedFiles.length > 8" class="muted">另有 {{ selectedFiles.length - 8 }} 个文件未列出。</p>
      <label class="select-all permanent-option">
        <input v-model="permanent" type="checkbox" :disabled="deleting" />
        永久删除（不进入回收站）
      </label>
    </ConfirmDialog>
  </section>
</template>

<style scoped>
.permanent-option {
  margin-top: 12px;
  color: var(--text);
}
</style>
