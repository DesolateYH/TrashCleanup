<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { FolderOpen, Plus, ShieldAlert, ShieldCheck, Trash2 } from "lucide-vue-next";
import { OpenLogFolder } from "../../wailsjs/go/main/App";
import type { cleaner, config } from "../../wailsjs/go/models";
import BackupsPanel from "../components/BackupsPanel.vue";
import { useAppStore } from "../stores/app";
import { useMaintenanceStore } from "../stores/maintenance";

const store = useAppStore();
const maintenanceStore = useMaintenanceStore();
const theme = ref("system");
const largeThreshold = ref(100);
const duplicateMin = ref(1);
const logRetention = ref(7);
const backupRetention = ref(30);
const oldInstallerDays = ref(90);
const fileDeleteMode = ref("recycle");
const includeMicrosoftTasks = ref(false);
const registryPrompt = ref(true);
const exclusionsText = ref("");
const disabled = ref<Set<string>>(new Set());
const enabledOverrides = ref<Set<string>>(new Set());
const customRules = ref<config.CustomRule[]>([]);
const newPath = ref("");
const newName = ref("");
const saving = ref(false);
const message = ref("");
const errorMessage = ref("");
const elevateError = ref("");

const categoryNames: Record<string, string> = {
  system: "系统垃圾",
  browser: "浏览器缓存",
  app: "应用缓存",
};

const builtinRules = computed(() => store.rules.filter((rule) => rule.builtin));
const configLoaded = computed(() => store.config !== null);
const groupedRules = computed(() =>
  ["system", "browser", "app"]
    .map((id) => ({
      id,
      name: categoryNames[id] ?? id,
      rules: builtinRules.value.filter((rule) => rule.category === id),
    }))
    .filter((group) => group.rules.length > 0),
);

function syncFromConfig() {
  const cfg = store.config;
  if (!cfg) return;
  theme.value = cfg.theme;
  largeThreshold.value = cfg.largeFileThresholdMB;
  duplicateMin.value = cfg.duplicateMinSizeMB;
  logRetention.value = cfg.logRetentionDays;
  backupRetention.value = Number(cfg.backupRetentionDays) || 30;
  oldInstallerDays.value = Number(cfg.oldInstallerDays) || 90;
  fileDeleteMode.value = cfg.fileDeleteMode === "permanent" ? "permanent" : "recycle";
  includeMicrosoftTasks.value = cfg.includeMicrosoftTasks === true;
  registryPrompt.value = cfg.registryRestorePointPrompt !== false;
  exclusionsText.value = (cfg.exclusions ?? []).join("\n");
  disabled.value = new Set(cfg.disabledRules ?? []);
  enabledOverrides.value = new Set(cfg.enabledRules ?? []);
  customRules.value = (cfg.customRules ?? []).map((rule) => {
    const paths = [...(rule.paths ?? [])];
    if (paths.length === 0) paths.push("");
    return {
      ...rule,
      paths,
      include: [...(rule.include ?? [])],
      exclude: [...(rule.exclude ?? [])],
    } as config.CustomRule;
  });
}

watch(() => store.config, syncFromConfig, { immediate: true });

function isRuleEnabled(rule: cleaner.Rule) {
  return (
    !disabled.value.has(rule.id) &&
    (rule.enabledByDefault || enabledOverrides.value.has(rule.id))
  );
}

function toggleRule(rule: cleaner.Rule) {
  const nextDisabled = new Set(disabled.value);
  const nextEnabled = new Set(enabledOverrides.value);
  if (isRuleEnabled(rule)) {
    nextDisabled.add(rule.id);
    nextEnabled.delete(rule.id);
  } else {
    nextDisabled.delete(rule.id);
    if (!rule.enabledByDefault) {
      nextEnabled.add(rule.id);
    }
  }
  disabled.value = nextDisabled;
  enabledOverrides.value = nextEnabled;
}

function riskLabel(risk: string) {
  if (risk === "high") return "高风险";
  if (risk === "medium") return "中风险";
  return "低风险";
}

function addCustomRule() {
  message.value = "";
  errorMessage.value = "";
  const path = newPath.value.trim();
  if (!path) {
    errorMessage.value = "请填写自定义目录路径";
    return;
  }
  customRules.value = [
    ...customRules.value,
    {
      id: "",
      name: newName.value.trim() || "自定义目录",
      paths: [path],
      include: ["**/*"],
      exclude: [],
      deleteMode: "contents",
      risk: "medium",
      enabled: true,
    } as config.CustomRule,
  ];
  newPath.value = "";
  newName.value = "";
}

function removeCustomRule(index: number) {
  customRules.value = customRules.value.filter((_, itemIndex) => itemIndex !== index);
}

async function save() {
  message.value = "";
  errorMessage.value = "";
  if (!store.config) {
    errorMessage.value = "配置尚未加载，无法保存";
    return;
  }
  saving.value = true;
  try {
    const saved = await store.saveConfig({
      theme: theme.value,
      disabledRules: Array.from(disabled.value),
      enabledRules: Array.from(enabledOverrides.value),
      customRules: customRules.value.map((rule) => ({
        ...rule,
        paths: [...rule.paths],
        include: [...rule.include],
        exclude: [...rule.exclude],
      })),
      exclusions: exclusionsText.value
        .split(/\r?\n/)
        .map((line) => line.trim())
        .filter(Boolean),
      largeFileThresholdMB: Number(largeThreshold.value) || 100,
      duplicateMinSizeMB: Number(duplicateMin.value) || 1,
      logRetentionDays: Number(logRetention.value) || 7,
      backupRetentionDays: Math.max(1, Math.floor(Number(backupRetention.value) || 30)),
      oldInstallerDays: Math.max(1, Math.floor(Number(oldInstallerDays.value) || 90)),
      fileDeleteMode: fileDeleteMode.value === "permanent" ? "permanent" : "recycle",
      includeMicrosoftTasks: includeMicrosoftTasks.value,
      registryRestorePointPrompt: registryPrompt.value,
    });
    if (!saved) {
      errorMessage.value = "配置尚未加载，无法保存";
      return;
    }
    // Keep the startup page's session toggle in sync with the saved default.
    maintenanceStore.startupIncludeMicrosoftTasks = includeMicrosoftTasks.value;
    syncFromConfig();
    message.value = "设置已保存";
  } catch (error) {
    errorMessage.value = String(error);
  } finally {
    saving.value = false;
  }
}

async function openLogs() {
  errorMessage.value = "";
  try {
    await OpenLogFolder();
  } catch (error) {
    errorMessage.value = String(error);
  }
}

async function elevate() {
  elevateError.value = "";
  try {
    await store.elevate();
  } catch (error) {
    elevateError.value = String(error);
  }
}
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>设置</h1>
        <p class="muted">管理主题、清理规则、自定义目录与扫描参数</p>
      </div>
      <button class="btn primary" :disabled="saving || !configLoaded" @click="save">
        {{ saving ? "保存中..." : "保存设置" }}
      </button>
    </header>

    <div v-if="message" class="banner">{{ message }}</div>
    <div v-if="errorMessage" class="banner danger">{{ errorMessage }}</div>
    <div v-if="!configLoaded" class="banner warning">配置尚未加载，暂时无法保存设置</div>

    <div class="settings">
      <section class="settings-section">
        <h2>外观</h2>
        <div class="settings-row">
          <div>
            <strong>主题</strong>
            <p class="muted">跟随系统或固定浅色/深色</p>
          </div>
          <label class="field">
            <select v-model="theme">
              <option value="system">跟随系统</option>
              <option value="light">浅色</option>
              <option value="dark">深色</option>
            </select>
          </label>
        </div>
      </section>

      <section class="settings-section">
        <h2>内置清理规则</h2>
        <div v-for="group in groupedRules" :key="group.id" class="rule-group">
          <p class="nav-title">{{ group.name }}</p>
          <div v-for="rule in group.rules" :key="rule.id" class="rule-toggle">
            <input
              type="checkbox"
              :checked="isRuleEnabled(rule)"
              :aria-label="rule.name"
              @change="toggleRule(rule)"
            />
            <div>
              <strong>{{ rule.name }}</strong>
              <span class="badge">{{ riskLabel(rule.risk) }}</span>
              <span v-if="rule.requiresAdmin" class="badge admin">需管理员</span>
              <p class="muted">{{ rule.description }}</p>
            </div>
            <span class="muted">{{ rule.enabledByDefault ? "默认启用" : "默认关闭" }}</span>
          </div>
        </div>
        <p class="hint">中高风险规则建议保持默认关闭；开启前请确认其影响。</p>
      </section>

      <section class="settings-section">
        <h2>自定义清理目录</h2>
        <div v-if="!customRules.length" class="muted">还没有自定义目录。</div>
        <div v-for="(rule, index) in customRules" :key="rule.id + index" class="custom-rule">
          <input v-model="rule.name" type="text" placeholder="名称" />
          <input v-model="rule.paths[0]" type="text" placeholder="D:\Cache\Temp" />
          <label class="select-all">
            <input v-model="rule.enabled" type="checkbox" /> 启用
          </label>
          <button class="btn small ghost" @click="removeCustomRule(index)">
            <Trash2 :size="14" /> 删除
          </button>
        </div>
        <div class="add-rule">
          <input v-model="newName" type="text" placeholder="名称（可选）" />
          <input v-model="newPath" type="text" placeholder="目录路径，如 D:\Cache\Temp" />
          <button class="btn ghost" @click="addCustomRule"><Plus :size="15" /> 添加</button>
        </div>
        <p class="hint">
          支持环境变量（如 %TEMP%）。自定义目录不能位于 Windows、Program Files、
          ProgramData 等受保护目录内。
        </p>
      </section>

      <section class="settings-section">
        <h2>排除项</h2>
        <label class="field">
          <span>每行一个路径或通配符（末尾分隔符会自动忽略），扫描、清理与大文件/重复文件扫描都会跳过</span>
          <textarea v-model="exclusionsText" rows="5" placeholder="%USERPROFILE%\Downloads\keep&#10;D:\Projects\important"></textarea>
        </label>
      </section>

      <section class="settings-section">
        <h2>扫描参数</h2>
        <div class="settings-row">
          <div><strong>大文件阈值</strong><p class="muted">只列出大于该大小的文件</p></div>
          <label class="field">
            <input v-model.number="largeThreshold" type="number" min="1" />
            <span>MB</span>
          </label>
        </div>
        <div class="settings-row">
          <div><strong>重复文件最小大小</strong><p class="muted">小于该大小的文件不参与重复检测</p></div>
          <label class="field">
            <input v-model.number="duplicateMin" type="number" min="1" />
            <span>MB</span>
          </label>
        </div>
        <div class="settings-row">
          <div><strong>日志保留天数</strong><p class="muted">超过天数的清理日志自动删除</p></div>
          <label class="field">
            <input v-model.number="logRetention" type="number" min="1" />
            <span>天</span>
          </label>
        </div>
      </section>

      <section class="settings-section">
        <h2>备份与恢复</h2>
        <BackupsPanel />
        <div class="settings-divider"></div>
        <h3 class="settings-subtitle">备份与删除策略</h3>
        <div class="settings-row">
          <div>
            <strong>备份保留天数</strong>
            <p class="muted">超过该天数的维护备份会在应用启动或保存设置时自动清理</p>
          </div>
          <label class="field">
            <input v-model.number="backupRetention" type="number" min="1" />
            <span>天</span>
          </label>
        </div>
        <div class="settings-row">
          <div>
            <strong>旧安装包天数</strong>
            <p class="muted">只列出修改时间早于该天数的安装包</p>
          </div>
          <label class="field">
            <input v-model.number="oldInstallerDays" type="number" min="1" />
            <span>天</span>
          </label>
        </div>
        <div class="settings-row">
          <div>
            <strong>文件删除模式</strong>
            <p class="muted">
              默认移到回收站；选择永久删除后，大文件与重复文件页面会默认勾选永久删除，仍可在每次操作前修改
            </p>
          </div>
          <label class="field">
            <select v-model="fileDeleteMode">
              <option value="recycle">回收站（推荐）</option>
              <option value="permanent">永久删除（高级）</option>
            </select>
          </label>
        </div>
        <p v-if="fileDeleteMode === 'permanent'" class="banner warning">
          永久删除不会进入回收站，删除后无法恢复。大文件与重复文件页面仍会在每次操作前显示该选项并需要确认。
        </p>
        <div class="settings-row">
          <div>
            <strong>包含 Microsoft 计划任务</strong>
            <p class="muted">作为启动项扫描的默认选项；关闭后只扫描用户与第三方任务</p>
          </div>
          <label class="select-all">
            <input v-model="includeMicrosoftTasks" type="checkbox" />
            {{ includeMicrosoftTasks ? "已包含" : "不包含" }}
          </label>
        </div>
        <div class="settings-row">
          <div>
            <strong>注册表修复前提示创建还原点</strong>
            <p class="muted">在注册表修复确认框中提醒先创建系统还原点；应用不会自动创建还原点</p>
          </div>
          <label class="select-all">
            <input v-model="registryPrompt" type="checkbox" />
            {{ registryPrompt ? "已开启" : "已关闭" }}
          </label>
        </div>
      </section>

      <section class="settings-section">
        <h2>权限与日志</h2>
        <div class="settings-row">
          <div>
            <strong>当前权限</strong>
            <p class="muted">
              <template v-if="store.admin"><ShieldCheck :size="14" /> 管理员模式</template>
              <template v-else><ShieldAlert :size="14" /> 普通权限</template>
            </p>
          </div>
          <button v-if="!store.admin" class="btn ghost" @click="elevate">以管理员身份重启</button>
        </div>
        <p v-if="elevateError" class="tiny muted">{{ elevateError }}</p>
        <div class="settings-row">
          <div><strong>清理日志</strong><p class="muted">记录每次删除与跳过原因</p></div>
          <button class="btn ghost" @click="openLogs"><FolderOpen :size="15" /> 打开日志目录</button>
        </div>
      </section>
    </div>

    <div class="settings-actions">
      <button class="btn primary" :disabled="saving || !configLoaded" @click="save">
        {{ saving ? "保存中..." : "保存设置" }}
      </button>
    </div>
  </section>
</template>

<style scoped>
.settings-divider {
  border-top: 1px solid var(--border);
  margin: 18px 0 14px;
}
.settings-subtitle {
  margin: 0 0 2px;
  font-size: 13px;
  font-weight: 600;
  color: var(--muted);
}
</style>
