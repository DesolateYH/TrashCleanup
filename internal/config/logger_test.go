package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoggerWritesCleanLine(t *testing.T) {
	dir := t.TempDir()
	logger, err := NewLogger(dir, 7)
	if err != nil {
		t.Fatal(err)
	}
	logger.LogClean("system.temp.user", `C:\Temp\a.tmp`, 123, "deleted", "")

	logsDir := filepath.Join(dir, "logs")
	files, err := os.ReadDir(logsDir)
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one log file, got %v, err=%v", files, err)
	}
	data, err := os.ReadFile(filepath.Join(logsDir, files[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"system.temp.user", `C:\Temp\a.tmp`, "123", "deleted"} {
		if !strings.Contains(text, want) {
			t.Fatalf("log missing %q: %s", want, text)
		}
	}
}

func TestLoggerEscapesTabsAndNewlines(t *testing.T) {
	dir := t.TempDir()
	logger, _ := NewLogger(dir, 7)
	logger.LogClean("r", "a\tb\nc", 1, "skipped", "line1\nline2")
	files, _ := os.ReadDir(filepath.Join(dir, "logs"))
	data, _ := os.ReadFile(filepath.Join(dir, "logs", files[0].Name()))
	if strings.Count(string(data), "\n") != 1 {
		t.Fatalf("log must be one line: %q", string(data))
	}
	if !strings.Contains(string(data), `a\tb\nc`) {
		t.Fatalf("path was not escaped: %q", string(data))
	}
}

func TestLoggerWritesBackupLine(t *testing.T) {
	dir := t.TempDir()
	logger, err := NewLogger(dir, 7)
	if err != nil {
		t.Fatal(err)
	}
	logger.LogBackup("registry.residue", "b1", "created", "3 items")
	data, err := os.ReadFile(filepath.Join(dir, "logs", "backup-"+time.Now().Format("2006-01-02")+".log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "registry.residue") {
		t.Fatalf("backup log missing module: %q", string(data))
	}
}

func TestLoggerBackupLineFields(t *testing.T) {
	dir := t.TempDir()
	logger, err := NewLogger(dir, 7)
	if err != nil {
		t.Fatal(err)
	}
	logger.LogBackup("registry.residue", "b1", "created", "3 items")
	data, err := os.ReadFile(filepath.Join(dir, "logs", "backup-"+time.Now().Format("2006-01-02")+".log"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimRight(string(data), "\r\n")
	fields := strings.Split(text, "\t")
	if len(fields) != 5 {
		t.Fatalf("backup log must have 5 tab-separated fields, got %d: %q", len(fields), text)
	}
	if _, err := time.Parse(time.RFC3339, fields[0]); err != nil {
		t.Fatalf("backup log field 0 is not RFC3339 time: %q", fields[0])
	}
	if fields[1] != "registry.residue" || fields[2] != "b1" || fields[3] != "created" || fields[4] != "3 items" {
		t.Fatalf("unexpected backup log fields: %q", fields)
	}
}

func TestLoggerPrunesBackupLogs(t *testing.T) {
	dir := t.TempDir()
	logger, _ := NewLogger(dir, 2)
	logsDir := filepath.Join(dir, "logs")
	old := filepath.Join(logsDir, "backup-2020-01-01.log")
	recent := filepath.Join(logsDir, "backup-2026-11-08.log")
	for _, p := range []string{old, recent} {
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := logger.Prune(time.Date(2026, 11, 9, 12, 0, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old backup log should be removed: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatalf("recent backup log should remain: %v", err)
	}
}

func TestLoggerPrunesOldFiles(t *testing.T) {
	dir := t.TempDir()
	logger, _ := NewLogger(dir, 2)
	logsDir := filepath.Join(dir, "logs")
	old := filepath.Join(logsDir, "clean-2020-01-01.log")
	recent := filepath.Join(logsDir, "clean-2026-11-08.log")
	for _, p := range []string{old, recent} {
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := logger.Prune(time.Date(2026, 11, 9, 12, 0, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old log should be removed: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatalf("recent log should remain: %v", err)
	}
}
