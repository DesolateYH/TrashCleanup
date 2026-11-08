<script setup lang="ts">
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
import { Loader2, ScanLine } from "lucide-vue-next";
import type { cleaner } from "../../wailsjs/go/models";
import CategoryCard from "../components/CategoryCard.vue";
import CleanReportCard from "../components/CleanReportCard.vue";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import ScanRing from "../components/ScanRing.vue";
import { useAppStore } from "../stores/app";
import { formatBytes, formatCount } from "../lib/format";

const store = useAppStore();
const router = useRouter();
const selected = ref<Set<string>>(new Set());
const showConfirm = ref(false);
const errorMessage = ref("");
const cleaning = ref(false);

const categories = [
  { id: "system", name: "系统垃圾", description: "临时文件、缩略图缓存、错误报告、回收站等" },
  { id: "browser", name: "浏览器缓存", description: "Chrome、Edge、Firefox 的网页缓存" },
  { id: "app", name: "应用缓存", description: "常用应用与开发工具的缓存目录" },
];

const resultFor = (id: string) => store.scanResult?.categories.find((category) => category.id === id);
const rulesFor = (id: string) =>
  resultFor(id)?.rules.filter((rule) => rule.ruleEnabled && rule.available) ?? [];
const adminRequiredFor = (id: string) =>
  resultFor(id)?.rules.some((rule) => rule.unavailableReason === "requires_admin") ?? false;

const riskRank: Record<string, number> = { low: 0, medium: 1, high: 2 };
const riskFor = (id: string) => {
  const rules = resultFor(id)?.rules ?? [];
  let highest: string | undefined;
  for (const rule of rules) {
    const rank = riskRank[rule.risk];
    if (rank === undefined) continue;
    if (highest === undefined || rank > riskRank[highest]) {
      highest = rule.risk;
    }
  }
  return highest;
};

const selectedRuleResults = computed(() => {
  const rules: cleaner.RuleResult[] = [];
  for (const id of selected.value) {
    rules.push(...rulesFor(id));
  }
  return rules;
});
const selectedRuleIds = computed(() => selectedRuleResults.value.map((rule) => rule.ruleId));
const selectedBytes = computed(() =>
  selectedRuleResults.value.reduce((total, rule) => total + rule.bytes, 0),
);
const includesRecycleBin = computed(() =>
  selectedRuleResults.value.some((rule) => rule.action === "emptyRecycleBin"),
);
const totalBytes = computed(() => store.scanResult?.totalBytes ?? 0);
const totalFiles = computed(() => store.scanResult?.totalFiles ?? 0);
const warnings = computed(() => store.scanResult?.warnings ?? []);
const scanned = computed(() => store.scanResult !== null);
const heroTitle = computed(() => {
  if (store.scanning) return "正在扫描...";
  if (store.scanResult?.canceled) return "扫描已取消";
  return scanned.value ? "扫描完成" : "还没有扫描";
});

function toggleCategory(id: string) {
  const next = new Set(selected.value);
  if (next.has(id)) {
    next.delete(id);
  } else {
    next.add(id);
  }
  selected.value = next;
}

async function scan() {
  errorMessage.value = "";
  selected.value = new Set();
  try {
    await store.scan([]);
  } catch (error) {
    errorMessage.value = String(error);
  }
}

async function cancel() {
  try {
    await store.cancelScan();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

function requestClean() {
  if (selectedRuleIds.value.length) {
    errorMessage.value = "";
    showConfirm.value = true;
  }
}

async function confirmClean() {
  errorMessage.value = "";
  cleaning.value = true;
  try {
    await store.clean(selectedRuleIds.value);
    showConfirm.value = false;
    selected.value = new Set();
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    cleaning.value = false;
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>垃圾清理</h1>
        <p class="muted">扫描并清理系统、浏览器与应用缓存</p>
      </div>
      <button v-if="!store.scanning" class="btn primary" @click="scan">
        <ScanLine :size="16" /> 扫描
      </button>
      <button v-else class="btn ghost" @click="cancel">
        <Loader2 class="spin" :size="16" /> 取消扫描
      </button>
    </header>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
    <div v-if="store.scanResult?.canceled" class="banner warning">扫描已取消。</div>
    <div v-if="warnings.length" class="banner warning">
      <p v-for="warning in warnings" :key="warning">{{ warning }}</p>
    </div>

    <div class="hero">
      <ScanRing :bytes="totalBytes" :scanning="store.scanning" />
      <div class="hero-copy">
        <h2>{{ heroTitle }}</h2>
        <p v-if="store.scanning && store.progress" class="muted ellipsis">
          {{ store.progress.currentPath || "正在准备..." }}
        </p>
        <p v-else-if="scanned" class="muted">{{ formatCount(totalFiles) }} 个文件可清理</p>
        <p v-else class="muted">点击右上角“扫描”开始检查可清理内容</p>
        <p v-if="store.scanning && store.progress" class="progress-line">
          已扫描 {{ formatCount(store.progress.scannedFiles) }} 个文件 ·
          {{ formatBytes(store.progress.scannedBytes) }}
        </p>
      </div>
    </div>

    <div class="category-grid">
      <CategoryCard
        v-for="category in categories"
        :key="category.id"
        :name="category.name"
        :description="category.description"
        :size="resultFor(category.id)?.bytes"
        :files="resultFor(category.id)?.files"
        :scanned="scanned"
        :checked="selected.has(category.id)"
        :disabled="!rulesFor(category.id).length"
        :admin-required="adminRequiredFor(category.id)"
        :risk="riskFor(category.id)"
        @open="router.push('/category/' + category.id)"
        @toggle="toggleCategory(category.id)"
      />
    </div>

    <CleanReportCard v-if="store.lastReport" :report="store.lastReport" />

    <div v-if="selected.size" class="action-bar">
      <div>
        <strong>已选 {{ selected.size }} 个分类</strong>
        <span class="muted"> · {{ formatBytes(selectedBytes) }}</span>
      </div>
      <button class="btn danger" :disabled="cleaning || !selectedRuleIds.length" @click="requestClean">
        {{ cleaning ? "正在清理..." : "清理选中项" }}
      </button>
    </div>

    <ConfirmDialog
      :open="showConfirm"
      title="确认清理"
      :busy="cleaning"
      @cancel="showConfirm = false"
      @confirm="confirmClean"
    >
      <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
      <p>将永久删除以下内容：</p>
      <ul class="confirm-list">
        <li v-for="category in categories.filter((item) => selected.has(item.id))" :key="category.id">
          <span>{{ category.name }}</span>
          <strong>{{ formatBytes(resultFor(category.id)?.bytes ?? 0) }}</strong>
        </li>
      </ul>
      <p class="muted">共 {{ formatBytes(selectedBytes) }}，操作不可撤销。</p>
      <p v-if="includesRecycleBin" class="banner warning">回收站将被清空，其中的内容无法恢复。</p>
    </ConfirmDialog>
  </section>
</template>
