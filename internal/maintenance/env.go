package maintenance

import (
	"os"
	"path/filepath"
	"time"

	"trashcleanup/internal/config"
	"trashcleanup/internal/safety"
	"trashcleanup/internal/winutil"
)

// Paths holds the well-known Windows paths maintenance modules resolve their
// targets against. Modules must not read global environment variables directly.
type Paths struct {
	UserProfile  string
	AppData      string
	LocalAppData string
	ProgramData  string
	WindowsDir   string
	SystemDrive  string
}

// Env carries the dependencies injected into every maintenance module.
type Env struct {
	Policy       *safety.Policy
	Logger       *config.Logger
	Runner       CommandRunner
	Backups      BackupStore
	Registry     RegistryAccess
	VolumeCaches VolumeCacheStore
	Paths        Paths
	Now          func() time.Time
	IsAdmin      bool
	// Exclusions are the user's global exclusion patterns, applied by modules
	// that walk user-selected directories.
	Exclusions []string
	// Recycle moves files to the Recycle Bin and returns how many succeeded;
	// any error is reported by the caller. It must never permanently delete.
	Recycle func([]string) (int, error)
	// Optional platform hooks wired by the task that implements each module.
	ResolveShortcut    func(string) (string, error)
	MsiProductState    func(string) (bool, error)
	RemoveRestorePoint func(uint32) error
}

// NewEnv builds an Env with the core dependencies wired. Registry defaults to
// the Windows registry implementation, VolumeCaches to the Windows registry
// store, ResolveShortcut to the WScript.Shell resolver, and Recycle to
// winutil.RecyclePaths, returning only the success count.
func NewEnv(policy *safety.Policy, logger *config.Logger, runner CommandRunner, backups BackupStore, paths Paths, isAdmin bool) *Env {
	return &Env{
		Policy:             policy,
		Logger:             logger,
		Runner:             runner,
		Backups:            backups,
		Registry:           NewWindowsRegistry(),
		VolumeCaches:       NewWindowsVolumeCacheStore(),
		Paths:              paths,
		Now:                time.Now,
		IsAdmin:            isAdmin,
		ResolveShortcut:    winutil.ResolveShortcut,
		MsiProductState:    winutil.MsiProductInstalled,
		RemoveRestorePoint: winutil.RemoveRestorePoint,
		Recycle: func(paths []string) (int, error) {
			result, err := winutil.RecyclePaths(paths)
			if err != nil {
				return 0, err
			}
			return result.Recycled, nil
		},
	}
}

// DefaultPaths resolves the well-known Windows paths from environment variables,
// falling back to sensible derivations when they are missing.
func DefaultPaths() Paths {
	systemDrive := firstNonEmpty(os.Getenv("SystemDrive"), "C:")

	userProfile := firstNonEmpty(os.Getenv("USERPROFILE"), homeDir())
	if userProfile == "" {
		// filepath.Join does not insert a separator after a bare volume name
		// ("C:"), so build the drive-rooted fallback explicitly.
		userProfile = systemDrive + `\` + "Users"
	}

	return Paths{
		UserProfile:  userProfile,
		AppData:      firstNonEmpty(os.Getenv("APPDATA"), filepath.Join(userProfile, "AppData", "Roaming")),
		LocalAppData: firstNonEmpty(os.Getenv("LOCALAPPDATA"), filepath.Join(userProfile, "AppData", "Local")),
		ProgramData:  firstNonEmpty(os.Getenv("ProgramData"), systemDrive+`\`+"ProgramData"),
		WindowsDir:   firstNonEmpty(os.Getenv("WINDIR"), systemDrive+`\`+"Windows"),
		SystemDrive:  systemDrive,
	}
}

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
