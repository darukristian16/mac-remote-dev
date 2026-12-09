package server_test

// Past sessions and Resume through the API: transcripts are synthetic (shaped like claude 2.1.339's),
// written into the test's own ~/.claude/projects.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

var notWord = regexp.MustCompile(`[^A-Za-z0-9]`)

// putTranscript writes a past session id that ran in cwd, with prompt as its first prompt.
func putTranscript(t *testing.T, home, cwd, id, prompt string, at time.Time) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", notWord.ReplaceAllString(cwd, "-"))
	must(t, os.MkdirAll(dir, 0o700))
	ts := at.UTC().Format(time.RFC3339)
	var b strings.Builder
	for _, v := range []map[string]any{
		{"type": "mode", "sessionId": id},
		{"type": "attachment", "cwd": cwd, "sessionId": id, "timestamp": ts},
		{"type": "user", "cwd": cwd, "sessionId": id, "timestamp": ts, "message": map[string]any{"role": "user", "content": "<command-name>/clear</command-name>"}},
		{"type": "user", "cwd": cwd, "sessionId": id, "timestamp": ts, "message": map[string]any{"role": "user", "content": prompt}},
	} {
		j, _ := json.Marshal(v)
		b.Write(j)
		b.WriteByte('\n')
	}
	p := filepath.Join(dir, id+".jsonl")
	must(t, os.WriteFile(p, []byte(b.String()), 0o600))
	must(t, os.Chtimes(p, at, at))
}

type pastView struct {
	ID, Worktree, Prompt string
	Started, Changed     time.Time
}

func pastList(t *testing.T, c *testkit.Console, project string) []pastView {
	t.Helper()
	res := c.Get(t, testkit.Phone, "/api/projects/past?path="+project)
	if res.StatusCode != 200 {
		t.Fatalf("GET past: %d", res.StatusCode)
	}
	var l struct{ Past []pastView }
	testkit.JSON(t, res, &l)
	return l.Past
}

func resume(t *testing.T, c *testkit.Console, project, id string) (int, sessionView, string) {
	t.Helper()
	res := c.Post(t, testkit.Phone, "/api/sessions/resume", map[string]any{"path": project, "id": id})
	var body struct {
		Session *sessionView
		Error   string
	}
	code := res.StatusCode
	testkit.JSON(t, res, &body)
	if body.Session == nil {
		return code, sessionView{}, body.Error
	}
	return code, *body.Session, body.Error
}

const (
	pastA = "aaaaaaaa-1111-4111-8111-111111111111"
	pastB = "bbbbbbbb-2222-4222-8222-222222222222"
)

func TestPastSessionsAndResumeInTheFolderTheSessionRanIn(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	wt := filepath.Join(app, ".claude/worktrees/console-bbbbbbbb")
	mkdir(t, home, "dev/projects/app/.claude/worktrees/console-bbbbbbbb")
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	putTranscript(t, home, app, pastA, "fix the login redirect", t0)
	putTranscript(t, home, wt, pastB, "add pinned projects", t0.Add(time.Hour))
	c := startConsole(t, h, home)

	l := pastList(t, c, app)
	if len(l) != 2 || l[0].ID != pastB || l[0].Worktree != "console-bbbbbbbb" || l[1].Prompt != "fix the login redirect" {
		t.Fatalf("past %+v", l)
	}

	code, s, msg := resume(t, c, app, pastB)
	if code != 200 {
		t.Fatalf("resume: %d %s", code, msg)
	}
	if s.ID != pastB || s.Tmux != "cs-bbbbbbbb" || s.Project != app || s.Worktree != "console-bbbbbbbb" {
		t.Fatalf("session %+v", s)
	}
	if args := strings.Join(strings.Fields(h.read(t, "args")), " "); args != "--resume "+pastB+" --add-dir "+filepath.Join(c.Uploads, "bbbbbbbb") {
		t.Fatalf("claude args %q", args)
	}
	if pwd := strings.TrimSpace(h.read(t, "pwd")); canon(t, pwd) != wt {
		t.Fatalf("claude ran in %s, want the worktree", pwd)
	}
	// Running: not past, not resumable twice.
	if l := pastList(t, c, app); len(l) != 1 || l[0].ID != pastA {
		t.Fatalf("past while running %+v", l)
	}
	if code, _, msg := resume(t, c, app, pastB); code != 409 {
		t.Fatalf("second resume: %d %s", code, msg)
	}

	// Ended, then resumed again: one row, running.
	if res := c.Post(t, testkit.Phone, "/api/sessions/end", map[string]any{"id": pastB}); res.StatusCode != 200 {
		t.Fatalf("end: %d", res.StatusCode)
	}
	waitFor(t, func() bool { l := sessionList(t, c); return len(l) == 1 && l[0].Status == "ended" })
	waitFor(t, func() bool { return len(h.tmuxSessions(t)) == 0 })
	must(t, os.Remove(filepath.Join(h.rec, "args")))
	if code, _, msg := resume(t, c, app, pastB); code != 200 {
		t.Fatalf("resume after end: %d %s", code, msg)
	}
	if l := sessionList(t, c); len(l) != 1 || l[0].Status == "ended" || l[0].ID != pastB || !l[0].Owned {
		t.Fatalf("board after resume %+v", l)
	}
}

func TestResumeWhereTheWorktreeIsGoneRunsInTheProject(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	putTranscript(t, home, filepath.Join(app, ".claude/worktrees/console-bbbbbbbb"), pastB, "gone", time.Now())
	c := startConsole(t, h, home)
	code, s, msg := resume(t, c, app, pastB)
	if code != 200 || s.Worktree != "" {
		t.Fatalf("resume: %d %s %+v", code, msg, s)
	}
	if pwd := strings.TrimSpace(h.read(t, "pwd")); canon(t, pwd) != app {
		t.Fatalf("claude ran in %s, want the Project", pwd)
	}
}

func TestResumeRefusesWhatItCannotFind(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	mkdir(t, home, "dev/projects/other/.git")
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	other := canon(t, filepath.Join(home, "dev/projects/other"))
	putTranscript(t, home, other, pastA, "elsewhere", time.Now())
	c := startConsole(t, h, home)
	for name, id := range map[string]string{"unknown": pastB, "another Project's": pastA, "not an id": "../../x", "empty": ""} {
		if code, _, msg := resume(t, c, app, id); code != 404 {
			t.Errorf("%s: %d %s", name, code, msg)
		}
	}
	if code, _, _ := resume(t, c, filepath.Join(home, "nowhere"), pastA); code == 200 {
		t.Error("resumed in a folder that is no Project")
	}
	if len(h.tmuxSessions(t)) != 0 {
		t.Fatal("a tmux session was started")
	}
}

// A resume Claude refuses ("No conversation found…") fails with Claude's reason, and the board keeps
// the session's Ended row.
func TestAFailedResumeKeepsTheEndedRow(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	putTranscript(t, home, app, pastA, "hello", time.Now())
	c := startConsole(t, h, home)
	if code, _, msg := resume(t, c, app, pastA); code != 200 {
		t.Fatalf("resume: %d %s", code, msg)
	}
	if res := c.Post(t, testkit.Phone, "/api/sessions/end", map[string]any{"id": pastA}); res.StatusCode != 200 {
		t.Fatalf("end: %d", res.StatusCode)
	}
	waitFor(t, func() bool { l := sessionList(t, c); return len(l) == 1 && l[0].Status == "ended" })
	waitFor(t, func() bool { return len(h.tmuxSessions(t)) == 0 })
	must(t, os.WriteFile(h.claude, []byte("#!/bin/sh\necho 'No conversation found with session ID: "+pastA+"'\nexit 1\n"), 0o755))
	code, _, msg := resume(t, c, app, pastA)
	if code != 422 || !strings.Contains(msg, "No conversation found") {
		t.Fatalf("failed resume: %d %s", code, msg)
	}
	if l := sessionList(t, c); len(l) != 1 || l[0].ID != pastA || l[0].Status != "ended" {
		t.Fatalf("board after a failed resume %+v", l)
	}
}

// A session running outside the Console (reported by its hooks) is not resumed: two claude
// processes would write one transcript.
func TestResumeRefusesASessionRunningElsewhere(t *testing.T) {
	h := newRealHost(t, "wait")
	bin := testkit.ConsoleBinary(t)
	home := t.TempDir()
	mkdir(t, home, "dev/projects/alpha/.git")
	alpha := canon(t, filepath.Join(home, "dev/projects/alpha"))
	const id = "5b0c2a8e-1f3d-4c6e-9a7b-2d4e6f8a0b1c" // the recorded events' session
	putTranscript(t, home, alpha, id, "hello", time.Now())
	c := startConsole(t, h, home)
	ev := strings.ReplaceAll(string(recorded(t, "02-prompt.json", home)), filepath.Join(home, "dev/projects/alpha"), alpha)
	runHook(t, bin, c.HookSocket, "", []byte(ev))
	waitFor(t, func() bool { l := sessionList(t, c); return len(l) == 1 && l[0].Status == "working" })
	if code, _, msg := resume(t, c, alpha, id); code != 409 {
		t.Fatalf("resume of a running outside session: %d %s", code, msg)
	}
	if len(h.tmuxSessions(t)) != 0 {
		t.Fatal("a tmux session was started")
	}
	if l := pastList(t, c, alpha); len(l) != 0 {
		t.Fatalf("a running session is listed as past: %+v", l)
	}
}

// After /clear the same claude process goes on under a new session id (its hooks say so, from the
// Console session's pane): that id is running, so it is not past and not resumable.
func TestASessionClearedInPlaceIsNotResumable(t *testing.T) {
	h := newRealHost(t, "wait")
	bin := testkit.ConsoleBinary(t)
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	// No poll in the test's time: the Console must know the pane of a session it started the moment the
	// start returns, as a hook event can come at once.
	c := startConsolePolling(t, h, home, time.Hour)
	code, s, msg := startSession(t, c, app, false)
	if code != 200 {
		t.Fatalf("start: %d %s", code, msg)
	}
	out, err := exec.Command(h.tmux, "display-message", "-p", "-t", s.Tmux, "#{pane_id}\t#{socket_path}").Output()
	must(t, err)
	pane, sock, _ := strings.Cut(strings.TrimSpace(string(out)), "\t")
	const cleared = "cccccccc-3333-4333-8333-333333333333"
	putTranscript(t, home, app, cleared, "after clear", time.Now())
	ev := strings.ReplaceAll(string(recorded(t, "01-startup.json", home)), filepath.Join(home, "dev/projects/alpha"), app)
	ev = strings.ReplaceAll(ev, "5b0c2a8e-1f3d-4c6e-9a7b-2d4e6f8a0b1c", cleared)
	ev = strings.Replace(ev, `"source": "startup"`, `"source": "clear"`, 1)
	cmd := exec.Command(bin, "hook")
	cmd.Env = append(os.Environ(), "CONSOLE_HOOK_SOCKET="+c.HookSocket, "TMUX_PANE="+pane, "TMUX="+sock+",1,0")
	cmd.Stdin = strings.NewReader(ev)
	must(t, cmd.Run())
	waitFor(t, func() bool { l := sessionList(t, c); return len(l) == 1 && l[0].ID == s.ID })
	// The event reached the Console session's track (by pane), not a new row.
	waitFor(t, func() bool { return len(pastList(t, c, app)) == 0 })
	if code, _, msg := resume(t, c, app, cleared); code != 409 {
		t.Fatalf("resume of a cleared running session: %d %s", code, msg)
	}
}

// A session started in a folder of the Project (as the board files it) resumes there.
func TestResumeASessionStartedInAFolderOfTheProject(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	mkdir(t, home, "dev/projects/app/web")
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	putTranscript(t, home, filepath.Join(app, "web"), pastA, "in web", time.Now())
	c := startConsole(t, h, home)
	if l := pastList(t, c, app); len(l) != 1 || l[0].ID != pastA {
		t.Fatalf("past %+v", l)
	}
	code, _, msg := resume(t, c, app, pastA)
	if code != 200 {
		t.Fatalf("resume: %d %s", code, msg)
	}
	if pwd := strings.TrimSpace(h.read(t, "pwd")); canon(t, pwd) != filepath.Join(app, "web") {
		t.Fatalf("claude ran in %s", pwd)
	}
}
