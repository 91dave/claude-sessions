package relocate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/91dave/claude-sessions/internal/index"
)

var stamp = time.Date(2026, 10, 1, 9, 30, 0, 0, time.UTC)

type fixture struct {
	t      *testing.T
	r      Relocator
	root   string
	old    string
	target string
	source string
	dest   string
}

func newFixture(t *testing.T) *fixture {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, old: filepath.Join(root, "gone", "app"), target: filepath.Join(root, "new", "app")}
	f.r = Relocator{ClaudeDir: filepath.Join(root, "claude"), Alive: func(int) bool { return true }}
	f.source = filepath.Join(f.r.ClaudeDir, "projects", projectName(f.old))
	f.dest = filepath.Join(f.r.ClaudeDir, "projects", projectName(f.target))
	f.mkdir(f.target)
	f.mkdir(f.source)
	return f
}

func (f *fixture) mkdir(path string) {
	f.t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) write(path, body string) {
	f.t.Helper()
	f.mkdir(filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(path string) string {
	f.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func quoted(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

func userLine(cwd string) string {
	return `{"type":"user","cwd":` + quoted(cwd) + `,"message":{"role":"user","content":"hello"}}` + "\n"
}

func (f *fixture) session(id, cwd string) index.Entry {
	path := filepath.Join(f.source, id+".jsonl")
	f.write(path, userLine(cwd))
	e := index.Entry{ID: id, Path: path, FolderMissing: true}
	e.Cwd = cwd
	return e
}

func (f *fixture) snapshot() string {
	var b strings.Builder
	filepath.WalkDir(f.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		b.WriteString(path + "\n")
		if d.Type().IsRegular() {
			b.WriteString(f.read(path))
		}
		return nil
	})
	return b.String()
}

func (f *fixture) refusesUnchanged(e index.Entry, target, want string) {
	f.t.Helper()
	before := f.snapshot()
	_, err := f.r.Apply(MoveProject, e, target)
	if err == nil || !strings.Contains(err.Error(), want) {
		f.t.Errorf("err = %v, want one mentioning %q", err, want)
	}
	if f.snapshot() != before {
		f.t.Error("a refused move changed something")
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestCreateEmptyMakesTheMissingFolder(t *testing.T) {
	f := newFixture(t)
	got, err := f.r.Apply(CreateEmpty, f.session("one", f.old), "")
	if err != nil {
		t.Fatal(err)
	}
	if !exists(f.old) || got.Entry.FolderMissing || got.Entry.Cwd != f.old {
		t.Errorf("result = %+v", got)
	}
}

func TestSymlinkPointsTheMissingFolderAtTheTarget(t *testing.T) {
	f := newFixture(t)
	got, err := f.r.Apply(Symlink, f.session("one", f.old), f.target)
	if err != nil {
		if runtime.GOOS == "windows" {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	if real, _ := filepath.EvalSymlinks(f.old); real != f.target || got.Entry.Cwd != f.old || got.Entry.FolderMissing {
		t.Errorf("link leads to %q, result = %+v", real, got)
	}
}

func TestSymlinkNeverReplacesWhatIsThere(t *testing.T) {
	f := newFixture(t)
	e := f.session("one", f.old)
	f.mkdir(filepath.Dir(f.old))
	if err := os.Symlink(filepath.Join(f.root, "nowhere"), f.old); err != nil {
		t.Skip(err)
	}
	if _, err := f.r.Apply(Symlink, e, f.target); err == nil {
		t.Error("a dangling link was replaced")
	}
}

func TestAFolderFromAnotherSystemCannotBeCreatedHere(t *testing.T) {
	foreign := `C:\Code\app`
	if runtime.GOOS == "windows" {
		foreign = "/home/me/app"
	}
	f := newFixture(t)
	for _, fix := range []Fix{CreateEmpty, Symlink} {
		if _, err := f.r.Apply(fix, f.session("one", foreign), f.target); err == nil {
			t.Errorf("fix %v accepted %s", fix, foreign)
		}
	}
}

func TestTheTargetMustBeAnExistingFolder(t *testing.T) {
	f := newFixture(t)
	e := f.session("one", f.old)
	file := filepath.Join(f.root, "file")
	f.write(file, "x")
	for _, target := range []string{"", "  ", file, filepath.Join(f.root, "absent")} {
		for _, fix := range []Fix{Symlink, MoveProject} {
			if _, err := f.r.Apply(fix, e, target); err == nil {
				t.Errorf("fix %v accepted target %q", fix, target)
			}
		}
	}
}

func TestTheTargetMayStartWithATilde(t *testing.T) {
	f := newFixture(t)
	t.Setenv("HOME", f.root)
	t.Setenv("USERPROFILE", f.root)
	got, err := f.r.Apply(MoveProject, f.session("one", f.old), "~/new/app")
	if err != nil || got.Entry.Cwd != f.target {
		t.Errorf("cwd = %q, err = %v", got.Entry.Cwd, err)
	}
}

func TestAfterAMoveNoSessionOfTheProjectHasAMissingFolder(t *testing.T) {
	f := newFixture(t)
	picked := f.session("one", f.old)
	f.session("two", f.old)
	f.session("hidden", f.old)
	reply := `{"type":"assistant","message":{"role":"assistant","content":"hi"}}` + "\n"
	for _, id := range []string{"one", "two", "hidden"} {
		f.write(filepath.Join(f.source, id+".jsonl"), userLine(f.old)+reply)
	}
	opts := index.Options{ClaudeDir: f.r.ClaudeDir, CacheFile: filepath.Join(f.root, "cache.json"), Alive: f.r.Alive}
	before, err := index.Load(opts)
	if err != nil || len(before) != 3 || !before[0].FolderMissing {
		t.Fatalf("before = %+v, %v", before, err)
	}

	got, err := f.r.Apply(MoveProject, picked, f.target)
	if err != nil {
		t.Fatal(err)
	}
	if got.Entry.Path != filepath.Join(f.dest, "one.jsonl") || got.Entry.Cwd != f.target || got.Entry.FolderMissing {
		t.Errorf("entry = %+v", got.Entry)
	}
	after, err := index.Load(opts)
	if err != nil || len(after) != 3 {
		t.Fatalf("after = %+v, %v", after, err)
	}
	for _, e := range after {
		if e.FolderMissing || e.Cwd != f.target || !e.ModTime.Equal(stamp) {
			t.Errorf("%s: missing %v, cwd %s, modified %s", e.ID, e.FolderMissing, e.Cwd, e.ModTime)
		}
	}
	if exists(f.source) {
		t.Error("the emptied project folder is still there")
	}
}

func TestAMoveTakesEverythingBelongingToTheSessions(t *testing.T) {
	f := newFixture(t)
	e := f.session("one", f.old)
	f.write(filepath.Join(f.source, "one", "subagents", "agent-x.jsonl"), userLine(f.old))
	f.write(filepath.Join(f.source, "one", "tool-results", "out.txt"), f.old)
	f.write(filepath.Join(f.source, "one.orphaned-1-a.jsonl"), userLine(f.old))
	f.write(filepath.Join(f.source, "memory", "topics", "a.md"), "a")
	f.write(filepath.Join(f.source, "sessions-index.json"), "{}")

	if _, err := f.r.Apply(MoveProject, e, f.target); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"one/subagents/agent-x.jsonl": userLine(f.target),
		"one/tool-results/out.txt":    f.old,
		"one.orphaned-1-a.jsonl":      userLine(f.target),
		"memory/topics/a.md":          "a",
	} {
		if got := f.read(filepath.Join(f.dest, path)); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	left, _ := os.ReadDir(f.source)
	if len(left) != 1 || left[0].Name() != "sessions-index.json" {
		t.Errorf("left behind: %v", left)
	}
	arrived, _ := os.ReadDir(f.dest)
	if len(arrived) != 4 {
		t.Errorf("arrived: %v", arrived)
	}
}

func TestSessionsOfAnotherPathSharingTheFolderStay(t *testing.T) {
	f := newFixture(t)
	e := f.session("one", f.old)
	other := f.session("other", filepath.Join(f.root, "gone_app"))
	f.write(filepath.Join(f.source, "memory", "MEMORY.md"), "shared")

	if _, err := f.r.Apply(MoveProject, e, f.target); err != nil {
		t.Fatal(err)
	}
	if !exists(other.Path) || !exists(filepath.Join(f.source, "memory", "MEMORY.md")) {
		t.Error("the other project lost its files")
	}
	if exists(e.Path) || exists(filepath.Join(f.dest, "other.jsonl")) {
		t.Error("the wrong sessions moved")
	}
}

func TestMemoryAlreadyAtTheTargetIsKeptAndReported(t *testing.T) {
	f := newFixture(t)
	e := f.session("one", f.old)
	f.write(filepath.Join(f.source, "memory", "MEMORY.md"), "old")
	f.write(filepath.Join(f.source, "memory", "extra.md"), "extra")
	f.write(filepath.Join(f.dest, "memory", "MEMORY.md"), "current")

	got, err := f.r.Apply(MoveProject, e, f.target)
	if err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(f.source, "memory", "MEMORY.md")
	if f.read(filepath.Join(f.dest, "memory", "MEMORY.md")) != "current" || f.read(left) != "old" {
		t.Error("a memory file was overwritten or lost")
	}
	if f.read(filepath.Join(f.dest, "memory", "extra.md")) != "extra" {
		t.Error("the other memory file did not move")
	}
	if len(got.Notes) != 1 || !strings.Contains(got.Notes[0], left) {
		t.Errorf("notes = %q", got.Notes)
	}
}

func TestAMoveIsRefusedWhileAnySessionOfTheProjectRuns(t *testing.T) {
	f := newFixture(t)
	e := f.session("one", f.old)
	f.session("two", f.old)
	f.write(filepath.Join(f.r.ClaudeDir, "sessions", "7.json"), `{"sessionId":"two","pid":7}`)
	f.refusesUnchanged(e, f.target, "running")
}

func TestAMoveIsRefusedWhenASessionIsAlreadyAtTheTarget(t *testing.T) {
	f := newFixture(t)
	e := f.session("one", f.old)
	f.session("two", f.old)
	f.write(filepath.Join(f.dest, "two.jsonl"), "there first")
	f.refusesUnchanged(e, f.target, "two.jsonl")
}

func TestAMoveIsRefusedWhenTheProjectFolderCannotBeWorkedOut(t *testing.T) {
	f := newFixture(t)
	long := filepath.Join(f.root, strings.Repeat("a", 110), strings.Repeat("b", 110))
	f.mkdir(long)
	f.refusesUnchanged(f.session("one", f.old), long, "too long")
}

func TestAMoveToAPathSharingTheProjectFolderIsRefused(t *testing.T) {
	f := newFixture(t)
	twin := filepath.Join(f.root, "gone-app")
	f.mkdir(twin)
	f.refusesUnchanged(f.session("one", f.old), twin, "same")
}

func TestAFailedMoveLeavesEverythingWhereItWas(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs file permissions that apply to this user")
	}
	f := newFixture(t)
	e := f.session("one", f.old)
	unreadable := filepath.Join(f.source, "one", "secret.txt")
	f.write(unreadable, "x")
	os.Chmod(unreadable, 0)
	if _, err := f.r.Apply(MoveProject, e, f.target); err == nil {
		t.Fatal("the move reported success")
	}
	if !exists(e.Path) || !exists(unreadable) || exists(f.dest) {
		t.Error("a failed move was not undone")
	}
}

func TestADryRunDescribesTheFixAndChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.r.DryRun = true
	e := f.session("one", f.old)
	before := f.snapshot()
	for _, fix := range []Fix{CreateEmpty, Symlink, MoveProject} {
		got, err := f.r.Apply(fix, e, f.target)
		if err != nil || len(got.Notes) == 0 {
			t.Errorf("fix %v: notes %q, err %v", fix, got.Notes, err)
		}
	}
	if f.snapshot() != before {
		t.Error("a dry run changed something")
	}
}

func quoteUnescaped(s string) string {
	return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
}

func TestRewriteCwd(t *testing.T) {
	for name, c := range map[string]struct{ line, want string }{
		"exact":        {`{"a": 1, "cwd" : "/old/app","b":2}`, `{"a": 1, "cwd" : "/new/<app>","b":2}`},
		"beneath":      {`{"cwd":"/old/app/sub/x"}`, `{"cwd":` + quoteUnescaped("/new/<app>"+filepath.FromSlash("/sub/x")) + `}`},
		"similar name": {`{"cwd":"/old/apple"}`, `{"cwd":"/old/apple"}`},
		"nested":       {`{"m":{"cwd":"/old/app"},"t":"\"cwd\":\"/old/app\""}`, `{"m":{"cwd":"/old/app"},"t":"\"cwd\":\"/old/app\""}`},
		"not a string": {`{"cwd":null}`, `{"cwd":null}`},
		"broken":       {`{"cwd":"/old/app",`, `{"cwd":"/old/app",`},
		"escapes kept": {`{"x":"\u003c\/","cwd":"\/old\/app"}`, `{"x":"\u003c\/","cwd":"/new/<app>"}`},
	} {
		if got := string(rewriteCwd([]byte(c.line+"\n"), "/old/app", "/new/<app>")); got != c.want+"\n" {
			t.Errorf("%s: got %s want %s", name, got, c.want)
		}
	}
}

func TestProjectNameMatchesClaudeCode(t *testing.T) {
	for path, want := range map[string]string{
		"/home/dave/.claude":        "-home-dave--claude",
		`C:\Code\my_app`:            "C--Code-my-app",
		"/tmp/caf\u00e9/\U0001F600": "-tmp-caf----",
	} {
		if got := projectName(path); got != want {
			t.Errorf("projectName(%q) = %q, want %q", path, got, want)
		}
	}
}
