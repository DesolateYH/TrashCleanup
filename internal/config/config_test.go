package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCreatesDefaultConfig(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Version != 2 {
		t.Fatalf("Version = %d, want 2", cfg.Version)
	}
	if cfg.LargeFileThresholdMB != 100 || cfg.DuplicateMinSizeMB != 1 || cfg.LogRetentionDays != 7 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	path, err := FilePath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file was not created: %v", err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	cfg := Default()
	cfg.Theme = ThemeDark
	cfg.DisabledRules = []string{"system.logs"}
	cfg.CustomRules = []CustomRule{{
		ID: "user.1", Name: "缓存", Paths: []string{`D:\Cache`}, Enabled: true,
	}}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != ThemeDark || len(got.DisabledRules) != 1 || len(got.CustomRules) != 1 {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if got.CustomRules[0].DeleteMode != "contents" || got.CustomRules[0].Risk != "medium" {
		t.Fatalf("custom rule defaults not applied: %+v", got.CustomRules[0])
	}
}

func TestLoadRecoversCorruptConfig(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	path, _ := FilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err == nil || !strings.Contains(err.Error(), "已重置") {
		t.Fatalf("expected reset warning, got %v", err)
	}
	if cfg.Theme != ThemeSystem {
		t.Fatalf("expected default config, got %+v", cfg)
	}
	backups, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "config.broken-*.json"))
	if len(backups) != 1 {
		t.Fatalf("expected one backup, got %d", len(backups))
	}
}

func TestNormalizeFillsInvalidValues(t *testing.T) {
	cfg := Config{Theme: "neon", LargeFileThresholdMB: -1, DuplicateMinSizeMB: 0, LogRetentionDays: 0}
	got := Normalize(cfg)
	if got.Version != 2 || got.Theme != ThemeSystem {
		t.Fatalf("bad header: %+v", got)
	}
	if got.LargeFileThresholdMB != 100 || got.DuplicateMinSizeMB != 1 || got.LogRetentionDays != 7 {
		t.Fatalf("bad numeric defaults: %+v", got)
	}
	if got.DisabledRules == nil || got.EnabledRules == nil || got.CustomRules == nil || got.Exclusions == nil {
		t.Fatalf("slices must be non-nil: %+v", got)
	}
}

func TestNormalizeMaintenanceDefaults(t *testing.T) {
	cfg := Normalize(Config{})
	if cfg.Version != 2 || cfg.BackupRetentionDays != 30 || cfg.OldInstallerDays != 90 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.FileDeleteMode != FileDeleteRecycle || !cfg.RegistryRestorePointPrompt {
		t.Fatalf("unexpected maintenance defaults: %+v", cfg)
	}
	if cfg.ModuleRoots == nil {
		t.Fatal("module roots must be initialized")
	}
}

func TestNormalizePreservesExplicitMaintenanceChoices(t *testing.T) {
	cfg := Normalize(Config{Version: 2, RegistryRestorePointPrompt: false, FileDeleteMode: FileDeletePermanent})
	if cfg.RegistryRestorePointPrompt {
		t.Fatal("explicit false must be preserved")
	}
	if cfg.FileDeleteMode != FileDeletePermanent {
		t.Fatal("explicit delete mode must be preserved")
	}
}
