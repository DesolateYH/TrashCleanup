package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trashcleanup/internal/cleaner"
	"trashcleanup/internal/config"
	"trashcleanup/internal/safety"
	"trashcleanup/internal/winutil"
)

func TestNormalizeCustomRulesAssignsUniqueIDs(t *testing.T) {
	rules := normalizeCustomRules([]config.CustomRule{
		{Name: " 第一个 ", Paths: []string{"D:\\Cache"}},
		{Name: "第二个", Paths: []string{"D:\\Cache2"}},
		{ID: "user.1", Name: "保留", Paths: []string{"D:\\Cache3"}},
	})
	if len(rules) != 3 {
		t.Fatalf("got %d rules", len(rules))
	}
	if rules[0].Name != "第一个" || rules[1].Name != "第二个" {
		t.Fatalf("names not trimmed: %+v", rules)
	}
	if !strings.HasPrefix(rules[0].ID, "user.") || !strings.HasPrefix(rules[1].ID, "user.") {
		t.Fatalf("missing generated IDs: %+v", rules)
	}
	if rules[0].ID == rules[1].ID {
		t.Fatal("generated IDs must be unique")
	}
	if rules[2].ID != "user.1" {
		t.Fatalf("existing ID should be preserved, got %q", rules[2].ID)
	}
}

func TestBuildWarnings(t *testing.T) {
	rules := []cleaner.Rule{{ID: "admin", Name: "管理员项", RequiresAdmin: true, Enabled: true}}
	warnings := buildWarnings(false, rules, []string{"chrome.exe"})
	if len(warnings) != 2 {
		t.Fatalf("got %d warnings: %v", len(warnings), warnings)
	}
	joined := strings.Join(warnings, "|")
	if !strings.Contains(joined, "chrome.exe") || !strings.Contains(joined, "管理员") {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if got := buildWarnings(true, rules, nil); len(got) != 0 {
		t.Fatalf("admin should not get privilege warning: %v", got)
	}
}

func TestSessionAllowList(t *testing.T) {
	app := NewApp()
	path := `C:\Temp\movie.mp4`
	app.addSessionPaths([]string{path})
	if !app.sessionAllows(path, time.Now()) {
		t.Fatal("recently scanned file should be allowed")
	}
	if app.sessionAllows(path, time.Now().Add(2*time.Hour)) {
		t.Fatal("expired file should not be allowed")
	}
	if app.sessionAllows(`C:\Temp\other.mp4`, time.Now()) {
		t.Fatal("unknown file should not be allowed")
	}
}

func newDeleteTestApp(t *testing.T) *App {
	t.Helper()
	app := NewApp()
	app.ctx = context.Background()
	app.policy = safety.NewPolicy()
	app.cfg = config.Default()
	return app
}

func writeTestFile(t *testing.T, path string) int64 {
	t.Helper()
	data := []byte("test-data")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return int64(len(data))
}

func TestDeleteFilesDeletesScannedTempFile(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "scanned.tmp")
	size := writeTestFile(t, path)
	app.addSessionPaths([]string{path})

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 1 || report.FreedBytes != size {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("scanned file should be deleted, stat err = %v", err)
	}
}

func TestDeleteFilesDefaultsToRecycle(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "scanned.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	called := false
	app.recycleFn = func(paths []string) (winutil.RecycleResult, error) {
		called = true
		return winutil.RecycleResult{Recycled: len(paths)}, nil
	}
	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if !called || report.DeletedFiles != 1 {
		t.Fatalf("default delete must recycle: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("fake recycle must not remove the file")
	}
}

func TestDeleteFilesRecycleErrorKeepsFileAndSession(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "recycle-error.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	app.recycleFn = func(paths []string) (winutil.RecycleResult, error) {
		return winutil.RecycleResult{Skipped: paths, Errors: []string{"recycle failed"}},
			errors.New("recycle failed")
	}

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.FreedBytes != 0 {
		t.Fatalf("failed recycle must not count as deleted: %+v", report)
	}
	if report.SkippedCount != 1 || len(report.Skipped) != 1 {
		t.Fatalf("failed recycle must be reported as skipped: %+v", report)
	}
	if len(report.Errors) == 0 || !strings.Contains(strings.Join(report.Errors, "|"), "recycle failed") {
		t.Fatalf("failed recycle must be reported as an error: %+v", report.Errors)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file must be kept after a failed recycle: %v", err)
	}
	canonical, err := safety.CanonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if !app.sessionAllows(canonical, time.Now()) {
		t.Fatal("session entry must be kept after a failed recycle")
	}
}

// TestDeleteFilesRecycleRefusalKeepsFile covers a native recycle that reports
// failure through RecycleResult without returning an error.
func TestDeleteFilesRecycleRefusalKeepsFile(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "not-recyclable.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	app.recycleFn = func(paths []string) (winutil.RecycleResult, error) {
		return winutil.RecycleResult{Skipped: paths, Errors: []string{"shell cannot recycle"}}, nil
	}

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.SkippedCount != 1 {
		t.Fatalf("refused recycle must be skipped: %+v", report)
	}
	if len(report.Errors) == 0 {
		t.Fatalf("refused recycle must populate Errors: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file must be kept after a refused recycle: %v", err)
	}
}

func TestDeleteFilesPermanentBypassesRecycle(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "permanent.tmp")
	size := writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	app.recycleFn = func([]string) (winutil.RecycleResult, error) {
		t.Fatal("Permanent=true must not call the recycle operation")
		return winutil.RecycleResult{}, nil
	}

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 1 || report.FreedBytes != size {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("permanent delete must remove the file, stat err = %v", err)
	}
}

func TestDeleteFilesRejectsUnscannedFile(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "unscanned.tmp")
	writeTestFile(t, path)

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.SkippedCount == 0 {
		t.Fatalf("unscanned file must be skipped: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("unscanned file must remain: %v", err)
	}
}

func TestDeleteFilesRejectsExpiredSessionEntry(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "expired.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	canonical, err := safety.CanonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	app.mu.Lock()
	app.fileSession[canonical] = time.Now().Add(-2 * time.Hour)
	app.mu.Unlock()

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.SkippedCount == 0 {
		t.Fatalf("expired session entry must be skipped: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expired file must remain: %v", err)
	}
}

func TestDeleteFilesRejectsExcludedFile(t *testing.T) {
	app := newDeleteTestApp(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "excluded.tmp")
	writeTestFile(t, path)
	app.addSessionPaths([]string{path})
	// DeleteFiles compares against canonical paths; build the exclusion from
	// the canonical directory so a short-name temp root cannot mask the check.
	canonicalDir, err := safety.CanonicalPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.mu.Lock()
	app.cfg.Exclusions = []string{canonicalDir + string(filepath.Separator)}
	app.mu.Unlock()

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 0 || report.SkippedCount == 0 {
		t.Fatalf("excluded file must be skipped: %+v", report)
	}
	if len(report.Skipped) == 0 || report.Skipped[0].Reason != "排除项" {
		t.Fatalf("exclusion should be reported as the reason: %+v", report.Skipped)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("excluded file must remain: %v", err)
	}
}

func TestDeleteFilesDeduplicatesInputPaths(t *testing.T) {
	app := newDeleteTestApp(t)
	path := filepath.Join(t.TempDir(), "duplicate-input.tmp")
	size := writeTestFile(t, path)
	app.addSessionPaths([]string{path})

	report, err := app.DeleteFiles(FileDeleteRequest{Paths: []string{path, path, path}, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.DeletedFiles != 1 || report.FreedBytes != size || report.SkippedCount != 0 {
		t.Fatalf("duplicate input must delete once: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file should be deleted, stat err = %v", err)
	}
}

func TestValidateCustomRulesLockedRejectsProtectedPath(t *testing.T) {
	app := newDeleteTestApp(t)
	protected := os.Getenv("WINDIR")
	if protected == "" {
		protected = `C:\Windows`
	}
	cfg := config.Default()
	cfg.CustomRules = []config.CustomRule{{
		ID: "user.1", Name: "系统目录", Paths: []string{protected},
		Include: []string{"**/*"}, DeleteMode: "contents", Risk: "medium", Enabled: true,
	}}
	if err := app.validateCustomRulesLocked(cfg); err == nil {
		t.Fatalf("custom rule rooted at protected path %q must be rejected", protected)
	}
}
