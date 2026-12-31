package relocate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/91dave/claude-sessions/internal/index"
	"github.com/91dave/claude-sessions/internal/live"
	"github.com/91dave/claude-sessions/internal/transcript"
)

const (
	memoryDir         = "memory"
	transcriptSuffix  = ".jsonl"
	longestPlainName  = 200
	stagingDirPattern = ".moving-*"
)

type move struct {
	source, dest string
	from, to     string
	names        []string
	sessions     int
	memoryStays  []string
}

func (r Relocator) moveProject(e index.Entry, target string) (Result, error) {
	m, err := r.planMove(e, target)
	if err != nil {
		return Result{}, err
	}
	var notes []string
	if r.DryRun {
		notes = append(notes, fmt.Sprintf("would move %d session(s) from %s to %s", m.sessions, m.source, m.dest))
	} else {
		if err := m.copyAcross(); err != nil {
			return Result{}, err
		}
		if err := m.removeOriginals(); err != nil {
			notes = append(notes, "moved, but could not remove the originals: "+err.Error())
		}
	}
	for _, name := range m.memoryStays {
		notes = append(notes, fmt.Sprintf("kept %s, as the new project already has that memory file", filepath.Join(m.source, name)))
	}
	e.Cwd, e.Path = m.to, filepath.Join(m.dest, filepath.Base(e.Path))
	return repaired(e, notes...), nil
}

func (r Relocator) planMove(e index.Entry, target string) (move, error) {
	to, err := filepath.EvalSymlinks(target)
	if err != nil {
		return move{}, err
	}
	project := projectName(to)
	if len(project) > longestPlainName {
		return move{}, fmt.Errorf("the path is too long to work out its project folder: %s", to)
	}
	m := move{source: filepath.Dir(e.Path), dest: filepath.Join(r.ClaudeDir, "projects", project), from: e.Cwd, to: to}
	if m.source == m.dest {
		return move{}, fmt.Errorf("%s has the same project folder as the missing one; link it instead", to)
	}
	if err := m.findFiles(); err != nil {
		return move{}, err
	}
	running := live.Read(filepath.Join(r.ClaudeDir, "sessions"), r.Alive)
	for _, name := range m.names {
		if _, ok := running[sessionOf(name)]; ok {
			return move{}, fmt.Errorf("session %s is running; end it before moving the project", sessionOf(name))
		}
		if _, err := os.Lstat(filepath.Join(m.dest, name)); err == nil {
			return move{}, fmt.Errorf("%s is already in %s", name, m.dest)
		}
	}
	return m, nil
}

func (m *move) findFiles() error {
	files, err := os.ReadDir(m.source)
	if err != nil {
		return err
	}
	folders := map[string]string{}
	shared := false
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), transcriptSuffix)
		if !ok || id != sessionOf(f.Name()) {
			continue
		}
		s, err := transcript.ParseFile(filepath.Join(m.source, f.Name()))
		if err != nil {
			return err
		}
		folders[id] = s.Cwd
		if s.Cwd != "" && s.Cwd != m.from {
			shared = true
		}
	}
	for _, f := range files {
		id := sessionOf(f.Name())
		if id == "" || id == memoryDir || id == "sessions-index" {
			continue
		}
		if folder := folders[id]; folder == m.from || (folder == "" && !shared) {
			m.names = append(m.names, f.Name())
		}
	}
	for _, folder := range folders {
		if folder == m.from || (folder == "" && !shared) {
			m.sessions++
		}
	}
	if shared {
		return nil
	}
	return m.findMemory()
}

func (m *move) findMemory() error {
	err := filepath.WalkDir(filepath.Join(m.source, memoryDir), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(m.source, path)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(filepath.Join(m.dest, name)); err == nil {
			m.memoryStays = append(m.memoryStays, name)
		} else {
			m.names = append(m.names, name)
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (m move) copyAcross() (err error) {
	if err := os.MkdirAll(m.dest, 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(m.dest, stagingDirPattern)
	if err != nil {
		return err
	}
	var arrived []string
	defer func() {
		os.RemoveAll(staging)
		if err != nil {
			for _, path := range arrived {
				os.RemoveAll(path)
			}
			removeEmptyFolders(filepath.Join(m.dest, memoryDir))
			os.Remove(m.dest)
		}
	}()

	for _, name := range m.names {
		if err := m.copyTree(filepath.Join(m.source, name), filepath.Join(staging, name)); err != nil {
			return err
		}
	}
	for _, name := range m.names {
		dest := filepath.Join(m.dest, name)
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(staging, name), dest); err != nil {
			return err
		}
		arrived = append(arrived, dest)
	}
	return nil
}

func (m move) removeOriginals() error {
	var failed []error
	for _, name := range m.names {
		failed = append(failed, os.RemoveAll(filepath.Join(m.source, name)))
	}
	removeEmptyFolders(filepath.Join(m.source, memoryDir))
	os.Remove(m.source)
	return errors.Join(failed...)
}

func (m move) copyTree(source, dest string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(source)
		if err != nil {
			return err
		}
		return os.Symlink(target, dest)
	case info.IsDir():
		if err := m.copyFolder(source, dest); err != nil {
			return err
		}
	default:
		if err := m.copyFile(source, dest, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return os.Chtimes(dest, info.ModTime(), info.ModTime())
}

func (m move) copyFolder(source, dest string) error {
	if err := os.Mkdir(dest, 0o700); err != nil {
		return err
	}
	children, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := m.copyTree(filepath.Join(source, child.Name()), filepath.Join(dest, child.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (m move) copyFile(source, dest string, mode fs.FileMode) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	if m.isTranscript(source) {
		data = rewriteTranscript(data, m.from, m.to)
	}
	return os.WriteFile(dest, data, mode)
}

func (m move) isTranscript(path string) bool {
	folder := filepath.Dir(path)
	return strings.HasSuffix(path, transcriptSuffix) && (folder == m.source || filepath.Base(folder) == "subagents")
}

func removeEmptyFolders(root string) {
	children, _ := os.ReadDir(root)
	for _, child := range children {
		if child.IsDir() {
			removeEmptyFolders(filepath.Join(root, child.Name()))
		}
	}
	os.Remove(root)
}

func sessionOf(name string) string {
	id, _, _ := strings.Cut(name, ".")
	return id
}

func projectName(path string) string {
	var b strings.Builder
	for _, unit := range utf16.Encode([]rune(path)) {
		switch {
		case unit >= 'a' && unit <= 'z', unit >= 'A' && unit <= 'Z', unit >= '0' && unit <= '9':
			b.WriteByte(byte(unit))
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}
