import { defineStore } from "pinia";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import {
  CancelMaintenance,
  DeleteBackup,
  ExecuteMaintenance,
  GetMaintenanceModules,
  ListBackups,
  PreviewMaintenance,
  RestoreBackup,
  ScanMaintenance,
} from "../../wailsjs/go/main/App";
import type { maintenance } from "../../wailsjs/go/models";
import { useAppStore } from "./app";

// maintenance.Progress is only used as a Wails event payload in Go, so the
// generator does not emit it into wailsjs/go/models. Mirror its JSON shape.
export interface MaintenanceProgress {
  taskId: string;
  moduleId: string;
  phase: string;
  scannedItems: number;
  scannedBytes: number;
  currentItem: string;
  message: string;
  indeterminate: boolean;
}

interface MaintenanceState {
  modules: maintenance.Meta[];
  results: Record<string, maintenance.ModuleResult>;
  scanning: boolean;
  progress: MaintenanceProgress | null;
  lastScan: maintenance.ScanResult | null;
  lastReport: maintenance.Report | null;
  backups: maintenance.Backup[];
  startupIncludeMicrosoftTasks: boolean;
  error: string;
}

let listening = false;
// The config's includeMicrosoftTasks field is the persisted default for the
// startup page. Seed the session state once so the toggle is not overwritten
// after the user changes it on that page.
let startupPreferenceSeeded = false;

export const useMaintenanceStore = defineStore("maintenance", {
  state: (): MaintenanceState => ({
    modules: [],
    results: {},
    scanning: false,
    progress: null,
    lastScan: null,
    lastReport: null,
    backups: [],
    startupIncludeMicrosoftTasks: false,
    error: "",
  }),
  actions: {
    async init() {
      // Register the listeners once for the lifetime of the app; several
      // maintenance pages share this store.
      if (!listening) {
        listening = true;
        EventsOn("maintenance:progress", (payload: MaintenanceProgress) => {
          this.progress = payload;
        });
        EventsOn("maintenance:done", () => {
          this.progress = null;
        });
      }
      this.error = "";
      if (!startupPreferenceSeeded) {
        const app = useAppStore();
        // A deep link can mount a maintenance page before App finished loading
        // the config, so load it here when it is still missing.
        if (!app.config) {
          await app.init();
        }
        if (app.config) {
          this.startupIncludeMicrosoftTasks = app.config.includeMicrosoftTasks === true;
          startupPreferenceSeeded = true;
        }
      }
      try {
        this.modules = (await GetMaintenanceModules()) ?? [];
      } catch (error) {
        this.modules = [];
        this.error = String(error);
      }
    },
    async scan(
      modules: string[] = [],
      roots: string[] = [],
      options: Record<string, string> = {},
      merge = false,
    ) {
      if (this.scanning) return null;
      this.scanning = true;
      this.progress = null;
      if (!merge) {
        this.results = {};
        this.lastScan = null;
      }
      this.error = "";
      try {
        const result = await ScanMaintenance({ modules, roots, options });
        // The file organizer scans one card at a time; keep the other cards'
        // results so switching between them does not discard prior scans.
        const results: Record<string, maintenance.ModuleResult> = merge
          ? { ...this.results }
          : {};
        for (const moduleResult of result.modules ?? []) {
          results[moduleResult.moduleId] = moduleResult;
        }
        this.results = results;
        this.lastScan = result;
        return result;
      } catch (error) {
        this.error = String(error);
        return null;
      } finally {
        this.scanning = false;
        this.progress = null;
      }
    },
    clearResult(moduleId: string) {
      // Drop a module's result without touching the others, so a cancelled
      // per-module scan cannot leave stale rows on screen.
      const results = { ...this.results };
      delete results[moduleId];
      this.results = results;
    },
    async scanStartup(includeMicrosoftTasks: boolean) {
      // Keep the checkbox in sync with the result across page navigations.
      this.startupIncludeMicrosoftTasks = includeMicrosoftTasks;
      return this.scan(["startup.items"], [], {
        includeMicrosoftTasks: includeMicrosoftTasks ? "true" : "false",
      });
    },
    async scanRegistry() {
      return this.scan(["registry.residue"]);
    },
    async cancel() {
      try {
        await CancelMaintenance();
      } catch (error) {
        this.error = String(error);
      }
    },
    async preview(req: maintenance.ExecuteRequest) {
      this.error = "";
      try {
        return await PreviewMaintenance(req);
      } catch (error) {
        this.error = String(error);
        throw error;
      }
    },
    async execute(req: maintenance.ExecuteRequest) {
      this.error = "";
      try {
        // Preview first so a stale session or unsupported request is rejected
        // before anything is changed.
        await PreviewMaintenance(req);
        const report = await ExecuteMaintenance(req);
        this.lastReport = report;
        return report;
      } catch (error) {
        this.error = String(error);
        throw error;
      }
    },
    async refreshBackups() {
      try {
        this.backups = (await ListBackups()) ?? [];
        return this.backups;
      } catch (error) {
        this.error = String(error);
        return [];
      }
    },
    async restoreBackup(id: string) {
      this.error = "";
      try {
        const report = await RestoreBackup(id);
        this.lastReport = report;
        // Keep the panel in sync. A failed list refresh must not turn a
        // successful restore into an error, so it is reported separately.
        try {
          this.backups = (await ListBackups()) ?? [];
        } catch (error) {
          this.error = String(error);
        }
        return report;
      } catch (error) {
        this.error = String(error);
        throw error;
      }
    },
    async deleteBackup(id: string) {
      this.error = "";
      try {
        await DeleteBackup(id);
        // Deletion changes the list; refresh it so the panel never shows a
        // backup that no longer exists.
        try {
          this.backups = (await ListBackups()) ?? [];
        } catch (error) {
          this.error = `备份已删除，但刷新列表失败：${String(error)}`;
        }
      } catch (error) {
        this.error = String(error);
        throw error;
      }
    },
  },
});
