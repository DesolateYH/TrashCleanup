<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { EventsOff, EventsOn } from "../../wailsjs/runtime/runtime";
import { CancelLargeFiles, DeleteFiles, ListDrives, OpenInExplorer, ScanLargeFiles } from "../../wailsjs/go/main/App";
import type { cleaner, largefiles } from "../../wailsjs/go/models";
import CleanReportCard from "../components/CleanReportCard.vue";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { formatBytes, formatCount, formatDate } from "../lib/format";

// largefiles.Progress is only used as a Wails event payload in Go, so the
// generator does not emit it into wailsjs/go/models. Mirror its JSON shape.
interface LargeFilesProgress {
  scannedFiles: number;
  scannedBytes: number;
  currentPath: string;
}

const store = useAppStore();
const drives = ref<string[]>([]);
const root = ref("C:\\");
const thresholdMB = ref(100);
const thresholdTouched = ref(false);
const extensionFilter = ref("");
const scanning = ref(false);
const deleting = ref(false);
const progress = ref<LargeFilesProgress | null>(null);
const result = ref<largefiles.Result | null>(null);
const scanFoundFiles = ref(false);
const selected = ref<Set<string>>(new Set());
const showConfirm = ref(false);
const permanent = ref(false);
const reportPermanent = ref(false);
const errorMessage = ref("");
const warningMessage = ref("");
const report = ref<cleaner.CleanReport | null>(null);

// store.init() may still be in flight on first mount, so apply the configured
// threshold as soon as it arrives unless the user already edited it.
watch(
  () => store.config?.largeFileThresholdMB,
  (value) => {
    if (!thresholdTouched.value && typeof value === "number" && value > 0) {
      thresholdMB.value = value;
    }
  },
  { immediate: true },
);

onMounted(async () => {
  EventsOn("largefiles:progress", (payload: LargeFilesProgress) => {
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

onUnmounted(() => EventsOff("largefiles:progress"));

const filteredFiles = computed(() => {
  const files = result.value?.files ?? [];
  const extensions = extensionFilter.value
    .split(",")
    .map((item) => item.trim().toLowerCase().replace(/^\./, ""))
    .filter(Boolean);
  if (!extensions.length) return files;
  return files.filter((file) =>
    extensions.some((extension) => file.path.toLowerCase().endsWith("." + extension)),
  );
});
const filteredBytes = computed(() =>
  filteredFiles.value.reduce((total, file) => total + file.bytes, 0),
);
const selectedFiles = computed(() =>
  filteredFiles.value.filter((file) => selected.value.has(file.path)),
);
const selectedBytes = computed(() =>
  selectedFiles.value.reduce((total, file) => total + file.bytes, 0),
);
const allSelected = computed(() => {
  const files = filteredFiles.value;
  return files.length > 0 && files.every((file) => selected.value.has(file.path));
});
const confirmText = computed(() => (permanent.value ? "永久删除" : "移到回收站"));
const reportTitle = computed(() => (reportPermanent.value ? "已永久删除" : "已移到回收站"));

// The saved preference seeds the checkbox whenever the dialog opens. The
// checkbox stays explicit per operation and is never remembered from a manual
// change, so a one-off permanent deletion cannot silently become the default.
const defaultPermanent = computed(() => store.config?.fileDeleteMode === "permanent");

watch(filteredFiles, (files) => {
  const visible = new Set(files.map((file) => file.path));
  selected.value = new Set(Array.from(selected.value).filter((path) => visible.has(path)));
});

function toggle(path: string) {
  const next = new Set(selected.value);
  if (next.has(path)) next.delete(path);
  else next.add(path);
  selected.value = next;
}

function toggleAll() {
  if (!result.value) return;
  selected.value = allSelected.value
    ? new Set()
    : new Set(filteredFiles.value.map((file) => file.path));
}

async function scan() {
  errorMessage.value = "";
  warningMessage.value = "";
  scanning.value = true;
  progress.value = null;
  result.value = null;
  scanFoundFiles.value = false;
  selected.value = new Set();
  report.value = null;
  reportPermanent.value = false;
  try {
    const scanResult = await ScanLargeFiles({
      roots: [root.value],
      thresholdMB: Number(thresholdMB.value) || 100,
    });
    result.value = scanResult;
    scanFoundFiles.value = scanResult.files.length > 0;
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    scanning.value = false;
    progress.value = null;
  }
}

async function cancel() {
  try {
    await CancelLargeFiles();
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
  // Snapshot the currently visible selection; hidden files are never submitted
  // even if the filter watcher has not flushed yet.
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
    // actually removed, so keep every row and the selection instead of
    // claiming files were deleted.
    if (cleanReport.canceled || skippedTotal > skippedDetails) {
      warningMessage.value = "部分结果无法确认，请重新扫描后重试。";
    } else {
      const removed = new Set(paths.filter((path) => !skippedPaths.has(path)));
      if (result.value) {
        const remaining = result.value.files.filter((file) => !removed.has(file.path));
        const remainingPaths = new Set(remaining.map((file) => file.path));
        // Keep skipped files listed; re-add their original rows if a skipped
        // path was still filtered out above.
        const retained = submitted.filter(
          (file) => skippedPaths.has(file.path) && !remainingPaths.has(file.path),
        );
        result.value.files = [...remaining, ...retained];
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
        <h1>大文件</h1>
        <p class="muted">查找占用空间较大的文件，由你决定是否删除</p>
      </div>
    </header>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
    <div v-if="warningMessage" class="banner warning">{{ warningMessage }}</div>

    <div class="toolbar-card">
      <label class="field grow">
        <span>扫描范围</span>
        <input v-model="root" list="drive-list" placeholder="C:\" />
        <datalist id="drive-list">
          <option v-for="drive in drives" :key="drive" :value="drive" />
        </datalist>
      </label>
      <label class="field">
        <span>最小文件 (MB)</span>
        <input
          v-model.number="thresholdMB"
          type="number"
          min="1"
          step="10"
          @input="thresholdTouched = true"
        />
      </label>
      <label class="field">
        <span>扩展名筛选（可选）</span>
        <input v-model="extensionFilter" type="text" placeholder="mp4, iso" />
      </label>
      <button v-if="!scanning" class="btn primary" @click="scan">开始扫描</button>
      <button v-else class="btn ghost" @click="cancel">取消扫描</button>
    </div>

    <div v-if="result?.canceled" class="banner warning">扫描已取消。</div>

    <div v-if="scanning && progress" class="banner">
      <p class="ellipsis">{{ progress.currentPath || "正在准备..." }}</p>
      <p class="muted">
        已扫描 {{ formatCount(progress.scannedFiles) }} 个文件 ·
        {{ formatBytes(progress.scannedBytes) }}
      </p>
    </div>

    <div v-if="result" class="toolbar">
      <label class="select-all">
        <input type="checkbox" :checked="allSelected" @change="toggleAll" />
        全选
      </label>
      <span class="muted">
        {{ filteredFiles.length }} 个文件 · {{ formatBytes(filteredBytes) }}
        （共扫描 {{ formatCount(result.scannedFiles) }} 个文件，耗时 {{ result.durationMs }} ms）
      </span>
    </div>

    <div v-if="result && !filteredFiles.length" class="empty-state">
      <template v-if="scanFoundFiles">没有可显示的文件。</template>
      <template v-else>没有超过 {{ thresholdMB }} MB 的文件。</template>
    </div>

    <table v-if="filteredFiles.length" class="data-table">
      <thead>
        <tr>
          <th class="check-col"></th>
          <th>文件</th>
          <th>大小</th>
          <th>修改时间</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="file in filteredFiles" :key="file.path">
          <td>
            <input
              type="checkbox"
              :checked="selected.has(file.path)"
              @change="toggle(file.path)"
            />
          </td>
          <td class="path-cell" :title="file.path">{{ file.path }}</td>
          <td>{{ formatBytes(file.bytes) }}</td>
          <td class="muted">{{ formatDate(file.modTime) }}</td>
          <td><button class="btn small ghost" @click="locate(file.path)">定位</button></td>
        </tr>
      </tbody>
    </table>

    <div v-if="selectedFiles.length" class="action-bar">
      <div>
        <strong>已选 {{ selectedFiles.length }} 个文件</strong>
        <span class="muted"> · {{ formatBytes(selectedBytes) }}</span>
      </div>
      <button class="btn danger" :disabled="deleting" @click="requestDelete">
        {{ deleting ? "正在处理..." : "移到回收站" }}
      </button>
    </div>

    <CleanReportCard v-if="report" :report="report" :title="reportTitle" />

    <ConfirmDialog
      :open="showConfirm"
      title="确认处理文件"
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
