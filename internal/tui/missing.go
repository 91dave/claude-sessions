package tui

import (
	"fmt"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/91dave/claude-sessions/internal/index"
	"github.com/91dave/claude-sessions/internal/relocate"
)

type missingFolder struct {
	entry    index.Entry
	action   string
	sessions int
	choice   int
	typing   bool
	working  bool
	input    lineInput
}

type repairedMsg struct {
	entry index.Entry
	err   error
}

type folderFix struct {
	fix    relocate.Fix
	label  string
	prompt string
}

var folderFixes = []folderFix{
	{fix: relocate.CreateEmpty, label: "Create an empty folder and %s there"},
	{fix: relocate.Symlink, label: "Link it to another folder…", prompt: "link to> "},
	{fix: relocate.MoveProject, label: "Move the project to another folder…", prompt: "move to> "},
}

func (d missingFolder) label(n int) string {
	switch f := folderFixes[n]; f.fix {
	case relocate.CreateEmpty:
		return fmt.Sprintf(f.label, d.action)
	case relocate.MoveProject:
		if d.sessions == 1 {
			return f.label + "  (1 session)"
		}
		return fmt.Sprintf("%s  (%d sessions)", f.label, d.sessions)
	default:
		return f.label
	}
}

func (m *Model) openMissingFolder(action string, e index.Entry) {
	d := missingFolder{entry: e, action: action}
	for _, other := range m.all {
		if other.Cwd == e.Cwd && filepath.Dir(other.Path) == filepath.Dir(e.Path) {
			d.sessions++
		}
	}
	m.status = ""
	m.missing = &d
}

func (m Model) handleMissingKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	d := *m.missing
	if d.working {
		return m, nil
	}
	if msg.Type == tea.KeyCtrlC {
		m.quitting = true
		return m, tea.Quit
	}
	if d.typing {
		return m.typeTarget(d, msg)
	}
	switch msg.Type {
	case tea.KeyEsc:
		m.missing, m.status = nil, ""
		return m, nil
	case tea.KeyUp, tea.KeyCtrlP:
		d.choice = max(0, d.choice-1)
	case tea.KeyDown, tea.KeyCtrlN:
		d.choice = min(len(folderFixes)-1, d.choice+1)
	case tea.KeyEnter:
		return m.chooseFix(d)
	case tea.KeyRunes:
		if n := int(msg.Runes[0] - '1'); len(msg.Runes) == 1 && !msg.Alt && n >= 0 && n < len(folderFixes) {
			d.choice = n
			return m.chooseFix(d)
		}
	}
	m.missing = &d
	return m, nil
}

func (m Model) chooseFix(d missingFolder) (Model, tea.Cmd) {
	m.status = ""
	prompt := folderFixes[d.choice].prompt
	if prompt == "" {
		return m.repair(d)
	}
	d.typing = true
	d.input = lineInput{Prompt: prompt, Placeholder: "path of an existing folder, then enter"}
	m.missing = &d
	return m, nil
}

func (m Model) typeTarget(d missingFolder, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch {
	case msg.Type == tea.KeyEsc:
		d.typing = false
		m.status = ""
	case msg.Type == tea.KeyEnter:
		return m.repair(d)
	case !msg.Alt:
		d.input.Update(msg)
	}
	m.missing = &d
	return m, nil
}

func (m Model) repair(d missingFolder) (Model, tea.Cmd) {
	d.working = true
	m.missing, m.status = &d, ""
	repair, fix, target := m.deps.Repair, folderFixes[d.choice].fix, d.input.Value()
	return m, func() tea.Msg {
		e, err := repair(fix, d.entry, target)
		return repairedMsg{entry: e, err: err}
	}
}

func (m Model) finishRepair(msg repairedMsg) (Model, tea.Cmd) {
	d := *m.missing
	d.working = false
	m.missing = &d
	if msg.err != nil {
		m.status = msg.err.Error()
		return m, nil
	}
	m.missing = nil
	plan, err := m.deps.Plan(d.action, msg.entry)
	if err != nil {
		m.status = err.Error()
		m.previewFor = ""
		return m, m.Init()
	}
	return m.launch(plan)
}

func (d missingFolder) hints() string {
	if d.typing {
		return "enter: go ahead  •  esc: back to the choices  •  ctrl+c: quit"
	}
	return "1-3, or ↑ ↓ and enter: choose  •  esc: back to the list  •  ctrl+c: quit"
}

func (d missingFolder) heading() string {
	if d.typing {
		return d.input.View()
	}
	return errorStyle.Render("Folder no longer exists: ") + d.entry.Cwd
}

func (d missingFolder) statusLine() string {
	switch {
	case d.working:
		return dimStyle.Render("working…")
	case d.typing:
		return dimStyle.Render("in place of " + d.entry.Cwd)
	default:
		return ""
	}
}

func (d missingFolder) lines(width, height int) []string {
	lines := make([]string, height)
	for i := range min(height, len(folderFixes)) {
		text := fit(fmt.Sprintf("%d  %s", i+1, d.label(i)), width-2)
		if i == d.choice {
			lines[i] = cursorStyle.Render("▌ ") + selectedStyle.Render(pad(text, width-2))
		} else {
			lines[i] = "  " + text
		}
	}
	return lines
}
