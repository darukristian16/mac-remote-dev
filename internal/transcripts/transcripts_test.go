package transcripts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A synthetic transcript shaped like claude 2.1.339's: metadata lines with no timestamp, then
// entries with cwd and timestamp, a slash command wrapped in tags, then the first real prompt.
func transcript(id, cwd string, at time.Time, prompt string) string {
	var b strings.Builder
	line := func(v map[string]any) {
		j, _ := json.Marshal(v)
		b.Write(j)
		b.WriteByte('\n')
	}
	line(map[string]any{"type": "mode", "sessionId": id})
	line(map[string]any{"type": "session-owner", "sessionId": id})
	line(map[string]any{"type": "file-history-snapshot"})
	ts := at.UTC().Format(time.RFC3339Nano)
	line(map[string]any{"type": "attachment", "cwd": cwd, "sessionId": id, "timestamp": ts})
	line(map[string]any{"type": "user", "isMeta": true, "cwd": cwd, "sessionId": id, "timestamp": ts,
		"message": map[string]any{"role": "user", "content": "<local-command-caveat>Caveat</local-command-caveat>"}})
	line(map[string]any{"type": "user", "cwd": cwd, "sessionId": id, "timestamp": ts,
		"message": map[string]any{"role": "user", "content": "<command-name>/clear</command-name>"}})
	if prompt != "" {
		line(map[string]any{"type": "user", "cwd": cwd, "sessionId": id, "timestamp": ts,
			"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": prompt}}}})
		line(map[string]any{"type": "assistant", "cwd": cwd, "sessionId": id, "timestamp": ts,
			"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "ok"}}}})
	}
	return b.String()
}

type fixture struct {
	root, home string
}

func setup(t *testing.T) fixture {
	t.Helper()
	home := t.TempDir()
	return fixture{root: filepath.Join(home, ".claude", "projects"), home: home}
}

func (f fixture) put(t *testing.T, cwd, id string, at time.Time, prompt string) string {
	t.Helper()
	dir := filepath.Join(f.root, Folder(cwd))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(transcript(id, cwd, at, prompt)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return p
}

// under is a Belongs for the tests: any folder in project.
func under(project string) Belongs {
	return func(cwd string) bool { return strings.HasPrefix(cwd, project+"/") }
}

const (
	id1 = "11111111-1111-4111-8111-111111111111"
	id2 = "22222222-2222-4222-8222-222222222222"
	id3 = "33333333-3333-4333-8333-333333333333"
	id4 = "44444444-4444-4444-8444-444444444444"
	id5 = "55555555-5555-4555-8555-555555555555"
)

func TestFolderMatchesClaudeNaming(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/owner/dev/projects/app":                       "-Users-owner-dev-projects-app",
		"/private/tmp/x/rv.AOiP/repo":                         "-private-tmp-x-rv-AOiP-repo",
		"/Users/owner/app/.claude/worktrees/console-1a2b3c4d": "-Users-owner-app--claude-worktrees-console-1a2b3c4d",
	} {
		if got := Folder(in); got != want {
			t.Errorf("Folder(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListsAProjectsPastSessionsNewestFirst(t *testing.T) {
	f := setup(t)
	app := filepath.Join(f.home, "dev/projects/app")
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	f.put(t, app, id1, t0, "fix the login\n  redirect")
	f.put(t, filepath.Join(app, ".claude/worktrees/console-22222222"), id2, t0.Add(2*time.Hour), "add pinned projects")
	f.put(t, app, id3, t0.Add(time.Hour), "") // no prompt: nothing to resume
	// A folder whose name starts the same but is another Project (lossy names): its cwd decides.
	f.put(t, filepath.Join(f.home, "dev/projects/app-2"), id4, t0.Add(3*time.Hour), "other project")
	// Subagent transcripts live in a subfolder: skipped.
	sub := filepath.Join(f.root, Folder(app), id1, "subagents")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "agent-x.jsonl"), []byte(transcript(id5, app, t0, "sub")), 0o600); err != nil {
		t.Fatal(err)
	}

	r := New(f.root)
	in := under(app)
	got, err := r.List(app, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	if got[0].ID != id2 || got[0].Worktree != "console-22222222" || got[0].Prompt != "add pinned projects" {
		t.Fatalf("first: %+v", got[0])
	}
	if got[1].ID != id1 || got[1].Prompt != "fix the login redirect" || !got[1].Started.Equal(t0) || got[1].Worktree != "" {
		t.Fatalf("second: %+v", got[1])
	}
	if got[1].Cwd != app {
		t.Fatalf("cwd %q", got[1].Cwd)
	}

	// Newest by when it started, as the row shows: one started first but written to last stays below.
	p1 := filepath.Join(f.root, Folder(app), id1+".jsonl")
	if err := os.Chtimes(p1, t0.Add(5*time.Hour), t0.Add(5*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.List(app, in); len(got) != 2 || got[0].ID != id2 || got[1].ID != id1 {
		t.Fatalf("order after a later write to the older one: %+v", got)
	}

	// Find gives one by id, only within its Project.
	if p, ok := r.Find(app, id2, in); !ok || p.Cwd != filepath.Join(app, ".claude/worktrees/console-22222222") {
		t.Fatalf("find: %+v %v", p, ok)
	}
	if _, ok := r.Find(app, id4, in); ok {
		t.Fatal("found another Project's session")
	}
	if _, ok := r.Find(app, id3, in); ok {
		t.Fatal("found a session with no prompt")
	}
	if _, ok := r.Find(app, "../../etc/passwd", in); ok {
		t.Fatal("found a path")
	}
}

func TestALongPromptIsCutAndAChangedFileIsReadAgain(t *testing.T) {
	f := setup(t)
	app := filepath.Join(f.home, "app")
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	p := f.put(t, app, id1, t0, strings.Repeat("é", 500))
	r := New(f.root)
	got, _ := r.List(app, under(app))
	if len(got) != 1 || len([]rune(got[0].Prompt)) != maxPrompt+1 || !strings.HasSuffix(got[0].Prompt, "…") {
		t.Fatalf("got %+v", got)
	}
	if err := os.WriteFile(p, []byte(transcript(id1, app, t0, "second")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, t0.Add(time.Minute), t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, _ = r.List(app, under(app))
	if got[0].Prompt != "second" || !got[0].Changed.Equal(t0.Add(time.Minute)) {
		t.Fatalf("not read again: %+v", got[0])
	}
}

func TestNoFolderIsNoSessions(t *testing.T) {
	f := setup(t)
	got, err := New(f.root).List(filepath.Join(f.home, "nothing"), under(f.home))
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

// A session started in a folder of the Project belongs to it, unless the caller's rule gives that
// folder to another Project (one nested inside).
func TestSubfoldersBelongByTheCallersRule(t *testing.T) {
	f := setup(t)
	app := filepath.Join(f.home, "app")
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	f.put(t, filepath.Join(app, "web"), id1, t0, "in web")
	f.put(t, filepath.Join(app, "libs/own"), id2, t0, "in a nested Project")
	belongs := func(cwd string) bool { return !strings.HasPrefix(cwd, filepath.Join(app, "libs/own")) }
	got, err := New(f.root).List(app, belongs)
	if err != nil || len(got) != 1 || got[0].ID != id1 || got[0].Cwd != filepath.Join(app, "web") || got[0].Worktree != "" {
		t.Fatalf("%+v %v", got, err)
	}
}
