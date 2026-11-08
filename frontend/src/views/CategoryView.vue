<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { ChevronDown, ScanLine, ShieldAlert } from "lucide-vue-next";
import type { cleaner } from "../../wailsjs/go/models";
import CleanReportCard from "../components/CleanReportCard.vue";
import ConfirmDialog from "../components/ConfirmDialog.vue";
import { useAppStore } from "../stores/app";
import { formatBytes, formatCount } from "../lib/format";

const props = defineProps<{ id: string }>();
const store = useAppStore();
const router = useRouter();
const selected = ref<Set<string>>(new Set());
const expanded = ref<Set<string>>(new Set());
const showConfirm = ref(false);
const errorMessage = ref("");
const cleaning = ref(false);

watch(
  () => props.id,
  () => {
    selected.value = new Set();
    expanded.value = new Set();
    showConfirm.value = false;
    errorMessage.value = "";
  },
);

const names: Record<string, string> = {
  system: "系统垃圾",
  browser: "浏览器缓存",
  app: "应用缓存",
};
const categoryName = computed(() => names[props.id] ?? "分类详情");
const category = computed(() =>
  store.scanResult?.categories.find((item) => item.id === props.id),
);
const rules = computed<cleaner.RuleResult[]>(() => category.value?.rules ?? []);
const sortedRules = computed(() =>
  [...rules.value].sort((left, right) => right.bytes - left.bytes),
);
const selectableIds = computed(() =>
  sortedRules.value.filter((rule) => rule.ruleEnabled && rule.available).map((rule) => rule.ruleId),
);
const selectedRules = computed(() =>
  sortedRules.value.filter((rule) => selected.value.has(rule.ruleId)),
);
const selectedBytes = computed(() =>
  selectedRules.value.reduce((total, rule) => total + rule.bytes, 0),
);
const includesRecycleBin = computed(() =>
  selectedRules.value.some((rule) => rule.action === "emptyRecycleBin"),
);
const allSelected = computed(
  () => selectableIds.value.length > 0 && selectableIds.value.every((id) => selected.value.has(id)),
);

function toggleRule(id: string) {
  const next = new Set(selected.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  selected.value = next;
}

function toggleAll() {
  const next = new Set(selected.value);
  if (allSelected.value) {
    for (const id of selectableIds.value) next.delete(id);
  } else {
    for (const id of selectableIds.value) next.add(id);
  }
  selected.value = next;
}

function toggleExpand(id: string) {
  const next = new Set(expanded.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  expanded.value = next;
}

function riskLabel(risk: string) {
  if (risk === "high") return "高风险";
  if (risk === "medium") return "中风险";
  return "低风险";
}

async function rescan() {
  errorMessage.value = "";
  try {
    await store.scan([]);
  } catch (error) {
    errorMessage.value = String(error);
  }
}

async function elevate() {
  errorMessage.value = "";
  try {
    await store.elevate();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

function requestClean() {
  if (!selectedRules.value.length) return;
  errorMessage.value = "";
  showConfirm.value = true;
}

async function confirmClean() {
  errorMessage.value = "";
  cleaning.value = true;
  try {
    await store.clean(selectedRules.value.map((rule) => rule.ruleId));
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
        <h1>{{ categoryName }}</h1>
        <p class="muted">勾选要清理的项目，确认后永久删除</p>
      </div>
      <button class="btn ghost" @click="router.push('/')">返回概览</button>
    </header>

    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>

    <div v-if="rules.some((rule) => rule.unavailableReason === 'requires_admin') && !store.admin" class="banner warning">
      部分项目需要管理员权限。
      <button class="btn small ghost" @click="elevate">以管理员身份重启</button>
    </div>

    <div v-if="!store.scanResult" class="empty-state">
      <p>还没有扫描结果。</p>
      <button class="btn primary" @click="rescan"><ScanLine :size="16" /> 立即扫描</button>
      <CleanReportCard
        v-if="store.lastReport"
        :report="store.lastReport"
        title="上次清理释放"
      />
    </div>

    <template v-else>
      <div class="toolbar">
        <label class="select-all">
          <input type="checkbox" :checked="allSelected" @change="toggleAll" />
          全选可清理项
        </label>
        <span class="muted">
          共 {{ formatBytes(category?.bytes ?? 0) }} · {{ formatCount(category?.files ?? 0) }} 个文件
        </span>
      </div>

      <div v-if="!rules.length" class="empty-state">该分类没有可用规则。</div>

      <div class="rule-list">
        <div
          v-for="rule in sortedRules"
          :key="rule.ruleId"
          class="rule-row"
          :class="{ disabled: !rule.available || !rule.ruleEnabled }"
        >
          <input
            type="checkbox"
            :checked="selected.has(rule.ruleId)"
            :disabled="!rule.available || !rule.ruleEnabled"
            :aria-label="rule.name"
            @change="toggleRule(rule.ruleId)"
          />
          <div class="rule-info">
            <div class="rule-title">
              <strong>{{ rule.name }}</strong>
              <span class="badge" :class="'risk-' + rule.risk">{{ riskLabel(rule.risk) }}</span>
              <span v-if="rule.unavailableReason === 'requires_admin'" class="badge admin">
                <ShieldAlert :size="12" /> 需管理员
              </span>
              <span v-if="!rule.ruleEnabled" class="badge">已禁用</span>
            </div>
            <p class="muted">{{ rule.description }}</p>
            <p v-if="rule.errors.length" class="tiny muted">{{ rule.errors.join("；") }}</p>
          </div>
          <div class="rule-size">
            {{ formatBytes(rule.bytes) }}
            <span class="muted"> · {{ formatCount(rule.files) }} 个文件</span>
          </div>
          <button
            v-if="rule.entries.length"
            class="btn small ghost"
            :aria-expanded="expanded.has(rule.ruleId)"
            @click="toggleExpand(rule.ruleId)"
          >
            详情
            <ChevronDown :size="14" :class="{ rotated: expanded.has(rule.ruleId) }" />
          </button>
          <div v-if="expanded.has(rule.ruleId)" class="entries">
            <div v-for="entry in rule.entries" :key="entry.path" class="entry">
              <span class="entry-path" :title="entry.path">{{ entry.path }}</span>
              <span class="muted">{{ formatBytes(entry.bytes) }} · {{ formatCount(entry.files) }} 个文件</span>
            </div>
          </div>
        </div>
      </div>

      <div v-if="selectedRules.length" class="action-bar">
        <div>
          <strong>已选 {{ selectedRules.length }} 项</strong>
          <span class="muted"> · {{ formatBytes(selectedBytes) }}</span>
        </div>
        <button class="btn danger" :disabled="cleaning" @click="requestClean">
          {{ cleaning ? "正在清理..." : "清理选中项" }}
        </button>
      </div>
    </template>

    <ConfirmDialog
      :open="showConfirm"
      title="确认清理"
      :busy="cleaning"
      @cancel="showConfirm = false"
      @confirm="confirmClean"
    >
      <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
      <p>将永久删除以下规则对应的内容：</p>
      <ul class="confirm-list">
        <li v-for="rule in selectedRules" :key="rule.ruleId">
          <span>{{ rule.name }}</span>
          <strong>{{ formatBytes(rule.bytes) }}</strong>
        </li>
      </ul>
      <p class="muted">共 {{ formatBytes(selectedBytes) }}，操作不可撤销。</p>
      <p v-if="includesRecycleBin" class="banner warning">回收站将被清空，其中的内容无法恢复。</p>
    </ConfirmDialog>
  </section>
</template>
