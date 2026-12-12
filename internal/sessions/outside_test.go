package sessions

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// newServer starts a private tmux server on a socket of its own and returns the socket and a runner.
func newServer(t *testing.T) (string, func(args ...string) string) {
	return startServer(t, nil)
}

// startServer is newServer; start, if not nil, changes the command that starts the server. Its first
// session runs a command, not a shell.
func startServer(t *testing.T, start func(*exec.Cmd)) (string, func(args ...string) string) {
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
	cmd := exec.Command(real, "-S", sock, "-f", "/dev/null", "new-session", "-d", "-s", "base", "sleep", "600")
	if start != nil {
		start(cmd)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tmux new-session: %v: %s", err, out)
	}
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

// socketIn listens on a unix socket with the given mode in a new folder with the given mode. The
// names are short: a socket path is length-limited.
func socketIn(t *testing.T, dirMode, sockMode os.FileMode) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "cs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if err := os.Chmod(sock, sockMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		t.Fatal(err)
	}
	return sock
}

func TestCheckSocketJudgesAWritableSocketByItsFolder(t *testing.T) {
	cases := []struct {
		name              string
		dirMode, sockMode os.FileMode
		ok                bool
	}{
		{"group-writable in a private folder", 0o700, 0o660, true},
		{"group-writable in a group-readable folder", 0o750, 0o660, false},
		{"group-writable in a folder others can search", 0o701, 0o660, false},
		{"world-writable in a private folder", 0o700, 0o662, false},
		{"not group-writable needs no private folder", 0o755, 0o600, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkSocket(socketIn(t, c.dirMode, c.sockMode), os.Getuid())
			if (err == nil) != c.ok {
				t.Fatalf("err = %v, want accepted = %v", err, c.ok)
			}
		})
	}
}

func TestCheckSocketRefusesAGroupWritableSocketInASymlinkedFolder(t *testing.T) {
	sock := socketIn(t, 0o700, 0o660)
	links, err := os.MkdirTemp("", "cl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(links) })
	link := filepath.Join(links, "d")
	if err := os.Symlink(filepath.Dir(sock), link); err != nil {
		t.Fatal(err)
	}
	if checkSocket(filepath.Join(link, "s"), os.Getuid()) == nil {
		t.Fatal("accepted")
	}
}

// A server named with -L (like the default one) gets a group-writable socket in tmux's private folder.
func TestCheckSocketAcceptsARealTmuxNamedSocket(t *testing.T) {
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	name := "cvt" + strconv.Itoa(os.Getpid())
	run := func(args ...string) string {
		out, err := exec.Command(real, append([]string{"-L", name, "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	var sock string
	t.Cleanup(func() {
		_ = exec.Command(real, "-L", name, "kill-server").Run()
		if sock != "" {
			_ = os.Remove(sock) // tmux can leave the file behind
		}
	})
	run("new-session", "-d", "sleep 30")
	sock = run("display-message", "-p", "#{socket_path}")
	fi, err := os.Lstat(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("socket mode %v", fi.Mode().Perm())
	if err := checkSocket(sock, os.Getuid()); err != nil {
		t.Fatal(err)
	}
}

func TestInspectReadsAPane(t *testing.T) {
	sock, run := newServer(t)
	pane := run("new-window", "-P", "-F", "#{pane_id}", "sleep 600")
	settle(run, pane, "sleep 600")
	s := outsideSupervisor(t, sock, pane)
	f, ok := s.inspect(context.Background(), sock, pane)
	if !ok || !f.Exists || f.Command != "sleep" || f.Panes != 1 || !f.Active || f.Dead || f.View {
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
		{"shared, Claude active", sock, with(func(f *paneFacts) { f.Panes, f.Active = 2, true }), "Claude shares its window with other panes"},
		{"dead", sock, with(func(f *paneFacts) { f.Dead = true }), "Claude is no longer in this pane"},
		{"console view", sock, with(func(f *paneFacts) { f.Session, f.View = "cv-1234abcd", true }), "This is a Console view"},
		{"the owner's cv- session", sock, with(func(f *paneFacts) { f.Session = "cv-site" }), ""},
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
	if x := board(t, s, fixtureID); x.Openable || x.Why != "Started outside tmux. Start it with the cc alias to open it here." {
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

// The page reads the board again only when told: also when tmux says whether an outside session can
// open, which no status change goes with.
func TestAnAnswerAboutOpeningTellsTheBoard(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s := outsideSupervisor(t, sock, pane)
	told := 0
	s.o.OnChange = func() { told++ }
	s.check(context.Background(), true)
	if told != 1 {
		t.Fatalf("first check told the board %d times, want 1", told)
	}
	s.check(context.Background(), true)
	if told != 1 {
		t.Fatalf("a check that learned nothing new told the board (%d)", told)
	}
	run("split-window", "-t", pane, "sleep 600") // the new pane is the active one
	if _, _, err := s.OpenView(context.Background(), fixtureID); !errors.Is(err, ErrRefused) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if told != 2 {
		t.Fatalf("a refused Open with a new reason told the board %d times in all, want 2", told)
	}
}

// A socket is named one way only: a path that needs cleaning is refused, though it reaches the socket.
func TestCheckSocketRefusesAPathThatIsNotClean(t *testing.T) {
	sock, _ := newServer(t)
	dir, name := filepath.Dir(sock), filepath.Base(sock)
	for _, p := range []string{dir + "/./" + name, dir + "//" + name, dir + "/../" + filepath.Base(dir) + "/" + name} {
		if checkSocket(p, os.Getuid()) == nil {
			t.Errorf("accepted %q", p)
		}
	}
}
