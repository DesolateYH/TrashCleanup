package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	ThemeSystem         = "system"
	ThemeLight          = "light"
	ThemeDark           = "dark"
	FileDeleteRecycle   = "recycle"
	FileDeletePermanent = "permanent"
)

type CustomRule struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Paths      []string `json:"paths"`
	Include    []string `json:"include"`
	Exclude    []string `json:"exclude"`
	DeleteMode string   `json:"deleteMode"`
	Risk       string   `json:"risk"`
	Enabled    bool     `json:"enabled"`
}

type Config struct {
	Version                    int                 `json:"version"`
	Theme                      string              `json:"theme"`
	DisabledRules              []string            `json:"disabledRules"`
	EnabledRules               []string            `json:"enabledRules"`
	CustomRules                []CustomRule        `json:"customRules"`
	Exclusions                 []string            `json:"exclusions"`
	LargeFileThresholdMB       int                 `json:"largeFileThresholdMB"`
	DuplicateMinSizeMB         int                 `json:"duplicateMinSizeMB"`
	LogRetentionDays           int                 `json:"logRetentionDays"`
	MaintenanceDisabled        []string            `json:"maintenanceDisabled"`
	BackupRetentionDays        int                 `json:"backupRetentionDays"`
	OldInstallerDays           int                 `json:"oldInstallerDays"`
	ModuleRoots                map[string][]string `json:"moduleRoots"`
	FileDeleteMode             string              `json:"fileDeleteMode"`
	IncludeMicrosoftTasks      bool                `json:"includeMicrosoftTasks"`
	RegistryRestorePointPrompt bool                `json:"registryRestorePointPrompt"`
}

func Default() Config {
	return Config{
		Version:                    2,
		Theme:                      ThemeSystem,
		DisabledRules:              []string{},
		EnabledRules:               []string{},
		CustomRules:                []CustomRule{},
		Exclusions:                 []string{},
		LargeFileThresholdMB:       100,
		DuplicateMinSizeMB:         1,
		LogRetentionDays:           7,
		MaintenanceDisabled:        []string{},
		BackupRetentionDays:        30,
		OldInstallerDays:           90,
		ModuleRoots:                map[string][]string{},
		FileDeleteMode:             FileDeleteRecycle,
		RegistryRestorePointPrompt: true,
	}
}

func Normalize(cfg Config) Config {
	if cfg.Version <= 0 {
		cfg.Version = 1
	}
	if cfg.Version < 2 {
		cfg.RegistryRestorePointPrompt = true
	}
	cfg.Version = 2
	switch cfg.Theme {
	case ThemeSystem, ThemeLight, ThemeDark:
	default:
		cfg.Theme = ThemeSystem
	}
	if cfg.LargeFileThresholdMB <= 0 {
		cfg.LargeFileThresholdMB = 100
	}
	if cfg.DuplicateMinSizeMB <= 0 {
		cfg.DuplicateMinSizeMB = 1
	}
	if cfg.LogRetentionDays <= 0 {
		cfg.LogRetentionDays = 7
	}
	if cfg.BackupRetentionDays <= 0 {
		cfg.BackupRetentionDays = 30
	}
	if cfg.OldInstallerDays <= 0 {
		cfg.OldInstallerDays = 90
	}
	if cfg.FileDeleteMode == "" {
		cfg.FileDeleteMode = FileDeleteRecycle
	}
	if cfg.ModuleRoots == nil {
		cfg.ModuleRoots = map[string][]string{}
	}
	if cfg.DisabledRules == nil {
		cfg.DisabledRules = []string{}
	}
	if cfg.MaintenanceDisabled == nil {
		cfg.MaintenanceDisabled = []string{}
	}
	if cfg.EnabledRules == nil {
		cfg.EnabledRules = []string{}
	}
	if cfg.CustomRules == nil {
		cfg.CustomRules = []CustomRule{}
	}
	if cfg.Exclusions == nil {
		cfg.Exclusions = []string{}
	}
	// Defense in depth: the matcher normalizes patterns itself, but trim and
	// drop blank lines so saved configuration stays readable and predictable.
	trimmedExclusions := make([]string, 0, len(cfg.Exclusions))
	for _, exclusion := range cfg.Exclusions {
		if trimmed := strings.TrimSpace(exclusion); trimmed != "" {
			trimmedExclusions = append(trimmedExclusions, trimmed)
		}
	}
	cfg.Exclusions = trimmedExclusions
	for i := range cfg.CustomRules {
		r := &cfg.CustomRules[i]
		if r.DeleteMode == "" {
			r.DeleteMode = "contents"
		}
		if r.Risk == "" {
			r.Risk = "medium"
		}
		if r.Include == nil {
			r.Include = []string{"**/*"}
		}
		if r.Exclude == nil {
			r.Exclude = []string{}
		}
	}
	return cfg
}

func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "TrashCleanup"), nil
}

func FilePath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func Load() (Config, error) {
	path, err := FilePath()
	if err != nil {
		return Default(), err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Default(), err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg := Default()
		return cfg, Save(cfg)
	}
	if err != nil {
		return Default(), err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		broken := filepath.Join(filepath.Dir(path), fmt.Sprintf("config.broken-%s.json", time.Now().Format("20060102-150405")))
		if backupErr := os.WriteFile(broken, data, 0o644); backupErr != nil {
			return Default(), fmt.Errorf("配置已损坏且备份失败，未重置原文件: %w", backupErr)
		}
		cfg = Default()
		if saveErr := Save(cfg); saveErr != nil {
			return cfg, saveErr
		}
		return cfg, fmt.Errorf("配置已损坏，已重置（备份：%s）", broken)
	}
	return Normalize(cfg), nil
}

func Save(cfg Config) error {
	cfg = Normalize(cfg)
	path, err := FilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
