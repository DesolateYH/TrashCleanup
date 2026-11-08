package cleaner

type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
)

type RuleAction string

const (
	ActionDelete          RuleAction = "delete"
	ActionEmptyRecycleBin RuleAction = "emptyRecycleBin"
)

type DeleteMode string

const (
	DeleteContents DeleteMode = "contents"
	DeleteFiles    DeleteMode = "files"
)

var CategoryOrder = []string{"system", "browser", "app"}

var CategoryNames = map[string]string{
	"system":  "系统垃圾",
	"browser": "浏览器缓存",
	"app":     "应用缓存",
}

type Rule struct {
	ID               string     `json:"id"`
	Category         string     `json:"category"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	Action           RuleAction `json:"action"`
	Paths            []string   `json:"paths"`
	Include          []string   `json:"include"`
	Exclude          []string   `json:"exclude"`
	DeleteMode       DeleteMode `json:"deleteMode"`
	RequiresAdmin    bool       `json:"requiresAdmin"`
	Risk             RiskLevel  `json:"risk"`
	EnabledByDefault bool       `json:"enabledByDefault"`
	Builtin          bool       `json:"builtin"`
	Enabled          bool       `json:"enabled"`
}

type Entry struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Files int64  `json:"files"`
	IsDir bool   `json:"isDir"`
}

type RuleResult struct {
	RuleID            string     `json:"ruleId"`
	Category          string     `json:"category"`
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	Action            RuleAction `json:"action"`
	Risk              RiskLevel  `json:"risk"`
	RequiresAdmin     bool       `json:"requiresAdmin"`
	RuleEnabled       bool       `json:"ruleEnabled"`
	Available         bool       `json:"available"`
	UnavailableReason string     `json:"unavailableReason"`
	Bytes             int64      `json:"bytes"`
	Files             int64      `json:"files"`
	Skipped           int64      `json:"skipped"`
	Entries           []Entry    `json:"entries"`
	Errors            []string   `json:"errors"`
}

type CategoryResult struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Bytes int64        `json:"bytes"`
	Files int64        `json:"files"`
	Rules []RuleResult `json:"rules"`
}

type ScanResult struct {
	TaskID        string           `json:"taskId"`
	Categories    []CategoryResult `json:"categories"`
	TotalBytes    int64            `json:"totalBytes"`
	TotalFiles    int64            `json:"totalFiles"`
	AdminRequired bool             `json:"adminRequired"`
	Warnings      []string         `json:"warnings"`
	Errors        []string         `json:"errors"`
	Canceled      bool             `json:"canceled"`
	DurationMS    int64            `json:"durationMs"`
}

type Progress struct {
	TaskID       string `json:"taskId"`
	Category     string `json:"category"`
	RuleID       string `json:"ruleId"`
	ScannedFiles int64  `json:"scannedFiles"`
	ScannedBytes int64  `json:"scannedBytes"`
	CurrentPath  string `json:"currentPath"`
}

type ScanOptions struct {
	Categories []string
	IsAdmin    bool
	Exclusions []string
}

type SkippedItem struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Bytes  int64  `json:"bytes"`
}

type CleanReport struct {
	TaskID         string        `json:"taskId"`
	FreedBytes     int64         `json:"freedBytes"`
	DeletedFiles   int64         `json:"deletedFiles"`
	DeletedEntries int64         `json:"deletedEntries"`
	SkippedCount   int64         `json:"skippedCount"`
	Skipped        []SkippedItem `json:"skipped"`
	Errors         []string      `json:"errors"`
	Canceled       bool          `json:"canceled"`
	DurationMS     int64         `json:"durationMs"`
}

type CleanOptions struct {
	IsAdmin    bool
	Exclusions []string
}

type RecycleBinInfo struct {
	Bytes int64 `json:"bytes"`
	Items int64 `json:"items"`
}

const (
	maxReportErrors  = 20
	maxSkippedDetail = 200
)

func appendError(errors []string, err error) []string {
	if err == nil || len(errors) >= maxReportErrors {
		return errors
	}
	return append(errors, err.Error())
}

func appendSkipped(report *CleanReport, path, reason string, bytes int64) {
	report.SkippedCount++
	if len(report.Skipped) < maxSkippedDetail {
		report.Skipped = append(report.Skipped, SkippedItem{Path: path, Reason: reason, Bytes: bytes})
	}
}
