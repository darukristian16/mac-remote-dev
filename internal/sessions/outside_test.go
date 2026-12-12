package sessions

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// newServer starts a private tmux server on a socket of its own and returns the socket and a runner.
func newServer(t *testing.T) (string, func(args ...string) string) {
	t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("", "ot")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s")
	run := func(args ...string) string {
		out, err := exec.Command(real, append([]string{"-S", sock, "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() {
		_ = exec.Command(real, "-S", sock, "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	run("new-session", "-d", "-s", "base", "sleep 600")
	return sock, run
}

// outsideSupervisor is a Supervisor whose tmux is the real one, with an outside session hooked from
// pane on server.
func outsideSupervisor(t *testing.T, server, pane string) *Supervisor {
	t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	c := &clock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	s := New(Options{Now: c.now, Programs: hostprog.Programs{hostprog.Tmux: real}})
	s.socket = ourSocket
	if err := s.Hook(pane, server+",1,0", fixture(t, "02-prompt.json", "/Users/owner")); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCheckSocketAcceptsOwnSocket(t *testing.T) {
	sock, _ := newServer(t)
	if err := checkSocket(sock, os.Getuid()); err != nil {
		t.Fatal(err)
	}
}

func TestCheckSocketRefusesRegularFileSymlinkAndWritableSocket(t *testing.T) {
	sock, run := newServer(t)
	dir := filepath.Dir(sock)
	t.Run("regular file", func(t *testing.T) {
		p := filepath.Join(dir, "file")
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if checkSocket(p, os.Getuid()) == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("symlink", func(t *testing.T) {
		p := filepath.Join(dir, "link")
		if err := os.Symlink(sock, p); err != nil {
			t.Fatal(err)
		}
		if checkSocket(p, os.Getuid()) == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("writable socket", func(t *testing.T) {
		_ = run
		if err := os.Chmod(sock, 0o666); err != nil {
			t.Fatal(err)
		}
		if checkSocket(sock, os.Getuid()) == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("other owner", func(t *testing.T) {
		if err := os.Chmod(sock, 0o700); err != nil {
			t.Fatal(err)
		}
		if checkSocket(sock, os.Getuid()+1) == nil {
			t.Fatal("accepted")
		}
	})
}

func TestInspectReadsAPane(t *testing.T) {
	sock, run := newServer(t)
	pane := run("new-window", "-P", "-F", "#{pane_id}", "sleep 600")
	settle(run, pane, "sleep 600")
	s := outsideSupervisor(t, sock, pane)
	f, ok := s.inspect(context.Background(), sock, pane)
	if !ok || !f.Exists || f.Command != "sleep" || f.Panes != 1 || !f.Active {
		t.Fatalf("ok=%v %+v", ok, f)
	}
}

func TestInspectNamesAPaneThatIsGone(t *testing.T) {
	sock, _ := newServer(t)
	s := outsideSupervisor(t, sock, "%1")
	f, ok := s.inspect(context.Background(), sock, "%999")
	if !ok || f.Exists {
		t.Fatalf("ok=%v %+v", ok, f)
	}
}

func TestRefusalTexts(t *testing.T) {
	sock, _ := newServer(t)
	notSocket := filepath.Join(filepath.Dir(sock), "file")
	if err := os.WriteFile(notSocket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := newTestSupervisor(t)
	live := paneFacts{Exists: true, Command: "2.1.346", Panes: 1, Active: true, Session: "work"}
	with := func(f func(*paneFacts)) paneFacts { g := live; f(&g); return g }
	cases := []struct {
		name, server string
		f            paneFacts
		want         string
	}{
		{"fine", sock, live, ""},
		{"foreign server", notSocket, live, "This tmux server is not the owner's"},
		{"server gone", filepath.Join(filepath.Dir(sock), "gone"), live, "Claude is no longer in this pane"},
		{"gone", sock, with(func(f *paneFacts) { f.Exists = false }), "Claude is no longer in this pane"},
		{"shell", sock, with(func(f *paneFacts) { f.Command = "zsh" }), "Claude is no longer in this pane"},
		{"console session", sock, with(func(f *paneFacts) { f.Session = "cs-1234abcd" }), "This is a Console session: open it from its own row"},
		{"shared", sock, with(func(f *paneFacts) { f.Panes, f.Active = 2, false }), "Claude shares its window with other panes"},
		{"console view", sock, with(func(f *paneFacts) { f.Session = "cv-1234abcd" }), "This is a Console view"},
		{"own server needs no check", ourSocket, live, ""},
	}
	for _, c := range cases {
		if got := s.refusal(c.server, c.f); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAtShell(t *testing.T) {
	for cmd, want := range map[string]bool{"zsh": true, "-zsh": true, "bash": true, "sh": true, "2.1.346": false, "claude": false, "node": false} {
		if atShell(cmd) != want {
			t.Errorf("atShell(%q) != %v", cmd, want)
		}
	}
}

func TestBoardShowsOpenableForACheckedOutsideSession(t *testing.T) {
	sock, run := newServer(t)
	pane := run("new-window", "-P", "-F", "#{pane_id}", "sleep 600")
	settle(run, pane, "sleep 600")
	s := outsideSupervisor(t, sock, pane)
	if x := board(t, s, fixtureID); x.Openable || x.Why != "" {
		t.Fatalf("before the check: %+v", x)
	}
	s.check(context.Background(), true)
	if x := board(t, s, fixtureID); !x.Openable || x.Why != "" {
		t.Fatalf("%+v", x)
	}
}

func TestBoardSaysStartedOutsideTmuxWithoutAPane(t *testing.T) {
	s, _ := newTestSupervisor(t)
	hook(t, s, "", "02-prompt.json", "/h")
	s.check(context.Background(), true)
	if x := board(t, s, fixtureID); x.Openable || x.Why != "Started outside tmux" {
		t.Fatalf("%+v", x)
	}
}

func TestBoardShowsTheReasonWhenRefused(t *testing.T) {
	sock, run := newServer(t)
	pane := run("new-window", "-P", "-F", "#{pane_id}", "sleep 600")
	settle(run, pane, "sleep 600")
	run("split-window", "-t", pane, "sleep 600") // the new pane is active, Claude's is not
	s := outsideSupervisor(t, sock, pane)
	s.check(context.Background(), true)
	if x := board(t, s, fixtureID); x.Openable || x.Why != "Claude shares its window with other panes" {
		t.Fatalf("%+v", x)
	}
}

func TestBoardRefusesAnotherUsersTmuxWithoutRunningIt(t *testing.T) {
	s, _ := newTestSupervisor(t)
	notSocket := filepath.Join(t.TempDir(), "sock") // a file: what a socket of another user also fails
	if err := os.WriteFile(notSocket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Hook("%7", notSocket+",1,0", fixture(t, "02-prompt.json", "/h")); err != nil {
		t.Fatal(err)
	}
	s.check(context.Background(), true)
	if x := board(t, s, fixtureID); x.Openable || x.Why != "This tmux server is not the owner's" || x.Status == Ended {
		t.Fatalf("%+v", x)
	}
}

func TestShellInThePaneEndsTheSession(t *testing.T) {
	sock, run := newServer(t)
	pane := run("new-window", "-P", "-F", "#{pane_id}", "sh")
	s := outsideSupervisor(t, sock, pane)
	s.check(context.Background(), true)
	if x := board(t, s, fixtureID); x.Status != Ended || x.Openable || x.Why != "" {
		t.Fatalf("%+v", x)
	}
}
