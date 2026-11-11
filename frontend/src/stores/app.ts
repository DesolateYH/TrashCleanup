import { defineStore } from "pinia";
import {
  CancelScan,
  CleanJunk,
  GetAdminStatus,
  GetConfig,
  GetConfigWarning,
  GetRules,
  RelaunchElevated,
  SaveConfig,
  ScanJunk,
} from "../../wailsjs/go/main/App";
import type { cleaner, config } from "../../wailsjs/go/models";

// cleaner.Progress is only used as a Wails event payload in Go, so the
// generator does not emit it into wailsjs/go/models. Mirror its JSON shape.
export interface ScanProgress {
  taskId: string;
  category: string;
  ruleId: string;
  scannedFiles: number;
  scannedBytes: number;
  currentPath: string;
}

interface AppState {
  config: config.Config | null;
  rules: cleaner.Rule[];
  admin: boolean;
  warning: string;
  scanning: boolean;
  scanResult: cleaner.ScanResult | null;
  progress: ScanProgress | null;
  cleaning: boolean;
  lastReport: cleaner.CleanReport | null;
}

// Configs written by older versions do not carry the maintenance fields. The
// backend normalizes them on load, but keep the settings bindings usable even
// when a field is missing so the page never shows undefined values.
function normalizeConfig(input: config.Config): config.Config {
  return {
    ...input,
    backupRetentionDays: Number(input.backupRetentionDays) || 30,
    oldInstallerDays: Number(input.oldInstallerDays) || 90,
    fileDeleteMode: input.fileDeleteMode === "permanent" ? "permanent" : "recycle",
    includeMicrosoftTasks: input.includeMicrosoftTasks === true,
    registryRestorePointPrompt: input.registryRestorePointPrompt !== false,
    maintenanceDisabled: input.maintenanceDisabled ?? [],
    moduleRoots: input.moduleRoots ?? {},
  } as config.Config;
}

export const useAppStore = defineStore("app", {
  state: (): AppState => ({
    config: null,
    rules: [],
    admin: false,
    warning: "",
    scanning: false,
    scanResult: null,
    progress: null,
    cleaning: false,
    lastReport: null,
  }),
  actions: {
    async init() {
      try {
        this.warning = await GetConfigWarning();
        this.config = normalizeConfig(await GetConfig());
      } catch (error) {
        this.warning = String(error);
        this.config = null;
      }
      try {
        this.rules = await GetRules();
      } catch (error) {
        this.warning = this.warning ? `${this.warning}；${String(error)}` : String(error);
      }
      try {
        this.admin = await GetAdminStatus();
      } catch {
        this.admin = false;
      }
      this.applyTheme();
    },
    applyTheme() {
      const theme = this.config?.theme ?? "system";
      const prefersDark = window.matchMedia("(prefers-color-scheme: dark)").matches;
      const dark = theme === "dark" || (theme === "system" && prefersDark);
      document.documentElement.dataset.theme = dark ? "dark" : "light";
    },
    async saveConfig(patch: Partial<config.Config>) {
      if (!this.config) return null;
      const next = { ...this.config, ...patch } as config.Config;
      this.config = normalizeConfig(await SaveConfig(next));
      this.rules = await GetRules();
      this.applyTheme();
      return this.config;
    },
    async scan(categories: string[] = []) {
      if (this.scanning) return;
      this.scanning = true;
      this.scanResult = null;
      this.progress = null;
      try {
        this.scanResult = await ScanJunk(categories);
      } finally {
        this.scanning = false;
        this.progress = null;
      }
    },
    async cancelScan() {
      await CancelScan();
    },
    async clean(ruleIds: string[]) {
      this.cleaning = true;
      try {
        this.lastReport = await CleanJunk(ruleIds);
        this.scanResult = null;
        return this.lastReport;
      } finally {
        this.cleaning = false;
      }
    },
    async elevate() {
      await RelaunchElevated();
    },
  },
});
