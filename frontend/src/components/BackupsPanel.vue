<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { FolderOpen, History, RefreshCw, RotateCcw, Trash2 } from "lucide-vue-next";
import { OpenInExplorer } from "../../wailsjs/go/main/App";
import type { maintenance } from "../../wailsjs/go/models";
import ConfirmDialog from "./ConfirmDialog.vue";
import { useMaintenanceStore } from "../stores/maintenance";
import { formatCount, formatDate } from "../lib/format";

const emit = defineEmits<{
  (event: "restored", report: maintenance.Report): void;
}>();

// Backup manifests only store the module ID, so map the known maintenance
// modules to Chinese labels and fall back to the raw ID for future modules.
const moduleLabels: Record<string, string> = {
  "system.deliveryoptimization": "传递优化缓存",
  "system.storecache": "Microsoft Store 缓存",
  "system.fontcache": "字体缓存",
  "system.windowsold": "Windows.old",
  "system.upgradeleftovers": "系统升级残留",
  "system.hibernation": "休眠文件",
  "system.restorepoints": "系统还原点",
  "system.componentstore": "组件存储",
  "startup.items": "启动项",
  "registry.residue": "注册表残留",
  "files.emptyfolders": "空文件夹",
  "files.brokenshortcuts": "失效快捷方式",
  "files.oldinstallers": "旧安装包",
};

const store = useMaintenanceStore();
const loading = ref(true);
const errorMessage = ref("");
const pending = ref<maintenance.Backup | null>(null);
const restoring = ref(false);
const pendingDelete = ref<maintenance.Backup | null>(null);
const deleting = ref(false);
const lastRestore = ref<maintenance.Report | null>(null);
const busy = computed(() => restoring.value || deleting.value);

function createdAtValue(backup: maintenance.Backup) {
  const value = new Date(backup.createdAt).getTime();
  return Number.isFinite(value) ? value : 0;
}

const sortedBackups = computed(() =>
  [...store.backups].sort((a, b) => createdAtValue(b) - createdAtValue(a)),
);

onMounted(() => {
  void load();
});

async function load() {
  loading.value = true;
  errorMessage.value = "";
  store.error = "";
  try {
    await store.refreshBackups();
    // refreshBackups swallows the backend error into the shared store; surface
    // it here so a failed list does not look like an empty backup set.
    if (store.error) errorMessage.value = `加载备份失败：${store.error}`;
  } catch (error) {
    errorMessage.value = `加载备份失败：${String(error)}`;
  } finally {
    loading.value = false;
  }
}

function moduleLabel(moduleId: string) {
  return moduleLabels[moduleId] ?? store.modules.find((meta) => meta.id === moduleId)?.name ?? moduleId;
}

function requestRestore(backup: maintenance.Backup) {
  if (busy.value) return;
  errorMessage.value = "";
  lastRestore.value = null;
  pendingDelete.value = null;
  pending.value = backup;
}

function cancelRestore() {
  if (restoring.value) return;
  pending.value = null;
}

async function confirmRestore() {
  const backup = pending.value;
  if (!backup || restoring.value) return;
  restoring.value = true;
  errorMessage.value = "";
  try {
    const report = await store.restoreBackup(backup.id);
    lastRestore.value = report;
    pending.value = null;
    // restoreBackup refreshes the list itself; a refresh failure is reported
    // through store.error without failing the restore.
    if (store.error) {
      errorMessage.value = `恢复已完成，但刷新备份列表失败：${store.error}`;
    }
    emit("restored", report);
  } catch (error) {
    errorMessage.value = `恢复失败：${String(error)}`;
  } finally {
    restoring.value = false;
  }
}

async function openDir(backup: maintenance.Backup) {
  errorMessage.value = "";
  if (!backup.dir) {
    errorMessage.value = "该备份没有可用的目录。";
    return;
  }
  try {
    await OpenInExplorer(backup.dir);
  } catch (error) {
    errorMessage.value = `打开备份目录失败：${String(error)}`;
  }
}

function requestDelete(backup: maintenance.Backup) {
  if (busy.value) return;
  errorMessage.value = "";
  pending.value = null;
  pendingDelete.value = backup;
}

function cancelDelete() {
  if (deleting.value) return;
  pendingDelete.value = null;
}

async function confirmDelete() {
  const backup = pendingDelete.value;
  if (!backup || deleting.value) return;
  deleting.value = true;
  errorMessage.value = "";
  try {
    await store.deleteBackup(backup.id);
    pendingDelete.value = null;
    // deleteBackup refreshes the list and reports a refresh failure through
    // store.error without failing the deletion.
    if (store.error) errorMessage.value = store.error;
  } catch (error) {
    errorMessage.value = `删除备份失败：${String(error)}`;
  } finally {
    deleting.value = false;
  }
}
</script>

<template>
  <div class="backups-panel">
    <div class="backups-head">
      <div>
        <strong>已保存的备份</strong>
        <p class="muted">
          系统维护执行前创建的本地备份，可用于恢复注册表项、启动项与文件更改。
        </p>
      </div>
      <button class="btn small ghost" :disabled="loading || busy" @click="load">
        <RefreshCw :size="14" :class="{ spin: loading }" /> 刷新
      </button>
    </div>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
    <div v-if="lastRestore" class="banner">
      <p>
        恢复完成：处理 {{ formatCount(lastRestore.affected) }} 项<template
          v-if="lastRestore.skipped?.length"
        >，跳过 {{ formatCount(lastRestore.skipped.length) }} 项</template>。
      </p>
      <p v-if="lastRestore.restoreHint" class="muted">{{ lastRestore.restoreHint }}</p>
      <p v-if="lastRestore.canceled" class="muted">恢复已取消，已完成的部分仍然生效。</p>
      <p v-if="lastRestore.errors?.length" class="tiny muted">
        {{ lastRestore.errors.join("；") }}
      </p>
    </div>

    <div v-if="loading" class="empty-state compact">正在加载备份...</div>
    <div v-else-if="!sortedBackups.length" class="empty-state compact">
      <History :size="22" />
      <p>还没有备份。</p>
      <p class="muted">执行系统维护操作时会自动创建备份，之后可在这里恢复。</p>
    </div>
    <div v-else class="table-wrap">
      <table class="data-table backup-table">
        <thead>
          <tr>
            <th>时间</th>
            <th>模块</th>
            <th>条目</th>
            <th>说明</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="backup in sortedBackups" :key="backup.id">
            <td class="nowrap">{{ formatDate(backup.createdAt) }}</td>
            <td class="nowrap">{{ moduleLabel(backup.moduleId) }}</td>
            <td class="nowrap">{{ formatCount(backup.items) }} 项</td>
            <td class="desc-cell" :title="backup.description">
              {{ backup.description || "—" }}
            </td>
            <td class="row-actions">
              <button class="btn small ghost" :disabled="busy" @click="requestRestore(backup)">
                <RotateCcw :size="14" /> 恢复
              </button>
              <button
                class="btn small ghost"
                :disabled="!backup.dir"
                :title="backup.dir || '该备份没有可用的目录'"
                @click="openDir(backup)"
              >
                <FolderOpen :size="14" /> 目录
              </button>
              <button class="btn small ghost" :disabled="busy" @click="requestDelete(backup)">
                <Trash2 :size="14" /> 删除
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <ConfirmDialog
      :open="pending !== null"
      title="确认恢复备份"
      confirm-text="确认恢复"
      :busy="restoring"
      @cancel="cancelRestore"
      @confirm="confirmRestore"
    >
      <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
      <div v-if="pending" class="restore-summary">
        <p>
          <strong>{{ moduleLabel(pending.moduleId) }}</strong> ·
          {{ formatDate(pending.createdAt) }} · {{ formatCount(pending.items) }} 项
        </p>
        <p class="muted">{{ pending.description || "无说明" }}</p>
      </div>
      <p class="banner danger">
        恢复会把备份中的注册表项、启动项或文件写回系统，并可能覆盖当前状态。恢复前请确认这些更改仍然是你需要的。
      </p>
      <p class="muted">恢复不会先为当前状态再创建备份，请谨慎操作。</p>
    </ConfirmDialog>

    <ConfirmDialog
      :open="pendingDelete !== null"
      title="确认删除备份"
      confirm-text="确认删除"
      :busy="deleting"
      @cancel="cancelDelete"
      @confirm="confirmDelete"
    >
      <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
      <p v-if="pendingDelete">
        将删除 <strong>{{ moduleLabel(pendingDelete.moduleId) }}</strong> ·
        {{ formatDate(pendingDelete.createdAt) }} 的备份（{{ formatCount(pendingDelete.items) }} 项）。
      </p>
      <p class="banner danger">
        备份目录及其中的文件会被永久删除，删除后无法再用它恢复注册表项、启动项或文件。
      </p>
      <p class="muted">删除不会改变系统当前状态，只会移除恢复所需的备份文件。</p>
    </ConfirmDialog>
  </div>
</template>

<style scoped>
.backups-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 12px;
}
.backups-head p {
  margin: 4px 0 0;
  font-size: 12px;
}
.table-wrap {
  overflow-x: auto;
}
.backup-table th,
.backup-table td {
  padding: 9px 10px;
}
.nowrap {
  white-space: nowrap;
}
.desc-cell {
  max-width: 320px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.row-actions {
  text-align: right;
  white-space: nowrap;
}
.row-actions .btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.row-actions .btn + .btn {
  margin-left: 6px;
}
.empty-state.compact {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  padding: 28px 12px;
}
.empty-state.compact p {
  margin: 0;
}
.restore-summary p {
  margin: 0 0 6px;
}
</style>
