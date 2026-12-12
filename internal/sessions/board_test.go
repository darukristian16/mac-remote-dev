package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBoardOutlivesTheConsoleAndARebootEndsEverySession(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	file := filepath.Join(t.TempDir(), "state", "sessions.json")
	booted := func(at time.Time) func() time.Time { return func() time.Time { return at } }
	opts := func(boot time.Time) Options {
		return Options{Now: c.now, Board: file, Boot: booted(boot), ProjectOf: func(cwd string) string { return strings.TrimSuffix(cwd, "/sub") }}
	}
	longAgo := c.t.Add(-24 * time.Hour)

	s := New(opts(longAgo))
	home := t.TempDir()
	// A session outside the Console, working; a Console session running; one that ended.
	if err := s.Hook("", "", fixture(t, "02-prompt.json", home)); err != nil {
		t.Fatal(err)
	}
	const run, gone = "aaaaaaaa-0000-4000-8000-000000000001", "bbbbbbbb-0000-4000-8000-000000000002"
	s.mu.Lock()
	s.sessions[run] = &Session{ID: run, Project: "/p", Started: c.t, Tmux: Prefix + run[:8]}
	s.endOwned(Session{ID: gone, Project: "/p", Worktree: "console-bbbbbbbb", Started: c.t})
	s.mu.Unlock()
	s.notify()
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("board file: %v %v", fi, err)
	}

	// A restarted Console: the outside session as it was; Console sessions Ended until tmux shows them
	// running (Sync adopts them).
	r := New(opts(longAgo))
	if x := board(t, r, fixtureID); x.Status != Working || x.Owned {
		t.Fatalf("outside after restart %+v", x)
	}
	if x := board(t, r, run); x.Status != Ended || !x.Owned || x.Tmux != "" {
		t.Fatalf("running Console session after restart %+v", x)
	}
	if x := board(t, r, gone); x.Status != Ended || !x.Owned || x.Worktree != "console-bbbbbbbb" {
		t.Fatalf("ended after restart %+v", x)
	}

	// After a reboot: everything heard of before it is Ended.
	r = New(opts(c.t.Add(time.Minute)))
	for _, x := range r.List() {
		if x.Status != Ended {
			t.Fatalf("after a reboot %+v", x)
		}
	}
	if len(r.List()) != 3 {
		t.Fatalf("board %+v", r.List())
	}
}

func TestABrokenBoardFileIsAnEmptyBoard(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(file, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l := New(Options{Board: file}).List(); len(l) != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestBoardFileKeepsPaneAndServerOfAnOutsideSession(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	file := filepath.Join(t.TempDir(), "state", "sessions.json")
	opts := Options{Now: c.now, Board: file, Boot: func() time.Time { return c.t.Add(-time.Hour) }}
	s := New(opts)
	if err := s.Hook("%7", "/tmp/other/sock,1,0", fixture(t, "02-prompt.json", t.TempDir())); err != nil {
		t.Fatal(err)
	}
	s.save()
	r := New(opts)
	r.mu.Lock()
	o := r.others[fixtureID]
	r.mu.Unlock()
	if o == nil || o.t.pane != "%7" || o.t.server != "/tmp/other/sock" {
		t.Fatalf("after restart %+v", o)
	}
	api, err := json.Marshal(r.List())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(api), "%7") || strings.Contains(string(api), "/tmp/other/sock") {
		t.Fatalf("the API shows where the session runs: %s", api)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), `"pane":"%7"`) || !strings.Contains(string(b), `"server":"/tmp/other/sock"`) {
		t.Fatalf("board file %s", b)
	}
}
