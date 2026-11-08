package safety

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Policy struct {
	protectedExact []string
	protectedTrees []string
	neverDelete    []string
	systemRoots    []string
}

func NewPolicy() *Policy {
	p := &Policy{}
	add := func(dst *[]string, raw string) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		expanded, err := ExpandPath(raw)
		if err != nil {
			return
		}
		*dst = append(*dst, expanded)
	}

	win := os.Getenv("WINDIR")
	add(&p.protectedTrees, win)
	add(&p.protectedTrees, os.Getenv("ProgramFiles"))
	add(&p.protectedTrees, os.Getenv("ProgramFiles(x86)"))
	add(&p.protectedTrees, os.Getenv("ProgramData"))
	add(&p.systemRoots, win)
	add(&p.systemRoots, os.Getenv("ProgramFiles"))
	add(&p.systemRoots, os.Getenv("ProgramFiles(x86)"))
	add(&p.systemRoots, os.Getenv("ProgramData"))

	home, _ := os.UserHomeDir()
	add(&p.protectedExact, home)
	for _, sub := range []string{"Desktop", "Documents", "Downloads", "Pictures", "Videos", "Music"} {
		add(&p.protectedExact, filepath.Join(home, sub))
	}
	add(&p.protectedExact, os.Getenv("APPDATA"))
	add(&p.protectedExact, os.Getenv("LOCALAPPDATA"))

	for _, drive := range logicalDriveRoots() {
		add(&p.protectedExact, drive)
		add(&p.systemRoots, filepath.Join(drive, "$Recycle.Bin"))
		add(&p.systemRoots, filepath.Join(drive, "System Volume Information"))
	}

	for _, sub := range []string{"System32", "SysWOW64", "WinSxS", `System32\config`, `System32\drivers`, "Fonts", "assembly"} {
		add(&p.neverDelete, filepath.Join(win, sub))
	}
	sysDrive := os.Getenv("SystemDrive")
	if sysDrive == "" {
		sysDrive = "C:"
	}
	for _, name := range []string{"pagefile.sys", "hiberfil.sys", "swapfile.sys", "bootmgr", "BOOTNXT"} {
		add(&p.neverDelete, sysDrive+`\`+name)
	}
	return p
}

func CanonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func isUnder(parent, child string) bool {
	rel, err := filepath.Rel(strings.ToLower(parent), strings.ToLower(child))
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func isDriveRoot(path string) bool {
	vol := filepath.VolumeName(path)
	if vol == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(path), filepath.Clean(vol+`\`))
}

func (p *Policy) validateNeverDelete(path string) error {
	for _, never := range p.neverDelete {
		if samePath(path, never) || isUnder(never, path) || isUnder(path, never) {
			return fmt.Errorf("路径 %q 属于系统保护范围", path)
		}
	}
	return nil
}

func (p *Policy) ValidateRuleRoot(root string, builtin bool) error {
	canonical, err := CanonicalPath(root)
	if err != nil {
		return err
	}
	if isDriveRoot(canonical) {
		return errors.New("不允许使用驱动器根目录作为清理根目录")
	}
	if err := p.validateNeverDelete(canonical); err != nil {
		return err
	}
	if !builtin {
		for _, tree := range p.protectedTrees {
			if samePath(canonical, tree) || isUnder(tree, canonical) {
				return fmt.Errorf("自定义规则不能位于受保护目录 %q 内", root)
			}
		}
		for _, exact := range p.protectedExact {
			if samePath(canonical, exact) {
				return fmt.Errorf("不允许清理受保护目录 %q", root)
			}
		}
	}
	if reparse, err := IsReparsePoint(canonical); err == nil && reparse {
		return fmt.Errorf("路径 %q 是重解析点/符号链接", root)
	}
	return nil
}

func (p *Policy) ValidateDeleteTarget(target, ruleRoot string) error {
	canonical, err := CanonicalPath(target)
	if err != nil {
		return err
	}
	root, err := CanonicalPath(ruleRoot)
	if err != nil {
		return err
	}
	if samePath(canonical, root) {
		return errors.New("不允许删除规则根目录本身")
	}
	if !isUnder(root, canonical) {
		return fmt.Errorf("目标 %q 不在规则根目录内", target)
	}
	if err := p.validateNeverDelete(canonical); err != nil {
		return err
	}
	if reparse, err := IsReparsePoint(canonical); err == nil && reparse {
		return errors.New("跳过重解析点/符号链接")
	}
	return nil
}

func (p *Policy) ValidateStandaloneFile(path string) error {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return err
	}
	if isDriveRoot(canonical) {
		return errors.New("无效的文件路径")
	}
	for _, tree := range p.protectedTrees {
		if samePath(canonical, tree) || isUnder(tree, canonical) {
			return fmt.Errorf("不允许删除受保护目录 %q 中的文件", tree)
		}
	}
	if err := p.validateNeverDelete(canonical); err != nil {
		return err
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("目标是目录，不能通过文件删除接口删除")
	}
	if reparse, err := IsReparsePoint(canonical); err == nil && reparse {
		return errors.New("跳过重解析点/符号链接")
	}
	return nil
}

func (p *Policy) ValidateExactTarget(path string) error {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return err
	}
	if isDriveRoot(canonical) {
		return errors.New("无效的文件路径")
	}
	if err := p.validateNeverDelete(canonical); err != nil {
		return err
	}
	if reparse, err := IsReparsePoint(canonical); err == nil && reparse {
		return errors.New("跳过重解析点/符号链接")
	}
	return nil
}

func (p *Policy) IsSystemPath(path string) bool {
	canonical, err := CanonicalPath(path)
	if err != nil {
		return false
	}
	for _, root := range p.systemRoots {
		if samePath(canonical, root) || isUnder(root, canonical) {
			return true
		}
	}
	return false
}
