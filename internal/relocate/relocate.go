package relocate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/91dave/claude-sessions/internal/index"
)

type Fix int

const (
	CreateEmpty Fix = iota
	Symlink
	MoveProject
)

type Relocator struct {
	ClaudeDir string
	Alive     func(pid int) bool
	DryRun    bool
}

type Result struct {
	Entry index.Entry
	Notes []string
}

func (r Relocator) Apply(fix Fix, e index.Entry, target string) (Result, error) {
	if fix == CreateEmpty {
		return r.createEmpty(e)
	}
	dir, err := existingFolder(target)
	if err != nil {
		return Result{}, err
	}
	if fix == Symlink {
		return r.symlink(e, dir)
	}
	return r.moveProject(e, dir)
}

func (r Relocator) createEmpty(e index.Entry) (Result, error) {
	if err := belongsToThisSystem(e.Cwd); err != nil {
		return Result{}, err
	}
	if r.DryRun {
		return repaired(e, "would create "+e.Cwd), nil
	}
	if err := os.MkdirAll(e.Cwd, 0o755); err != nil {
		return Result{}, err
	}
	return repaired(e), nil
}

func (r Relocator) symlink(e index.Entry, target string) (Result, error) {
	if err := belongsToThisSystem(e.Cwd); err != nil {
		return Result{}, err
	}
	link := filepath.Clean(e.Cwd)
	if _, err := os.Lstat(link); err == nil {
		return Result{}, fmt.Errorf("something is already at %s", link)
	}
	if r.DryRun {
		return repaired(e, fmt.Sprintf("would link %s to %s", link, target)), nil
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return Result{}, err
	}
	if err := os.Symlink(target, link); err != nil {
		return Result{}, err
	}
	return repaired(e), nil
}

func repaired(e index.Entry, notes ...string) Result {
	e.FolderMissing = false
	return Result{Entry: e, Notes: notes}
}

func belongsToThisSystem(folder string) error {
	if !filepath.IsAbs(folder) {
		return fmt.Errorf("%s is not a path on this system", folder)
	}
	return nil
}

func existingFolder(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", errors.New("type the path of a folder")
	}
	if typed == "~" || strings.HasPrefix(typed, "~/") || strings.HasPrefix(typed, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		typed = filepath.Join(home, typed[1:])
	}
	dir, err := filepath.Abs(typed)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("no such folder: %s", dir)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a folder: %s", dir)
	}
	return dir, nil
}
