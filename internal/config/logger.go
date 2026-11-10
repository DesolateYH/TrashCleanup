package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Logger struct {
	dir           string
	retentionDays int
	mu            sync.Mutex
}

func NewLogger(dir string, retentionDays int) (*Logger, error) {
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	if retentionDays <= 0 {
		retentionDays = 7
	}
	return &Logger{dir: logDir, retentionDays: retentionDays}, nil
}

func (l *Logger) SetRetentionDays(days int) {
	if days <= 0 {
		days = 7
	}
	l.mu.Lock()
	l.retentionDays = days
	l.mu.Unlock()
}

func escapeLogField(s string) string {
	replacer := strings.NewReplacer("\t", `\t`, "\n", `\n`, "\r", `\r`)
	return replacer.Replace(s)
}

func (l *Logger) LogClean(ruleID, path string, size int64, result, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := fmt.Sprintf("%s\t%s\t%s\t%d\t%s\t%s\n",
		time.Now().Format(time.RFC3339),
		escapeLogField(ruleID),
		escapeLogField(path),
		size,
		escapeLogField(result),
		escapeLogField(reason),
	)
	name := filepath.Join(l.dir, "clean-"+time.Now().Format("2006-01-02")+".log")
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

func (l *Logger) LogBackup(moduleID, backupID, action, detail string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := fmt.Sprintf("%s\t%s\t%s\t%s\t%s\n",
		time.Now().Format(time.RFC3339),
		escapeLogField(moduleID),
		escapeLogField(backupID),
		escapeLogField(action),
		escapeLogField(detail),
	)
	name := filepath.Join(l.dir, "backup-"+time.Now().Format("2006-01-02")+".log")
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

func (l *Logger) Prune(now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, -l.retentionDays)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		var prefix string
		switch {
		case strings.HasPrefix(entry.Name(), "clean-"):
			prefix = "clean-"
		case strings.HasPrefix(entry.Name(), "backup-"):
			prefix = "backup-"
		default:
			continue
		}
		datePart := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), prefix), ".log")
		date, err := time.ParseInLocation("2006-01-02", datePart, time.Local)
		if err != nil {
			continue
		}
		if date.Before(cutoff) {
			_ = os.Remove(filepath.Join(l.dir, entry.Name()))
		}
	}
	return nil
}
