package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/91dave/claude-sessions/internal/index"
	"github.com/91dave/claude-sessions/internal/relocate"
)

func orphan(id string) index.Entry {
	e := session(id, "Orphan "+id, "hi")
	e.Cwd, e.Path, e.FolderMissing = "/gone/app", "/projects/-gone-app/"+id+".jsonl", true
	return e
}

func (h *harness) launched() bool {
	_, ok := h.m.Result()
	return ok
}

func TestPickingASessionWithAMissingFolderOffersTheFixes(t *testing.T) {
	h := newHarness(t, orphan("one"), orphan("two"), masthead)
	h.key(tea.KeyEnter)
	view := h.m.View()
	for _, want := range []string{"/gone/app", "Create an empty folder", "Link it", "Move the project", "(2 sessions)"} {
		if !strings.Contains(view, want) {
			t.Errorf("the dialog does not mention %q", want)
		}
	}
	if h.launched() || len(h.repairs) != 0 {
		t.Error("something happened before a fix was chosen")
	}
}

func TestEachFixRepairsThenLaunches(t *testing.T) {
	for key, c := range map[string]struct {
		fix    relocate.Fix
		target string
	}{
		"1": {relocate.CreateEmpty, ""},
		"2": {relocate.Symlink, "/new/app"},
		"3": {relocate.MoveProject, "/new/app"},
	} {
		h := newHarness(t, orphan("one"))
		h.key(tea.KeyEnter)
		h.typeText(key)
		if c.target != "" {
			h.typeText(c.target)
			h.key(tea.KeyEnter)
		}
		if want := []string{fmt.Sprintf("%d one %s", c.fix, c.target)}; !slices.Equal(h.repairs, want) {
			t.Errorf("key %s: repairs = %q, want %q", key, h.repairs, want)
		}
		if !h.launched() || !h.m.quitting {
			t.Errorf("key %s: the session was not launched", key)
		}
	}
}

func TestAFixCanBeChosenWithTheArrowKeys(t *testing.T) {
	h := newHarness(t, orphan("one"))
	h.key(tea.KeyEnter)
	for range 5 {
		h.key(tea.KeyDown)
	}
	h.key(tea.KeyUp)
	h.key(tea.KeyEnter)
	h.typeText("/new")
	h.key(tea.KeyEnter)
	if !slices.Equal(h.repairs, []string{fmt.Sprintf("%d one /new", relocate.Symlink)}) {
		t.Errorf("repairs = %q", h.repairs)
	}
}

func TestForkingStillForksAfterTheFix(t *testing.T) {
	h := newHarness(t, orphan("one"))
	h.key(tea.KeyCtrlO)
	h.typeText("1")
	if !slices.Equal(h.planned, []string{"fork one", "fork one"}) {
		t.Errorf("planned %q", h.planned)
	}
}

func TestEscapeBacksOutOneLevelAtATime(t *testing.T) {
	h := newHarness(t, orphan("one"))
	h.key(tea.KeyEnter)
	h.typeText("3")
	h.key(tea.KeyEsc)
	if h.m.missing == nil || h.m.missing.typing || h.m.quitting {
		t.Fatal("escape from typing did not return to the choices")
	}
	h.key(tea.KeyEsc)
	if h.m.missing != nil || h.m.quitting {
		t.Fatal("escape from the choices did not return to the list")
	}
	h.typeText("orph")
	if h.input() != "orph" {
		t.Errorf("filtering does not work afterwards: %q", h.input())
	}
	h.key(tea.KeyEnter)
	h.key(tea.KeyCtrlC)
	if !h.m.quitting || h.launched() {
		t.Error("ctrl+c did not quit")
	}
}

func TestAFailedFixSaysWhyAndKeepsTheTypedPath(t *testing.T) {
	h := newHarness(t, orphan("one"))
	h.repairErr = errors.New("no such folder: /nwe")
	h.key(tea.KeyEnter)
	h.typeText("2/nwe")
	h.key(tea.KeyEnter)
	if h.launched() || !strings.Contains(h.m.View(), "no such folder") || h.m.missing.input.Value() != "/nwe" {
		t.Errorf("view = %s", h.m.View())
	}
	h.repairErr = nil
	h.key(tea.KeyEnter)
	if !h.launched() {
		t.Error("the corrected attempt was not launched")
	}
}

func TestKeysAreIgnoredWhileAFixRuns(t *testing.T) {
	h := newHarness(t, orphan("one"))
	h.key(tea.KeyEnter)
	next, _ := h.m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1")})
	h.m = next.(Model)
	for _, k := range []tea.KeyType{tea.KeyEnter, tea.KeyEsc, tea.KeyCtrlC} {
		h.key(k)
	}
	if h.m.missing == nil || h.m.quitting || len(h.repairs) != 0 {
		t.Error("a key acted while the fix was running")
	}
}

func TestALaunchRefusedAfterTheFixReloadsTheList(t *testing.T) {
	h := newHarness(t, orphan("one"))
	h.planErr = errors.New("cannot launch")
	h.key(tea.KeyEnter)
	h.typeText("1")
	if h.m.missing != nil || h.loads != 2 || !strings.Contains(h.m.View(), "cannot launch") {
		t.Errorf("loads = %d, view = %s", h.loads, h.m.View())
	}
}

func TestTheFixesFitNarrowTerminals(t *testing.T) {
	h := newHarness(t, orphan("one"))
	h.send(tea.WindowSizeMsg{Width: 40, Height: 12})
	h.key(tea.KeyEnter)
	for _, key := range []string{"", "3"} {
		h.typeText(key)
		lines := strings.Split(h.m.View(), "\n")
		if len(lines) > 12 {
			t.Errorf("%d lines", len(lines))
		}
		for i, line := range lines {
			if w := visibleWidth(line); w > 40 {
				t.Errorf("line %d is %d wide", i, w)
			}
		}
	}
}
