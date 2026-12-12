package sessions

import (
	"context"
	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock is a settable time for the fallbacks.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// fixture reads a recorded hook event (testdata/hooks), with {{home}} replaced.
func fixture(t *testing.T, name, home string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "hooks", name))
	if err != nil {
		t.Fatal(err)
	}
	return []byte(strings.ReplaceAll(string(b), "{{home}}", home))
}

const fixtureID = "5b0c2a8e-1f3d-4c6e-9a7b-2d4e6f8a0b1c"

// ourTmux is $TMUX inside the tmux server the test Supervisor uses.
const (
	ourSocket = "/tmp/tmux-501/default"
	ourTmux   = ourSocket + ",4242,0"
)

func newTestSupervisor(t *testing.T) (*Supervisor, *clock) {
	c := &clock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	s := New(Options{Now: c.now, ProjectOf: func(cwd string) string { return strings.TrimSuffix(cwd, "/sub") }})
	s.socket = ourSocket
	return s, c
}

func board(t *testing.T, s *Supervisor, id string) Session {
	t.Helper()
	for _, x := range s.List() {
		if x.ID == id {
			return x
		}
	}
	t.Fatalf("%s is not on the board: %+v", id, s.List())
	return Session{}
}

func hook(t *testing.T, s *Supervisor, pane, name, home string) {
	t.Helper()
	if err := s.Hook(pane, ourTmux, fixture(t, name, home)); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestRecordedEventsMapToStatus(t *testing.T) {
	s, _ := newTestSupervisor(t)
	home := "/Users/owner"
	steps := []struct {
		file   string
		status Status
		mode   string
		detail string
	}{
		{"01-startup.json", Done, "", ""},
		{"02-prompt.json", Working, "default", "Run the shell command: touch made-by-claude.txt"},
		{"03-pretool.json", Working, "default", "Bash: Create empty file made-by-claude.txt"},
		{"04-permission.json", NeedsYou, "default", "Asks to use Bash: Create empty file made-by-claude.txt"},
		{"05-notification.json", NeedsYou, "default", "Asks to use Bash: Create empty file made-by-claude.txt"},
		{"06-posttool.json", Working, "default", "Asks to use Bash: Create empty file made-by-claude.txt"},
		{"07-stop.json", Done, "default", "Done. Created made-by-claude.txt."},
		{"08-stopfailure.json", Failed, "auto", "Stopped: rate limited"},
		{"09-end.json", Ended, "auto", ""},
	}
	for _, st := range steps {
		hook(t, s, "", st.file, home)
		x := board(t, s, fixtureID)
		if x.Status != st.status || x.Mode != st.mode || x.Detail != st.detail {
			t.Fatalf("after %s: got %s/%q/%q, want %s/%q/%q", st.file, x.Status, x.Mode, x.Detail, st.status, st.mode, st.detail)
		}
		if x.Owned || x.Tmux != "" {
			t.Fatalf("a session the Console did not start is not owned: %+v", x)
		}
		if x.Project != home+"/dev/projects/alpha" {
			t.Fatalf("project = %q", x.Project)
		}
	}
}

func TestNotificationAloneNeedsYou(t *testing.T) {
	s, _ := newTestSupervisor(t)
	hook(t, s, "", "02-prompt.json", "/h")
	hook(t, s, "", "05-notification.json", "/h")
	if x := board(t, s, fixtureID); x.Status != NeedsYou || x.Detail != "Claude needs your permission" {
		t.Fatalf("got %+v", x)
	}
}

func TestBadEventsAreRefused(t *testing.T) {
	s, _ := newTestSupervisor(t)
	for _, raw := range []string{`nope`, `{}`, `{"session_id":"../x","hook_event_name":"Stop"}`, `{"session_id":"abc"}`} {
		if err := s.Hook("", "", []byte(raw)); err == nil {
			t.Errorf("%s: accepted", raw)
		}
	}
	if len(s.List()) != 0 {
		t.Fatalf("board: %+v", s.List())
	}
	// SessionEnd for a session nobody knows adds nothing.
	hook(t, s, "", "09-end.json", "/h")
	if len(s.List()) != 0 {
		t.Fatalf("board: %+v", s.List())
	}
}

// A session the Console started is matched by id, and after /clear (a new id) by its tmux pane; its
// SessionEnd does not end it, its pane does.
func TestConsoleSessionByIDAndPane(t *testing.T) {
	s, _ := newTestSupervisor(t)
	s.sessions[fixtureID] = &Session{ID: fixtureID, Project: "/h/dev/projects/alpha", Tmux: "cs-5b0c2a8e"}
	s.panes[fixtureID] = "%7"
	hook(t, s, "%7", "02-prompt.json", "/h")
	if x := board(t, s, fixtureID); !x.Owned || x.Status != Working || x.Tmux != "cs-5b0c2a8e" {
		t.Fatalf("got %+v", x)
	}
	hook(t, s, "%7", "09-end.json", "/h")
	if x := board(t, s, fixtureID); x.Status != Working {
		t.Fatalf("SessionEnd ended a Console session: %+v", x)
	}
	// /clear: same pane, a new session id.
	newID := strings.ReplaceAll(string(fixture(t, "07-stop.json", "/h")), fixtureID, "9e9e9e9e-0000-4000-8000-000000000001")
	// The same pane id on another tmux server is another session.
	other := strings.ReplaceAll(newID, "9e9e9e9e-0000-4000-8000-000000000001", "8d8d8d8d-0000-4000-8000-000000000002")
	if err := s.Hook("%7", "/tmp/tmux-501/elsewhere,1,0", []byte(other)); err != nil {
		t.Fatal(err)
	}
	if x := board(t, s, "8d8d8d8d-0000-4000-8000-000000000002"); x.Owned {
		t.Fatalf("matched a pane on another tmux server: %+v", x)
	}
	if x := board(t, s, fixtureID); x.Status != Working {
		t.Fatalf("an event from another server changed the Console's session: %+v", x)
	}
	if err := s.Hook("%7", ourTmux, []byte(newID)); err != nil {
		t.Fatal(err)
	}
	if len(s.List()) != 2 {
		t.Fatalf("the new id made a row of its own: %+v", s.List())
	}
	if x := board(t, s, fixtureID); x.Status != Done {
		t.Fatalf("got %+v", x)
	}
	// Its pane ends: it stays on the board as Ended, and opens no terminal.
	s.mu.Lock()
	x := *s.sessions[fixtureID]
	delete(s.sessions, fixtureID)
	s.endOwned(x)
	s.mu.Unlock()
	if x := board(t, s, fixtureID); !x.Owned || x.Status != Ended || x.Tmux != "" {
		t.Fatalf("got %+v", x)
	}
	if _, ok := s.Get(fixtureID); ok {
		t.Fatal("an ended session still opens a terminal")
	}
}

func writeTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	lineToolUse   = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"find /"}}]}}`
	lineRejected  = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"The user doesn't want to proceed with this tool use."}]}}`
	lineInterrupt = `{"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`
	lineReply     = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Still going"}]}}`
)

// Esc fires no hook: the transcript's last entry says it was interrupted.
func TestInterruptReadFromTranscript(t *testing.T) {
	s, c := newTestSupervisor(t)
	home := t.TempDir()
	tr := filepath.Join(home, ".claude/projects/-alpha", fixtureID+".jsonl")
	hook(t, s, "", "02-prompt.json", home)
	hook(t, s, "", "03-pretool.json", home)
	writeTranscript(t, tr, lineToolUse)
	c.add(10 * time.Second)
	future := c.now().Add(time.Second)
	_ = os.Chtimes(tr, future, future)
	s.check(context.Background(), false)
	if x := board(t, s, fixtureID); x.Status != Working {
		t.Fatalf("no interrupt yet: %+v", x)
	}
	writeTranscript(t, tr, lineToolUse, lineRejected, lineInterrupt)
	future = future.Add(time.Second)
	_ = os.Chtimes(tr, future, future)
	s.check(context.Background(), false)
	if x := board(t, s, fixtureID); x.Status != Done || x.Detail != "Interrupted" {
		t.Fatalf("got %+v", x)
	}
}

// A long tool run (PreToolUse, no PostToolUse yet) stays Working however quiet; with no tool running,
// silence and an untouched transcript make it Done.
func TestSilenceAndOpenTools(t *testing.T) {
	s, c := newTestSupervisor(t)
	home := t.TempDir()
	hook(t, s, "", "02-prompt.json", home)
	hook(t, s, "", "03-pretool.json", home)
	c.add(10 * time.Minute)
	s.check(context.Background(), false)
	if x := board(t, s, fixtureID); x.Status != Working {
		t.Fatalf("a running tool went quiet: %+v", x)
	}
	hook(t, s, "", "06-posttool.json", home)
	c.add(30 * time.Second)
	s.check(context.Background(), false)
	if x := board(t, s, fixtureID); x.Status != Working {
		t.Fatalf("too early: %+v", x)
	}
	c.add(31 * time.Second)
	s.check(context.Background(), false)
	if x := board(t, s, fixtureID); x.Status != Done {
		t.Fatalf("got %+v", x)
	}
	// A killed claude sends no SessionEnd: two silent hours end it.
	c.add(2 * time.Hour)
	s.check(context.Background(), false)
	if x := board(t, s, fixtureID); x.Status != Ended {
		t.Fatalf("got %+v", x)
	}
	// A resumed session comes back.
	hook(t, s, "", "01-startup.json", home)
	if x := board(t, s, fixtureID); x.Status != Done {
		t.Fatalf("got %+v", x)
	}
}

func TestDetailIsOneShortLine(t *testing.T) {
	long := strings.Repeat("é", 300)
	if got := oneLine("\n\n  " + long + "\nsecond"); len([]rune(got)) != detailMax || !strings.HasSuffix(got, "…") {
		t.Fatalf("got %d runes", len([]rune(got)))
	}
}

// A session waiting on the owner is never ended by silence: a prompt left overnight still needs them.
func TestNeedsYouOutlastsSilence(t *testing.T) {
	s, c := newTestSupervisor(t)
	hook(t, s, "", "02-prompt.json", "/h")
	hook(t, s, "", "04-permission.json", "/h")
	c.add(12 * time.Hour)
	s.check(context.Background(), false)
	if x := board(t, s, fixtureID); x.Status != NeedsYou {
		t.Fatalf("got %+v", x)
	}
}

func TestAnOutsideSessionOnAnotherServerKeepsItsPaneAndServer(t *testing.T) {
	s, _ := newTestSupervisor(t)
	const owned = "aaaaaaaa-0000-4000-8000-000000000001"
	s.mu.Lock()
	s.sessions[owned] = &Session{ID: owned, Project: "/p", Tmux: Prefix + owned[:8]}
	s.panes[owned] = "%7"
	s.mu.Unlock()
	if err := s.Hook("%7", "/tmp/other/sock,1,0", fixture(t, "02-prompt.json", "/Users/owner")); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.others[fixtureID]
	if o == nil || o.t.pane != "%7" || o.t.server != "/tmp/other/sock" {
		t.Fatalf("outside session %+v", o)
	}
	if s.tracks[owned] != nil && s.tracks[owned].status == Working {
		t.Fatalf("the owned session took the event of another server's pane: %+v", s.tracks[owned])
	}
}

func TestAnOutsideSessionOnTheConsolesServerKeepsServer(t *testing.T) {
	s, _ := newTestSupervisor(t)
	hook(t, s, "%3", "02-prompt.json", "/Users/owner")
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.others[fixtureID]; o == nil || o.t.pane != "%3" || o.t.server != ourSocket {
		t.Fatalf("outside session %+v", o)
	}
}

func TestHookWithoutTmuxKeepsNoPane(t *testing.T) {
	s, _ := newTestSupervisor(t)
	if err := s.Hook("", "", fixture(t, "02-prompt.json", "/Users/owner")); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.others[fixtureID]; o == nil || o.t.pane != "" || o.t.server != "" {
		t.Fatalf("outside session %+v", o)
	}
}

func TestAnUnusableServerPathIsNotKept(t *testing.T) {
	for _, tmux := range []string{"relative/sock,1,0", "/tmp/a\x00b,1,0"} {
		s, _ := newTestSupervisor(t)
		if err := s.Hook("%7", tmux, fixture(t, "02-prompt.json", "/Users/owner")); err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		if o := s.others[fixtureID]; o == nil || o.t.pane != "" || o.t.server != "" {
			t.Fatalf("%q: outside session %+v", tmux, o)
		}
		s.mu.Unlock()
	}
}

// checkWithFakeTmux runs check(panesToo) on a Supervisor whose tmux says every pane is gone, and
// reports the outside session's status and whether tmux was asked at all.
func checkWithFakeTmux(t *testing.T, socket, tmux string) (Status, bool) {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\necho \"can't find pane\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	s := New(Options{Now: c.now, Programs: hostprog.InDir(bin)})
	s.socket = socket
	if err := s.Hook("%7", tmux, fixture(t, "02-prompt.json", "/Users/owner")); err != nil {
		t.Fatal(err)
	}
	s.check(context.Background(), true)
	_, err := os.Stat(log)
	return board(t, s, fixtureID).Status, err == nil
}

func TestCheckDoesNotProbeAPaneOnAnotherServer(t *testing.T) {
	for name, socket := range map[string]string{"console socket known": ourSocket, "console socket unknown": ""} {
		t.Run(name, func(t *testing.T) {
			other := filepath.Join(t.TempDir(), "sock") // there, but not a socket of the owner's
			if err := os.WriteFile(other, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			st, probed := checkWithFakeTmux(t, socket, other+",1,0")
			if probed || st == Ended {
				t.Fatalf("probed=%v status=%s", probed, st)
			}
		})
	}
}

func TestCheckEndsAnOutsideSessionWhoseOwnServerLostItsPane(t *testing.T) {
	st, probed := checkWithFakeTmux(t, ourSocket, ourTmux)
	if !probed || st != Ended {
		t.Fatalf("probed=%v status=%s", probed, st)
	}
}
