package sessions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// The view tests run two real tmux servers: the Console's own one (a wrapper that runs tmux on a
// private -L socket, as Programs[Tmux]) and an "owner" one on a -S socket (newServer). Neither is the
// owner's real tmux.

const viewName = "cv-5b0c2a8e" // fixtureID's view

var ownServers atomic.Int64

// viewSupervisor is a Supervisor whose own tmux server is private to the test. run runs tmux on it.
func viewSupervisor(t *testing.T) (*Supervisor, func(args ...string) string) {
	t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "tmux")
	name := fmt.Sprintf("cvt%d-%d", os.Getpid(), ownServers.Add(1))
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexec "+real+" -L "+name+" -f /dev/null \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		out, err := exec.Command(wrapper, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("own tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	var sock string
	t.Cleanup(func() {
		_ = exec.Command(wrapper, "kill-server").Run()
		if sock != "" {
			_ = os.Remove(sock) // tmux can leave the file behind
		}
	})
	run("new-session", "-d", "-s", "base", "sleep 600")
	sock = run("display-message", "-p", "-t", "base:", "#{socket_path}")
	s := New(Options{Programs: hostprog.Programs{hostprog.Tmux: wrapper}, Poll: 50 * time.Millisecond, ViewPoll: 50 * time.Millisecond})
	s.socket = sock
	return s, run
}

// hookFrom reports fixtureID's session from pane on server, as `console hook` would.
func hookFrom(t *testing.T, s *Supervisor, server, pane string) {
	t.Helper()
	if err := s.Hook(pane, server+",1,0", fixture(t, "02-prompt.json", "/Users/owner")); err != nil {
		t.Fatal(err)
	}
}

// ownerSession makes the owner's "odoo-dev" session: a shell window (current) and Claude's window
// running cmd. It returns Claude's pane.
func ownerSession(run func(args ...string) string, cmd string) string {
	run("new-session", "-d", "-s", "odoo-dev", "-n", "shell", "sleep", "600")
	pane := run("new-window", "-t", "odoo-dev:", "-n", "claude", "-P", "-F", "#{pane_id}", cmd)
	run("select-window", "-t", "odoo-dev:shell")
	settle(run, pane, cmd)
	return pane
}

// settle waits a little for pane to run cmd: tmux starts it through the shell, which shows as the
// pane's command until it has exec'd.
func settle(run func(args ...string) string, pane, cmd string) {
	want, _, _ := strings.Cut(cmd, " ")
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if run("display-message", "-p", "-t", pane, "#{pane_current_command}") == want {
			return
		}
	}
}

// layout is a server's sessions and their windows, current ones marked, without views.
func layout(run func(args ...string) string) string {
	var out []string
	for _, l := range strings.Split(run("list-windows", "-a", "-F", "#{session_name} #{window_id} #{window_index} #{window_active}"), "\n") {
		if !strings.HasPrefix(l, consoleViewName) {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

func sessionNames(run func(args ...string) string) []string {
	return strings.Split(run("list-sessions", "-F", "#{session_name}"), "\n")
}

func hasSession(run func(args ...string) string, name string) bool {
	return slices.Contains(sessionNames(run), name)
}

func views(run func(args ...string) string) []string {
	var out []string
	for _, n := range sessionNames(run) {
		if strings.HasPrefix(n, consoleViewName) {
			out = append(out, n)
		}
	}
	return out
}

// eventually fails the test unless ok becomes true within d.
func eventually(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for !ok() {
		if time.Now().After(end) {
			t.Fatalf("not within %v: %s", d, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestOpenViewOnAnotherServerLeavesTheOwnersTmuxAsItWas(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, own := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	before := layout(run)
	ctx := context.Background()

	v, left, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Server != sock || v.Name != viewName {
		t.Fatalf("%+v", v)
	}
	if got := layout(run); got != before {
		t.Fatalf("the owner's tmux changed:\n%s\nwas:\n%s", got, before)
	}
	if views(own) != nil {
		t.Fatalf("a view on the Console's server: %v", views(own))
	}
	for opt, want := range map[string]string{"status": "off", "prefix": "None", "prefix2": "None", "key-table": "cvnone", "detach-on-destroy": "on"} {
		if got := run("show-options", "-v", "-t", "="+viewName+":", opt); got != want {
			t.Errorf("%s is %q, want %q", opt, got, want)
		}
	}
	for opt, want := range map[string]string{"status": "on", "prefix": "C-b", "key-table": "root"} {
		if got := run("show-options", "-gv", opt); got != want {
			t.Errorf("global %s is %q, want %q", opt, got, want)
		}
	}
	if got, want := run("display-message", "-p", "-t", "="+viewName+":", "#{window_id}"),
		run("display-message", "-p", "-t", pane, "#{window_id}"); got != want {
		t.Fatalf("the view shows window %s, Claude is in %s", got, want)
	}
	if isClosed(left) {
		t.Fatal("left closed while Claude is there")
	}
	s.CloseView(ctx, v)
	if hasSession(run, viewName) {
		t.Fatal("the view outlived its last user")
	}
	if got := layout(run); got != before {
		t.Fatalf("the owner's tmux changed after close:\n%s\nwas:\n%s", got, before)
	}
}

func TestOpenViewOnTheConsolesOwnServer(t *testing.T) {
	s, own := viewSupervisor(t)
	pane := ownerSession(own, "sleep 600")
	hookFrom(t, s, s.socket, pane)
	before := layout(own)
	ctx := context.Background()
	v, _, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Server != "" || v.Name != viewName {
		t.Fatalf("%+v", v)
	}
	if got := own("show-options", "-v", "-t", "="+viewName+":", "status"); got != "off" {
		t.Fatalf("status %q", got)
	}
	if got := layout(own); got != before {
		t.Fatalf("the owner's session changed:\n%s\nwas:\n%s", got, before)
	}
	s.CloseView(ctx, v)
	if hasSession(own, viewName) {
		t.Fatal("the view outlived its last user")
	}
}

// term is a terminal attached to a tmux session, the way the Terminal screen attaches.
type term struct {
	cmd *exec.Cmd
	pty *os.File
}

// attach attaches a terminal to session name on the tmux server at sock and drains what it draws.
func attach(t *testing.T, sock, name string) term {
	t.Helper()
	real, _ := exec.LookPath("tmux")
	cmd := exec.Command(real, "-S", sock, "attach-session", "-t", "="+name)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") && !strings.HasPrefix(e, "TERM=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 29, Cols: 100})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, f) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = f.Close() })
	return term{cmd: cmd, pty: f}
}

// attachSeeing is attach that keeps what the terminal was sent; seen reads it so far.
func attachSeeing(t *testing.T, sock, name string) (seen func() string) {
	t.Helper()
	real, _ := exec.LookPath("tmux")
	cmd := exec.Command(real, "-S", sock, "attach-session", "-t", "="+name)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") && !strings.HasPrefix(e, "TERM=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 29, Cols: 100})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var b strings.Builder
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			mu.Lock()
			b.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = f.Close() })
	return func() string { mu.Lock(); defer mu.Unlock(); return b.String() }
}

// press writes keys as one burst, as a terminal sends one key, and gives tmux time to act on them.
func (c term) press(t *testing.T, keys string) {
	t.Helper()
	if _, err := c.pty.Write([]byte(keys)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
}

func attached(run func(args ...string) string, name string) bool {
	return run("display-message", "-p", "-t", "="+name+":", "#{session_attached}") != "0"
}

// clientSession is the session the client c is attached to now.
func clientSession(run func(args ...string) string, c term) string {
	for _, l := range strings.Split(run("list-clients", "-F", "#{client_pid}\t#{client_session}"), "\n") {
		if pid, name, _ := strings.Cut(l, "\t"); pid == strconv.Itoa(c.cmd.Process.Pid) {
			return name
		}
	}
	return ""
}

func TestViewKeysStayOnClaudesWindow(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "cat -v")
	// As in the owner's tmux.conf: keys that would take the Phone's client to another session or
	// window, or show a list of them.
	run("bind-key", "-n", "M-Right", "switch-client", "-n")
	run("bind-key", "-n", "M-s", "choose-tree")
	run("bind-key", "-n", "M-n", "next-window")
	claudeWin := run("display-message", "-p", "-t", pane, "#{window_id}")

	// Without the lock, the owner's binding takes the client of a session showing Claude's window to
	// another session: the test can see a move.
	run("new-session", "-d", "-s", "plain", "sleep", "600", ";", "link-window", "-k", "-s", claudeWin, "-t", "=plain:^")
	c := attach(t, sock, "plain")
	eventually(t, 3*time.Second, "plain attached", func() bool { return attached(run, "plain") })
	c.press(t, "\x1b[1;3C")
	if got := clientSession(run, c); got == "plain" || got == "" {
		t.Fatalf("control: Alt-Right left an unlocked client on %q; the test cannot see a move", got)
	}
	_ = c.cmd.Process.Kill()
	run("kill-session", "-t", "=plain")

	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v, _, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	c = attach(t, sock, v.Name)
	eventually(t, 3*time.Second, "view attached", func() bool { return attached(run, v.Name) })
	before := layout(run)
	for _, k := range []string{"\x1b[1;3C", "\x1bs", "\x1bn", "\x02n", "\x02s", "\x1b[Z", "hi", "\r"} {
		c.press(t, k)
	}
	if got := clientSession(run, c); got != v.Name {
		t.Fatalf("the Phone's client went to session %q", got)
	}
	if got := run("display-message", "-p", "-t", "="+v.Name+":", "#{window_id} #{session_windows} #{pane_in_mode}"); got != claudeWin+" 1 0" {
		t.Fatalf("the view shows %s (window, windows, in a mode), want %s 1 0", got, claudeWin)
	}
	if got := layout(run); got != before {
		t.Fatalf("the owner's tmux changed:\n%s\nwas:\n%s", got, before)
	}
	eventually(t, 3*time.Second, "cat -v saw the keys", func() bool {
		return strings.Contains(run("capture-pane", "-p", "-t", pane), "^[[1;3C^[s^[n^Bn^Bs^[[Zhi")
	})

	// A client that drops (a browser gone, a Console killed) takes the view with it, and leaves
	// Claude's window to the owner.
	_ = c.cmd.Process.Kill()
	eventually(t, 3*time.Second, "the view went with its last client", func() bool { return !hasSession(run, v.Name) })
	if got := run("list-panes", "-t", "=odoo-dev:claude", "-F", "#{pane_id}"); got != pane {
		t.Fatalf("Claude's pane after the view went: %q", got)
	}
}

// Opening and closing views starts no shell on the owner's tmux server. A window tmux makes with no
// command runs the default shell as a login shell, and one it then discards can leave that shell
// running with no parent (measured, tmux 3.8: a session grouped with the owner's did so). The
// server's own log (-v) says what each pane it spawns runs, whether or not the process got to start.
func TestOpeningAViewStartsNoShell(t *testing.T) {
	logs := t.TempDir()
	sock, run := startServer(t, func(c *exec.Cmd) {
		c.Args = append([]string{c.Args[0], "-v"}, c.Args[1:]...)
		c.Dir = logs                                           // where the server writes its log
		c.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + logs} // the log lists it: none of the test's own
	})
	pane := ownerSession(run, "sleep 600")
	// A shell started from here on exits at once: even a failing run of this test leaves none.
	run("set-option", "-g", "default-shell", "/usr/bin/true")
	// spawns counts the panes the server spawned, and those it spawned with a command.
	spawns := func() (panes, commands int) {
		files, _ := filepath.Glob(filepath.Join(logs, "tmux-server-*.log"))
		for _, f := range files {
			b, _ := os.ReadFile(f)
			panes += strings.Count(string(b), " spawn_pane: shell=")
			commands += strings.Count(string(b), " spawn_pane: cmd=")
		}
		return panes, commands
	}
	panes0, commands0 := spawns()
	if panes0 == 0 || panes0 != commands0 {
		t.Fatalf("the log shows %d spawns, %d with a command: the test cannot read it", panes0, commands0)
	}
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	for range 3 {
		v, _, err := s.OpenView(ctx, fixtureID)
		if err != nil {
			t.Fatal(err)
		}
		s.CloseView(ctx, v)
	}
	panes, commands := spawns()
	if panes == panes0 {
		t.Fatal("opening a view spawned nothing: the test cannot see a spawn")
	}
	if shells := (panes - panes0) - (commands - commands0); shells != 0 {
		t.Fatalf("opening and closing 3 views started %d shells", shells)
	}
	// The log does show a pane that starts a shell.
	run("new-window", "-d", "-t", "=odoo-dev:")
	if p, c := spawns(); p-c != 1 {
		t.Fatalf("a window with no command: %d spawns, %d with a command", p-panes, c-commands)
	}
}

func TestTwoOpensShareOneViewAndTheLastCloseRemovesIt(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	v1, l1, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	v2, l2, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	if v1.Server != v2.Server || v1.Name != v2.Name || l1 != l2 {
		t.Fatalf("two views: %+v %+v", v1, v2)
	}
	if got := views(run); len(got) != 1 {
		t.Fatalf("views %v", got)
	}
	s.check(ctx, true) // the pane is in the view too: the row still opens
	if x := board(t, s, fixtureID); !x.Openable {
		t.Fatalf("with a view open: %+v", x)
	}
	s.CloseView(ctx, v1)
	if !hasSession(run, v1.Name) {
		t.Fatal("the first close removed a view still in use")
	}
	s.CloseView(ctx, v2)
	if hasSession(run, v1.Name) {
		t.Fatal("the last close left the view")
	}
	s.CloseView(ctx, v2) // one close too many does nothing
	if !hasSession(run, "odoo-dev") {
		t.Fatal("the owner's session went")
	}
}

func TestAViewGoneWithItsClientsIsMadeAgainOnTheNextOpen(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	v, _, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	run("kill-session", "-t", "="+v.Name) // as destroy-unattached does when its client drops
	v2, _, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	if got := run("show-options", "-v", "-t", "="+v.Name+":", "key-table"); got != "cvnone" {
		t.Fatalf("remade without its lock: key-table %q", got)
	}
	s.CloseView(ctx, v)
	s.CloseView(ctx, v2)
	if hasSession(run, v.Name) {
		t.Fatal("the view outlived its users")
	}
}

func TestViewClosesWhenClaudeLeaves(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sh")
	run("send-keys", "-t", pane, "sleep 600", "Enter") // Claude, in a shell the owner started
	eventually(t, 3*time.Second, "sleep runs", func() bool {
		return run("display-message", "-p", "-t", pane, "#{pane_current_command}") == "sleep"
	})
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	run("send-keys", "-t", pane, "C-c") // Claude quits: the pane is back at its shell
	eventually(t, 3*time.Second, "back at the shell", func() bool {
		return atShell(run("display-message", "-p", "-t", pane, "#{pane_current_command}"))
	})
	select {
	case <-left:
	case <-time.After(3*s.o.Poll + 300*time.Millisecond):
		t.Fatal("left did not close")
	}
	eventually(t, time.Second, "the view went", func() bool { return !hasSession(run, v.Name) })
	if !hasSession(run, "odoo-dev") {
		t.Fatal("the owner's session went")
	}
	s.CloseView(context.Background(), v) // after Claude left, closing is harmless
}

func TestViewClosesWhenThePaneIsGone(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	run("kill-pane", "-t", pane)
	select {
	case <-left:
	case <-time.After(3*s.o.Poll + 300*time.Millisecond):
		t.Fatal("left did not close")
	}
	eventually(t, time.Second, "the view went", func() bool { return !hasSession(run, v.Name) })
	if !hasSession(run, "odoo-dev") {
		t.Fatal("the owner's session went")
	}
}

// A SessionEnd of /clear (reason "clear") leaves Claude in the pane: the owner keeps working in the
// same view.
func TestViewStaysOpenAcrossClear(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	endFrom(t, s, sock, pane, fixtureID, "clear")
	time.Sleep(5 * s.o.ViewPoll)
	if isClosed(left) || !hasSession(run, v.Name) {
		t.Fatal("the SessionEnd of /clear closed the view")
	}
	run("kill-pane", "-t", pane) // the pane going still closes it
	select {
	case <-left:
	case <-time.After(3*s.o.Poll + 300*time.Millisecond):
		t.Fatal("left did not close")
	}
	eventually(t, time.Second, "the view went", func() bool { return !hasSession(run, v.Name) })
}

// After /clear the pane's new session id is a new row with a view of its own; the old view lives
// until its last user closes it, and closing it leaves the new one.
func TestClearMovesTheRowToANewViewWithoutLeaks(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	old, oldLeft, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	endFrom(t, s, sock, pane, fixtureID, "clear")
	const newID = "9a8b7c6d-0000-4000-8000-000000000001"
	start := strings.ReplaceAll(string(fixture(t, "01-startup.json", "/Users/owner")), fixtureID, newID)
	if err := s.Hook(pane, sock+",1,0", []byte(start)); err != nil {
		t.Fatal(err)
	}
	nv, newLeft, err := s.OpenView(ctx, newID)
	if err != nil {
		t.Fatal(err)
	}
	if nv.Name != "cv-9a8b7c6d" || nv.Name == old.Name {
		t.Fatalf("new view %+v, old %+v", nv, old)
	}
	if got := views(run); len(got) != 2 {
		t.Fatalf("views %v", got)
	}
	s.CloseView(ctx, old)
	if hasSession(run, old.Name) || !hasSession(run, nv.Name) {
		t.Fatalf("after closing the old view: %v", views(run))
	}
	if isClosed(oldLeft) || isClosed(newLeft) {
		t.Fatal("Claude did not leave")
	}
	s.CloseView(ctx, nv)
	if views(run) != nil {
		t.Fatalf("views left: %v", views(run))
	}
	s.mu.Lock()
	n := len(s.views)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d views still counted", n)
	}
}

// A view is never handed to another session, and a session whose pane moved gets a view of its new
// pane; a close of the old view does not touch the new one.
func TestAViewBelongsToOneSessionAndPane(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	v, left, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("another session with the same first 8", func(t *testing.T) {
		const twin = "5b0c2a8e-ffff-4000-8000-000000000002"
		other := run("new-window", "-t", "odoo-dev:", "-P", "-F", "#{pane_id}", "sleep 600")
		settle(run, other, "sleep 600")
		ev := strings.ReplaceAll(string(fixture(t, "02-prompt.json", "/Users/owner")), fixtureID, twin)
		if err := s.Hook(other, sock+",1,0", []byte(ev)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.OpenView(ctx, twin); !errors.Is(err, ErrRefused) {
			t.Fatalf("got another session's view: %v", err)
		}
	})
	t.Run("pane moved", func(t *testing.T) {
		moved := run("new-window", "-t", "odoo-dev:", "-n", "moved", "-P", "-F", "#{pane_id}", "sleep 600")
		settle(run, moved, "sleep 600")
		hookFrom(t, s, sock, moved)
		nv, _, err := s.OpenView(ctx, fixtureID)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := run("display-message", "-p", "-t", "="+nv.Name+":", "#{window_id}"),
			run("display-message", "-p", "-t", moved, "#{window_id}"); got != want {
			t.Fatalf("the view shows %s, Claude is now in %s", got, want)
		}
		if !isClosed(left) {
			t.Fatal("the old view's users were not told it went")
		}
		s.CloseView(ctx, v) // the old open: must not count down the new view
		if !hasSession(run, nv.Name) {
			t.Fatal("closing the old view removed the new one")
		}
		s.CloseView(ctx, nv)
		if hasSession(run, nv.Name) {
			t.Fatal("the new view outlived its user")
		}
	})
}

// watcher is the done channel of the goroutine watching v, or nil if none.
func watcher(s *Supervisor, v View) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.views[viewKey(v)]; u != nil {
		return u.done
	}
	return nil
}

func TestViewWatcherStopsWithTheLastUserOrTheContext(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)

	t.Run("last close", func(t *testing.T) {
		v, left, err := s.OpenView(context.Background(), fixtureID)
		if err != nil {
			t.Fatal(err)
		}
		done := watcher(s, v)
		if done == nil || isClosed(done) {
			t.Fatal("no watcher")
		}
		s.CloseView(context.Background(), v)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("the watcher outlived the view")
		}
		if isClosed(left) {
			t.Fatal("a close is not Claude leaving")
		}
	})
	t.Run("context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		v, left, err := s.OpenView(ctx, fixtureID)
		if err != nil {
			t.Fatal(err)
		}
		done := watcher(s, v)
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("the watcher outlived its context")
		}
		if isClosed(left) {
			t.Fatal("a context ending is not Claude leaving")
		}
		s.CloseView(context.Background(), v)
		if hasSession(run, v.Name) {
			t.Fatal("the view outlived its users")
		}
	})
}

func TestOpenViewRefusesAForeignFileSocket(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	dir := filepath.Dir(sock)
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(sock, link); err != nil {
		t.Fatal(err)
	}
	for _, server := range []string{file, link} {
		s, own := viewSupervisor(t)
		hookFrom(t, s, server, pane)
		_, _, err := s.OpenView(context.Background(), fixtureID)
		if !errors.Is(err, ErrRefused) || err.Error() != "This tmux server is not the owner's" {
			t.Fatalf("%s: %v", server, err)
		}
		if views(run) != nil || views(own) != nil {
			t.Fatalf("%s: a view was made", server)
		}
	}
}

func TestOpenViewRefusesOnAnotherServersPaneId(t *testing.T) {
	sock, run := newServer(t)
	ownerSession(run, "sleep 600")
	s, own := viewSupervisor(t)
	var pane string
	for range 6 { // pane ids past any on the owner's server
		pane = own("new-window", "-t", "base:", "-P", "-F", "#{pane_id}", "sleep 600")
	}
	if strings.Contains(run("list-panes", "-a", "-F", "#{pane_id}"), pane) {
		t.Fatalf("%s is on the owner's server too", pane)
	}
	hookFrom(t, s, sock, pane) // says the owner's server, names a pane of the Console's
	_, _, err := s.OpenView(context.Background(), fixtureID)
	if !errors.Is(err, ErrRefused) || err.Error() != "Claude is no longer in this pane" {
		t.Fatal(err)
	}
	if views(run) != nil || views(own) != nil {
		t.Fatal("a view was made")
	}
}

func TestOpenViewRefusesWhatItCannotOpen(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	ctx := context.Background()
	t.Run("unknown", func(t *testing.T) {
		s, _ := viewSupervisor(t)
		if _, _, err := s.OpenView(ctx, fixtureID); !errors.Is(err, ErrRefused) {
			t.Fatal(err)
		}
	})
	t.Run("outside tmux", func(t *testing.T) {
		s, _ := viewSupervisor(t)
		hookFrom(t, s, "", "")
		if _, _, err := s.OpenView(ctx, fixtureID); !errors.Is(err, ErrRefused) || err.Error() != "Started outside tmux. Start it with the cc alias to open it here." {
			t.Fatal(err)
		}
	})
	t.Run("ended", func(t *testing.T) {
		s, _ := viewSupervisor(t)
		hookFrom(t, s, sock, pane)
		if err := s.Hook(pane, sock+",1,0", fixture(t, "09-end.json", "/Users/owner")); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.OpenView(ctx, fixtureID); !errors.Is(err, ErrRefused) || err.Error() != "Claude is no longer in this pane" {
			t.Fatal(err)
		}
	})
	t.Run("a Console session", func(t *testing.T) {
		s, _ := viewSupervisor(t)
		s.sessions[fixtureID] = &Session{ID: fixtureID, Tmux: "cs-5b0c2a8e"}
		if _, _, err := s.OpenView(ctx, fixtureID); !errors.Is(err, ErrRefused) || err.Error() != "This is a Console session: open it from its own row" {
			t.Fatal(err)
		}
	})
	t.Run("a view", func(t *testing.T) {
		s, _ := viewSupervisor(t)
		run("new-session", "-d", "-s", "cv-other", "sleep 600", ";", "set-option", "-t", "=cv-other:", "@console-view", "1")
		p := run("display-message", "-p", "-t", "cv-other:", "#{pane_id}")
		settle(run, p, "sleep 600")
		hookFrom(t, s, sock, p)
		if _, _, err := s.OpenView(ctx, fixtureID); !errors.Is(err, ErrRefused) || err.Error() != "This is a Console view" {
			t.Fatal(err)
		}
	})
	if got := views(run); len(got) != 1 || got[0] != "cv-other" {
		t.Fatalf("views %v", got)
	}
}

func TestSweepViewsKillsOnlyViews(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	other, elsewhere := newServer(t) // a server no session was reported from
	s, own := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	for _, r := range []func(args ...string) string{run, own, elsewhere} {
		r("new-session", "-d", "-s", "cv-12345678", "sleep 600", ";", "set-option", "-t", "=cv-12345678:", "@console-view", "1")
		r("new-session", "-d", "-s", "cvx", "sleep 600")
		r("new-session", "-d", "-s", "cv-site", "sleep 600") // the owner's own, named like a view
	}
	// A view showing Claude's window: swept, and the window stays the owner's.
	run("new-session", "-d", "-s", "cv-linked", "sleep", "600", ";", "set-option", "-t", "=cv-linked:", "@console-view", "1", ";",
		"link-window", "-k", "-s", "=odoo-dev:claude", "-t", "=cv-linked:^")
	s.SweepViews(context.Background())

	if got, want := sessionNames(run), []string{"base", "cv-site", "cvx", "odoo-dev"}; !slices.Equal(got, want) {
		t.Fatalf("owner's server: %v, want %v", got, want)
	}
	if got, want := sessionNames(own), []string{"base", "cv-site", "cvx"}; !slices.Equal(got, want) {
		t.Fatalf("Console's server: %v, want %v", got, want)
	}
	if got := views(elsewhere); len(got) != 2 {
		t.Fatalf("a server nobody reported was swept (%s): %v", other, got)
	}
	if got := run("list-panes", "-t", "=odoo-dev:claude", "-F", "#{pane_id}"); got != pane {
		t.Fatalf("Claude's pane: %q", got)
	}
}

func TestShutdownSweepsViewsAndLeavesOutsideSessions(t *testing.T) {
	// ADR 0005: Console off ends what the Console started, and nothing started elsewhere, on another
	// tmux server or on its own one (where the owner's terminals' tmux usually runs).
	for _, where := range []string{"another server", "the Console's own server"} {
		t.Run(where, func(t *testing.T) {
			sock, run := newServer(t)
			s, own := viewSupervisor(t)
			if where != "another server" {
				sock, run = s.socket, own
			}
			pane := ownerSession(run, "sleep 600")
			hookFrom(t, s, sock, pane)
			v, _, err := s.OpenView(context.Background(), fixtureID)
			if err != nil {
				t.Fatal(err)
			}
			done := watcher(s, v)
			before := layout(run)
			if err := s.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("a watcher outlived Console off")
			}
			if w := watcher(s, v); w != nil {
				t.Fatal("Console off kept counting a view")
			}
			if hasSession(run, v.Name) {
				t.Fatal("the view outlived Console off")
			}
			if got := layout(run); got != before {
				t.Fatalf("Console off changed the owner's tmux:\n%s\nwas:\n%s", got, before)
			}
			if got := run("list-panes", "-t", "=odoo-dev:claude", "-F", "#{pane_id}"); got != pane {
				t.Fatalf("Claude's pane: %q", got)
			}
			if !hasSession(own, "base") {
				t.Fatal("Console off ended a session on its server that it did not start")
			}
			if x := board(t, s, fixtureID); x.Status == Ended {
				t.Fatalf("Console off ended an outside session: %+v", x)
			}
		})
	}
}

func TestRunSweepsViewsFirst(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, own := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	// Left by an earlier Console, tagged as it tags them.
	run("new-session", "-d", "-s", viewName, "sleep", "600", ";", "set-option", "-t", "="+viewName+":", "@console-view", "1", ";",
		"link-window", "-k", "-s", "=odoo-dev:claude", "-t", "="+viewName+":^")
	own("new-session", "-d", "-s", "cv-87654321", "sleep 600", ";", "set-option", "-t", "=cv-87654321:", "@console-view", "1")
	// The owner's own, named like views.
	run("new-session", "-d", "-s", "cv-site", "sleep 600")
	own("new-session", "-d", "-s", "cv-site", "sleep 600")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	only := func(r func(args ...string) string) bool { v := views(r); return len(v) == 1 && v[0] == "cv-site" }
	eventually(t, 3*time.Second, "views swept", func() bool { return only(run) && only(own) })
	cancel()
	<-done
	if !hasSession(run, "odoo-dev") || !hasSession(own, "base") {
		t.Fatal("Run swept more than views")
	}
	if got := run("list-panes", "-t", "=odoo-dev:claude", "-F", "#{pane_id}"); got != pane {
		t.Fatalf("Claude's pane after the sweep: %q", got)
	}
	if err := s.Shutdown(context.Background()); err != nil { // Console off sweeps again
		t.Fatal(err)
	}
	if !only(run) || !only(own) {
		t.Fatalf("Console off swept the owner's cv-site: %v %v", views(run), views(own))
	}
}

// ---- deferred from the board's checks ------------------------------------------------------------

func TestAForeignSocketThatIsGoneReadsAsServerGone(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	run("kill-server")
	if _, err := os.Lstat(sock); err == nil {
		_ = os.Remove(sock)
	}
	if _, _, err := s.OpenView(context.Background(), fixtureID); !errors.Is(err, ErrRefused) || err.Error() != "Claude is no longer in this pane" {
		t.Fatal(err)
	}
	s.check(context.Background(), true)
	if x := board(t, s, fixtureID); x.Status != Ended {
		t.Fatalf("%+v", x)
	}
}

func TestAnUnreadablePaneIsNotProbedEveryPoll(t *testing.T) {
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho x >> "+calls+"\necho 'server exited unexpectedly' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Programs: hostprog.Programs{hostprog.Tmux: fake}})
	s.socket = ourSocket
	hookFrom(t, s, ourSocket, "%5")
	n := func() int { b, _ := os.ReadFile(calls); return strings.Count(string(b), "x") }
	ctx := context.Background()
	s.check(ctx, false)
	if n() != 1 {
		t.Fatalf("first check: %d probes", n())
	}
	for range 5 {
		s.check(ctx, false)
	}
	if n() != 1 {
		t.Fatalf("an unreadable pane was probed %d times in 6 checks", n())
	}
	s.check(ctx, true) // the periodic full check tries again
	if n() != 2 {
		t.Fatalf("full check: %d probes", n())
	}
}

// A stopping watcher is not a running one: a user who opens while the last one stops is watched.
func TestReopenWhileTheWatcherStopsIsWatched(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	gate, ending := make(chan struct{}), make(chan struct{}, 8)
	var once atomic.Bool
	s.onWatchEnd = func() {
		if once.CompareAndSwap(false, true) {
			ending <- struct{}{}
			<-gate // the first watcher is held between its stop and its end
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	if _, _, err := s.OpenView(ctx, fixtureID); err != nil {
		t.Fatal(err)
	}
	cancel() // the phone's connection drops...
	<-ending
	_, left, err := s.OpenView(context.Background(), fixtureID) // ...and it reconnects at once
	if err != nil {
		t.Fatal(err)
	}
	close(gate)
	run("kill-pane", "-t", pane)
	select {
	case <-left:
	case <-time.After(3*s.o.Poll + 500*time.Millisecond):
		t.Fatal("nobody watches the reopened view")
	}
}

// A track with a pane and no server (a board file written by hand, or an old one) is not on the
// Console's server: it is refused, and no tmux runs for it.
func TestATrackWithAPaneAndNoServerIsRefusedWithoutRunningTmux(t *testing.T) {
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >> "+calls+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "sessions.json")
	entry := `[{"id":"` + fixtureID + `","project":"/p","started":"2026-12-12T10:00:00Z","owned":false,"status":"working","changed":"2026-12-12T10:00:00Z","pane":"%3"}]`
	if err := os.WriteFile(file, []byte(entry), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Programs: hostprog.Programs{hostprog.Tmux: fake}, Board: file, Boot: func() time.Time { return time.Time{} }})
	s.socket = ourSocket
	if _, _, err := s.OpenView(context.Background(), fixtureID); !errors.Is(err, ErrRefused) || err.Error() != "This tmux server is not the owner's" {
		t.Fatal(err)
	}
	s.check(context.Background(), true)
	if x := board(t, s, fixtureID); x.Openable || x.Why != "This tmux server is not the owner's" || x.Status == Ended {
		t.Fatalf("%+v", x)
	}
	if b, err := os.ReadFile(calls); err == nil {
		t.Fatalf("tmux ran: %s", b)
	}
}

func TestOpenViewRefusesOnceTheConsoleIsTurningOff(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	s.mu.Lock()
	s.off = true
	s.mu.Unlock()
	if _, _, err := s.OpenView(context.Background(), fixtureID); !errors.Is(err, ErrRefused) || err.Error() != "The Console is turning off." {
		t.Fatal(err)
	}
	if views(run) != nil {
		t.Fatal("a view was made")
	}
}

func TestOpenViewRefusesAnIdThatCannotNameAView(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	const bad = "a b;kill-server"
	s.mu.Lock()
	s.others[bad] = &other{s: Session{ID: bad}, t: &track{status: Working, pane: pane, server: sock}}
	s.mu.Unlock()
	if _, _, err := s.OpenView(context.Background(), bad); !errors.Is(err, ErrRefused) {
		t.Fatal(err)
	}
	if views(run) != nil {
		t.Fatal("a view was made")
	}
}

func TestOpenViewWithAnEndedContextMakesNothing(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, own := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.OpenView(ctx, fixtureID); err == nil {
		t.Fatal("opened")
	}
	if views(run) != nil || views(own) != nil {
		t.Fatal("a view was made")
	}
}

// The view's locked key table needs no binding of its own: none is added to the owner's server.
func TestAViewAddsNoKeyBindings(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	before := run("list-keys")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	if _, _, err := s.OpenView(context.Background(), fixtureID); err != nil {
		t.Fatal(err)
	}
	if got := run("list-keys"); got != before {
		t.Fatal("the owner's key bindings changed")
	}
}

// openTwice opens fixtureID's view twice on a fresh owner server.
func openTwice(t *testing.T) (*Supervisor, func(args ...string) string, View, View) {
	t.Helper()
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v1, _, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	v2, _, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	return s, run, v1, v2
}

// Task 4 may close one open twice (a defer and an error path): the second close does nothing.
func TestClosingTheSameViewTwiceLeavesAnotherOpen(t *testing.T) {
	s, run, v1, v2 := openTwice(t)
	ctx := context.Background()
	s.CloseView(ctx, v1)
	s.CloseView(ctx, v1)
	if !hasSession(run, v1.Name) {
		t.Fatal("a second close of one open removed the view under another")
	}
	s.CloseView(ctx, v2)
	if hasSession(run, v1.Name) {
		t.Fatal("the last close left the view")
	}
}

func TestACopyOfAViewClosesOnce(t *testing.T) {
	s, run, v1, v2 := openTwice(t)
	ctx := context.Background()
	c := v1
	s.CloseView(ctx, v1)
	s.CloseView(ctx, c)
	if !hasSession(run, v1.Name) {
		t.Fatal("a copy closed the same open again")
	}
	s.CloseView(ctx, v2)
	if hasSession(run, v1.Name) {
		t.Fatal("the last close left the view")
	}
}

// Only a View that OpenView handed out closes anything: not a zero one, not one built by name.
func TestAViewNotFromOpenViewClosesNothing(t *testing.T) {
	s, run, v1, v2 := openTwice(t)
	ctx := context.Background()
	s.CloseView(ctx, View{})
	s.CloseView(ctx, View{Server: v1.Server, Name: v1.Name})
	s.CloseView(ctx, View{Server: v1.Server, Name: v1.Name})
	s.CloseView(ctx, v1)
	if !hasSession(run, v1.Name) {
		t.Fatal("a View built by hand closed an open")
	}
	s.CloseView(ctx, v2)
	if hasSession(run, v1.Name) {
		t.Fatal("the last close left the view")
	}
}

// Reconnects (open, close, again) while another open holds the view keep no per-open state.
func TestReopeningKeepsNoStateForClosedOpens(t *testing.T) {
	s, _, v1, v2 := openTwice(t)
	ctx := context.Background()
	s.CloseView(ctx, v2)
	for range 5 {
		ctx2, cancel := context.WithCancel(ctx)
		v, _, err := s.OpenView(ctx2, fixtureID)
		if err != nil {
			t.Fatal(err)
		}
		s.CloseView(ctx, v)
		cancel()
	}
	s.mu.Lock()
	n := len(s.views[viewKey(v1)].opens)
	s.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d opens kept for one open view", n)
	}
	s.CloseView(ctx, v1)
}

// A view whose row has gone from the board (the board keeps the last 50 ended) is still swept, and
// whoever waits on it is told.
func TestSweepViewsKillsAViewWhoseRowWasTrimmed(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	delete(s.others, fixtureID)
	s.mu.Unlock()
	s.SweepViews(context.Background())
	if hasSession(run, v.Name) {
		t.Fatal("a counted view on a server no row names was not swept")
	}
	if !isClosed(left) {
		t.Fatal("a swept view's users were not told")
	}
}

// One check answers for every outside session it probes, however many of them are news.
func TestOneCheckAnswersForEveryOutsideSession(t *testing.T) {
	sock, run := newServer(t)
	s := outsideSupervisor(t, sock, ownerSession(run, "sleep 600"))
	const second = "66666666-6666-4666-8666-666666666666"
	pane := run("new-window", "-d", "-t", "odoo-dev:", "-P", "-F", "#{pane_id}", "sleep 600")
	settle(run, pane, "sleep 600") // else the pane can still show the shell that starts it
	ev := strings.ReplaceAll(string(fixture(t, "02-prompt.json", "/Users/owner")), fixtureID, second)
	if err := s.Hook(pane, sock+",1,0", []byte(ev)); err != nil {
		t.Fatal(err)
	}
	s.check(context.Background(), true)
	for _, id := range []string{fixtureID, second} {
		if x := board(t, s, id); !x.Openable {
			t.Errorf("%s not answered for: %+v", id, x)
		}
	}
}

// ---- the view shows Claude only (final review) ---------------------------------------------------

// quietWatcher stops the view watchers' poll from closing anything during a test: only what is
// tested can.
func quietWatcher(s *Supervisor) { s.o.ViewPoll = time.Hour }

// openOn opens fixtureID's view on a fresh owner server whose Claude runs cmd.
func openOn(t *testing.T, cmd string) (*Supervisor, func(args ...string) string, string, View, <-chan struct{}) {
	t.Helper()
	sock, run := newServer(t)
	pane := ownerSession(run, cmd)
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	return s, run, pane, v, left
}

// closesSoon fails the test unless left closes within a few of the watcher's polls and the view goes,
// leaving the owner's session.
func closesSoon(t *testing.T, s *Supervisor, run func(args ...string) string, v View, left <-chan struct{}) {
	t.Helper()
	select {
	case <-left:
	case <-time.After(3*s.o.ViewPoll + 300*time.Millisecond):
		t.Fatal("left did not close")
	}
	eventually(t, time.Second, "the view went", func() bool { return !hasSession(run, v.Name) })
	if !hasSession(run, "odoo-dev") {
		t.Fatal("the owner's session went")
	}
}

// C1: the view shows only Claude's pane. When another pane shares its window or becomes the active one
// (the owner splits Claude's window or clicks another pane of it), the Phone would show it, and keys
// could go there: the view closes within a poll.
func TestViewClosesWhenItsActivePaneIsNotClaudes(t *testing.T) {
	for name, act := range map[string]func(run func(args ...string) string, pane string){
		"split": func(run func(args ...string) string, pane string) {
			run("split-window", "-t", pane, "sleep 600") // the new pane is the active one
		},
		"split, Claude still active": func(run func(args ...string) string, pane string) {
			run("split-window", "-d", "-t", pane, "sleep 600") // drawn beside Claude on the Phone
		},
		"select-pane": func(run func(args ...string) string, pane string) {
			other := run("split-window", "-d", "-t", pane, "-P", "-F", "#{pane_id}", "sleep 600")
			run("select-pane", "-t", other)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, run, pane, v, left := openOn(t, "sleep 600")
			act(run, pane)
			closesSoon(t, s, run, v, left)
			if got := v.Ended(); got != NotClaudeOnly {
				t.Fatalf("ended %v, want NotClaudeOnly", got)
			}
		})
	}
}

// The view's window is Claude's, linked to it: moving or swapping that window in the owner's tmux
// leaves the view on it, and the watcher keeps it open.
func TestViewStaysOnClaudesWindowWhenTheOwnerMovesIt(t *testing.T) {
	for name, act := range map[string]func(run func(args ...string) string){
		"swap-window": func(run func(args ...string) string) {
			run("swap-window", "-s", "=odoo-dev:claude", "-t", "=odoo-dev:shell")
		},
		"move-window": func(run func(args ...string) string) {
			run("move-window", "-s", "=odoo-dev:claude", "-t", "=odoo-dev:7")
		},
		"move-window to another session": func(run func(args ...string) string) {
			run("new-session", "-d", "-s", "elsewhere", "sleep", "600")
			run("move-window", "-s", "=odoo-dev:claude", "-t", "=elsewhere:")
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, run, pane, v, left := openOn(t, "sleep 600")
			act(run)
			time.Sleep(5*s.o.ViewPoll + 100*time.Millisecond)
			if isClosed(left) || !hasSession(run, v.Name) {
				t.Fatal("the view closed")
			}
			if got, want := run("display-message", "-p", "-t", "="+v.Name+":", "#{window_id} #{session_windows}"),
				run("display-message", "-p", "-t", pane, "#{window_id}")+" 1"; got != want {
				t.Fatalf("the view shows %s (window, windows), want %s", got, want)
			}
		})
	}
}

// I1: the view's one window is Claude's. When it closes, tmux removes the view at once, before any
// poll; nothing the owner does elsewhere, nor moving or swapping Claude's window, takes the view off it.
func TestViewGoesWithClaudesWindowAtOnce(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	// The owner's other windows show a mark: the Phone must never draw one.
	run("new-window", "-d", "-t", "odoo-dev:", "-n", "third", "sh -c 'echo OWNER-W1; exec sleep 600'")
	s, _ := viewSupervisor(t)
	quietWatcher(s)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	drawn := attachSeeing(t, sock, v.Name)
	eventually(t, 3*time.Second, "view attached", func() bool { return attached(run, v.Name) })

	// What the owner does elsewhere, or to Claude's window short of closing it, leaves the view.
	run("select-window", "-t", "=odoo-dev:third")
	run("select-window", "-t", "=odoo-dev:shell")
	run("split-window", "-d", "-t", "=odoo-dev:shell", "sleep 600")
	run("select-pane", "-t", "=odoo-dev:shell.1")
	run("new-window", "-d", "-t", "odoo-dev:", "sh -c 'echo OWNER-W2; exec sleep 600'")
	run("resize-window", "-t", "=odoo-dev:claude", "-x", "60", "-y", "20")
	run("set-option", "-g", "renumber-windows", "on")
	run("kill-window", "-t", "=odoo-dev:shell") // a lower window: the others are renumbered
	run("swap-window", "-s", "=odoo-dev:claude", "-t", "=odoo-dev:third")
	run("move-window", "-s", "=odoo-dev:claude", "-t", "=odoo-dev:7")
	run("new-session", "-d", "-s", "elsewhere", "sh -c 'echo OWNER-W3; exec sleep 600'")
	run("move-window", "-s", "=odoo-dev:claude", "-t", "=elsewhere:")
	time.Sleep(300 * time.Millisecond)
	if !hasSession(run, v.Name) || isClosed(left) {
		t.Fatal("the view went with something the owner did")
	}
	win := run("display-message", "-p", "-t", pane, "#{window_id}")
	if got := run("display-message", "-p", "-t", "="+v.Name+":", "#{window_id} #{session_windows}"); got != win+" 1" {
		t.Fatalf("the view shows %s (window, windows), Claude is in %s", got, win)
	}

	run("kill-window", "-t", win)
	eventually(t, 500*time.Millisecond, "the view went with Claude's window", func() bool { return !hasSession(run, v.Name) })
	if !hasSession(run, "odoo-dev") || !hasSession(run, "elsewhere") {
		t.Fatal("the owner's session went")
	}
	time.Sleep(300 * time.Millisecond) // whatever the client was sent has arrived
	if got := drawn(); strings.Contains(got, "OWNER-W") {
		t.Fatalf("the Phone was shown another of the owner's windows:\n%q", got)
	}
	for _, args := range [][]string{{"show-hooks", "-t", "=odoo-dev:"}, {"show-hooks", "-g"}} {
		if got := run(args...); strings.Contains(got, "kill-session") || strings.Contains(got, "destroy-unattached") {
			t.Fatalf("%v: a hook was left on the owner's side:\n%s", args, got)
		}
	}
}

// The owner ends their own session while the view is open: Claude's window is then the view's alone,
// and Claude runs on in it until the Phone leaves. The session's row can still open, sharing that view
// (a second device); a view nobody counts (another Console's) is never opened or removed, which would
// end Claude.
func TestClaudeRunsOnInTheViewAfterTheOwnerKillsTheirSession(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	v, left, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	run("kill-session", "-t", "=odoo-dev")
	time.Sleep(5*s.o.ViewPoll + 100*time.Millisecond)
	if isClosed(left) || !hasSession(run, v.Name) {
		t.Fatal("the view closed")
	}
	if got := run("display-message", "-p", "-t", pane, "#{pane_dead} #{pane_current_command}"); got != "0 sleep" {
		t.Fatalf("Claude's pane: %q", got)
	}
	f, ok := s.inspect(ctx, sock, pane)
	if !ok || !f.View || f.Session != v.Name {
		t.Fatalf("the pane read as %+v", f)
	}
	s.check(ctx, true)
	if x := board(t, s, fixtureID); !x.Openable || x.Why != "" {
		t.Fatalf("the row: %+v", x)
	}

	other, _ := viewSupervisor(t) // another Console: the view is not one it counts
	hookFrom(t, other, sock, pane)
	if _, _, err := other.OpenView(ctx, fixtureID); !errors.Is(err, ErrRefused) || err.Error() != whyConsoleView {
		t.Fatalf("another Console: %v", err)
	}
	other.check(ctx, true)
	if x := board(t, other, fixtureID); x.Openable || x.Why != whyConsoleView {
		t.Fatalf("another Console's row: %+v", x)
	}

	second, _, err := s.OpenView(ctx, fixtureID) // a second device
	if err != nil {
		t.Fatal(err)
	}
	if second.Name != v.Name {
		t.Fatalf("a second view %s beside %s", second.Name, v.Name)
	}
	s.CloseView(ctx, second)
	if !hasSession(run, v.Name) || run("display-message", "-p", "-t", pane, "#{pane_dead}") != "0" {
		t.Fatal("closing the second open ended the view")
	}
	s.CloseView(ctx, v)
	if strings.Contains(run("list-panes", "-a", "-F", "#{pane_id}"), pane) {
		t.Fatal("Claude's pane outlived the view it was left in")
	}
}

// A hook in the owner's tmux config that adds a window to a new session (session-created) would put
// that window in the view, and the Phone could draw it: the view is removed as soon as it is made, the
// owner is told why, and Open makes no view again for viewHold (the page tries every few seconds, and
// each view would run the hook again).
func TestAViewTheOwnersHooksChangeIsRefusedForAWhile(t *testing.T) {
	for _, hook := range []string{"new-window -d sleep 600", "new-window sleep 600"} {
		t.Run(hook, func(t *testing.T) {
			sock, run := newServer(t)
			pane := ownerSession(run, "sleep 600")
			run("set-hook", "-g", "session-created", hook)
			s, _ := viewSupervisor(t)
			c := &clock{t: time.Now()}
			s.o.Now = c.now
			hookFrom(t, s, sock, pane)
			before := layout(run)
			ctx := context.Background()
			if _, _, err := s.OpenView(ctx, fixtureID); !errors.Is(err, ErrRefused) || err.Error() != whyViewMade {
				t.Fatalf("err = %v, want %q", err, whyViewMade)
			}
			if got := views(run); got != nil {
				t.Fatalf("left behind: %v", got)
			}
			if got := layout(run); got != before {
				t.Fatalf("the owner's tmux changed:\n%s\nwas:\n%s", got, before)
			}
			if x := board(t, s, fixtureID); x.Openable || x.Why != whyViewMade {
				t.Fatalf("the row: %+v", x)
			}
			// Held: no view is made, even once the hook is gone, and the board keeps the reason.
			run("set-hook", "-gu", "session-created")
			if _, _, err := s.OpenView(ctx, fixtureID); err == nil || err.Error() != whyViewMade {
				t.Fatalf("held: err = %v", err)
			}
			s.check(ctx, true)
			if x := board(t, s, fixtureID); x.Openable || x.Why != whyViewMade {
				t.Fatalf("held: the row: %+v", x)
			}
			c.add(viewHold)
			v, _, err := s.OpenView(ctx, fixtureID)
			if err != nil {
				t.Fatalf("after the hold: %v", err)
			}
			s.CloseView(ctx, v)
		})
	}
}

// The hold is about the pane it came from: a session now in another pane opens at once.
func TestAViewHoldEndsWhenTheSessionMovesToAnotherPane(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	run("set-hook", "-g", "session-created", "new-window -d sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	if _, _, err := s.OpenView(ctx, fixtureID); err == nil || err.Error() != whyViewMade {
		t.Fatalf("err = %v", err)
	}
	run("set-hook", "-gu", "session-created")
	moved := run("new-window", "-d", "-t", "=odoo-dev:", "-n", "moved", "-P", "-F", "#{pane_id}", "sleep 600")
	settle(run, moved, "sleep 600")
	hookFrom(t, s, sock, moved)
	v, _, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatalf("in the new pane: %v", err)
	}
	s.CloseView(ctx, v)
}

// destroy-unattached on in the owner's config would remove the view the moment it is made: the view
// turns it off for itself until a client attaches, and goes with its last client.
func TestAGlobalDestroyUnattachedLeavesTheViewUntilItsClientLeaves(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	for _, own := range []string{"=base:", "=odoo-dev:"} { // as an attached client keeps them
		run("set-option", "-t", own, "destroy-unattached", "off")
	}
	run("set-option", "-g", "destroy-unattached", "on")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5*s.o.ViewPoll + 100*time.Millisecond)
	if !hasSession(run, v.Name) || isClosed(left) {
		t.Fatal("the view went before anyone attached")
	}
	c := attach(t, sock, v.Name)
	eventually(t, 3*time.Second, "view attached", func() bool { return attached(run, v.Name) })
	_ = c.cmd.Process.Kill()
	eventually(t, 3*time.Second, "the view went with its last client", func() bool { return !hasSession(run, v.Name) })
	if got := run("list-panes", "-t", "=odoo-dev:claude", "-F", "#{pane_id}"); got != pane {
		t.Fatalf("Claude's pane: %q", got)
	}
}

// strayMaker is a Claude stand-in that, once trigger exists, runs `tmux args…` from its own pane, as
// Claude starting a dev server in a window of its own would. It is not a shell, so Claude is there.
func strayMaker(trigger string, args ...string) string {
	return `perl -e 'select(undef, undef, undef, 0.05) until -e $ARGV[0]; system("tmux", @ARGV[1..$#ARGV]); sleep 600' ` +
		trigger + " " + strings.Join(args, " ")
}

// windowOf is the session holding the window named name, and whether its process runs.
func windowOf(run func(args ...string) string, name string) (session string, alive bool) {
	for _, l := range strings.Split(run("list-windows", "-a", "-F", "#{window_name}\t#{session_name}\t#{pane_dead}\t#{pane_current_command}"), "\n") {
		if f := strings.Split(l, "\t"); len(f) == 4 && f[0] == name {
			return f[1], f[2] == "0" && f[3] == "sleep"
		}
	}
	return "", false
}

// A window a program in Claude's pane makes (`tmux new-window`, no -t) lands in the view while the
// Phone is tmux's latest client there. The Console never destroys it: the check moves it to the
// owner's session holding Claude's window, and the view stays on Claude. With no such session (the
// owner ended theirs), it stays in the view, and so does the view, on Claude.
func TestAWindowMadeInAViewIsKept(t *testing.T) {
	for _, c := range []struct {
		name       string
		detached   bool
		ownerGone  bool
		wantOnView string
	}{
		{"new-window -d", true, false, "odoo-dev"},
		{"new-window", false, false, "odoo-dev"},
		{"new-window, the owner's session gone", false, true, viewName},
	} {
		t.Run(c.name, func(t *testing.T) {
			trigger := filepath.Join(t.TempDir(), "go")
			args := []string{"new-window", "-n", "stray", "sleep", "600"}
			if c.detached {
				args = append([]string{"new-window", "-d"}, args[1:]...)
			}
			sock, run := newServer(t)
			pane := ownerSession(run, strayMaker(trigger, args...))
			s, _ := viewSupervisor(t)
			quietWatcher(s)
			hookFrom(t, s, sock, pane)
			ctx := context.Background()
			v, left, err := s.OpenView(ctx, fixtureID)
			if err != nil {
				t.Fatal(err)
			}
			phone := attach(t, sock, v.Name)
			eventually(t, 3*time.Second, "view attached", func() bool { return attached(run, v.Name) })
			phone.press(t, " ") // the Phone is the latest client
			if c.ownerGone {
				run("kill-session", "-t", "=odoo-dev")
			}
			if err := os.WriteFile(trigger, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			eventually(t, 3*time.Second, "the window made", func() bool { at, _ := windowOf(run, "stray"); return at != "" })
			if at, _ := windowOf(run, "stray"); at != v.Name {
				t.Skipf("tmux made the window in %s: the test does not see the case it is for", at)
			}
			s.mu.Lock()
			u := s.views[viewKey(v)]
			s.mu.Unlock()
			if end, why := s.viewCheck(ctx, u); end {
				t.Fatalf("the view closed: %v", why)
			}
			if at, alive := windowOf(run, "stray"); at != c.wantOnView || !alive {
				t.Fatalf("the window is in %q (running: %v), want %s", at, alive, c.wantOnView)
			}
			if got, want := run("display-message", "-p", "-t", "="+v.Name+":", "#{pane_id}"), pane; got != want {
				t.Fatalf("the view shows %s, Claude is %s", got, want)
			}
			if isClosed(left) {
				t.Fatal("left closed")
			}
			if got := run("display-message", "-p", "-t", pane, "#{pane_dead} #{pane_current_command}"); got != "0 perl" {
				t.Fatalf("Claude's pane: %q", got)
			}
		})
	}
}

// A window in the view is kept whichever way the Console removes the view: the last close, Console
// off, Claude's exit, and a check after Claude's window closed (it then goes to the owner's session
// Claude's pane was in at open).
func TestRemovingAViewKeepsAWindowMadeInIt(t *testing.T) {
	for name, remove := range map[string]func(t *testing.T, s *Supervisor, sock, pane string, v View){
		"close": func(t *testing.T, s *Supervisor, sock, pane string, v View) { s.CloseView(context.Background(), v) },
		"Console off": func(t *testing.T, s *Supervisor, sock, pane string, v View) {
			if err := s.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
		},
		"Claude's exit": func(t *testing.T, s *Supervisor, sock, pane string, v View) {
			endFrom(t, s, sock, pane, fixtureID, "prompt_input_exit")
		},
	} {
		t.Run(name, func(t *testing.T) {
			sock, run := newServer(t)
			pane := ownerSession(run, "sleep 600")
			s, _ := viewSupervisor(t)
			quietWatcher(s)
			hookFrom(t, s, sock, pane)
			v, _, err := s.OpenView(context.Background(), fixtureID)
			if err != nil {
				t.Fatal(err)
			}
			run("new-window", "-d", "-t", "="+v.Name+":", "-n", "stray", "sleep", "600")
			remove(t, s, sock, pane, v)
			if hasSession(run, v.Name) {
				t.Fatal("the view is still there")
			}
			if at, alive := windowOf(run, "stray"); at != "odoo-dev" || !alive {
				t.Fatalf("the window is in %q (running: %v)", at, alive)
			}
			if got := run("list-panes", "-t", "=odoo-dev:claude", "-F", "#{pane_id}"); got != pane {
				t.Fatalf("Claude's pane: %q", got)
			}
		})
	}
	t.Run("Claude's window closed", func(t *testing.T) {
		sock, run := newServer(t)
		pane := ownerSession(run, "sleep 600")
		s, _ := viewSupervisor(t)
		quietWatcher(s)
		hookFrom(t, s, sock, pane)
		ctx := context.Background()
		v, _, err := s.OpenView(ctx, fixtureID)
		if err != nil {
			t.Fatal(err)
		}
		run("new-window", "-d", "-t", "=odoo-dev:", "-n", "third", "sleep", "600") // the owner's session outlives Claude's window
		run("move-window", "-s", "=odoo-dev:shell", "-t", "="+v.Name+":")          // the owner's, now the view's alone
		run("kill-window", "-t", "=odoo-dev:claude")
		s.mu.Lock()
		u := s.views[viewKey(v)]
		s.mu.Unlock()
		if end, why := s.viewCheck(ctx, u); !end || why != ClaudeLeft {
			t.Fatalf("viewCheck: %v %v, want true ClaudeLeft", end, why)
		}
		s.CloseView(ctx, v)
		if at, _ := windowOf(run, "shell"); at != "odoo-dev" {
			t.Fatalf("the owner's window is in %q", at)
		}
	})
}

// A view's pane is in the owner's session too, and tmux may name either for it: the pane reads as the
// owner's, in the owner's session, whichever session a client last used.
func TestAPaneInAViewReadsAsTheOwners(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "cat")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	v, _, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	c := attach(t, sock, v.Name)
	eventually(t, 3*time.Second, "view attached", func() bool { return attached(run, v.Name) })
	c.press(t, "x")
	if got := run("list-panes", "-a", "-F", "#{pane_id} #{session_name}"); strings.Count(got, pane+" ") != 2 {
		t.Fatalf("the pane is not in two sessions:\n%s", got)
	}
	if got := run("display-message", "-p", "-t", pane, "#{session_name}"); got != v.Name {
		t.Skipf("tmux names %s for the pane: the test does not see the case it is for", got)
	}
	f, ok := s.inspect(ctx, sock, pane)
	if !ok || f.View || f.Session != "odoo-dev" {
		t.Fatalf("the pane read as %+v", f)
	}
	if why := s.refusal(sock, f); why != "" {
		t.Fatalf("refused: %s", why)
	}
}

// M1: a pane kept after its process exited (remain-on-exit) still names that process; it is dead, and
// Claude has left it.
func TestADeadPaneIsClaudeGone(t *testing.T) {
	s, run, pane, v, left := openOn(t, "sleep 600")
	run("set-option", "-w", "-t", pane, "remain-on-exit", "on")
	pid, err := strconv.Atoi(run("display-message", "-p", "-t", pane, "#{pane_pid}"))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	eventually(t, 3*time.Second, "the pane is dead", func() bool {
		return run("display-message", "-p", "-t", pane, "#{pane_dead}") == "1"
	})
	if got := run("display-message", "-p", "-t", pane, "#{pane_current_command}"); got != "sleep" {
		t.Fatalf("a dead pane names %q; the test needs it to name its last command", got)
	}
	closesSoon(t, s, run, v, left)
	if _, _, err := s.OpenView(context.Background(), fixtureID); !errors.Is(err, ErrRefused) || err.Error() != "Claude is no longer in this pane" {
		t.Fatal(err)
	}
	s.check(context.Background(), true)
	if x := board(t, s, fixtureID); x.Status != Ended {
		t.Fatalf("a dead pane's row: %+v", x)
	}
}

// I3: a view is tagged as the Console's, in the same tmux command that makes it; the owner's session is
// not.
func TestAViewIsTaggedAndTheOwnersSessionIsNot(t *testing.T) {
	_, run, _, v, _ := openOn(t, "sleep 600")
	if got := run("show-options", "-v", "-t", "="+v.Name+":", "@console-view"); got != "1" {
		t.Fatalf("view tag %q", got)
	}
	for _, args := range [][]string{{"show-options", "-v", "-t", "=odoo-dev:"}, {"show-options", "-g"}, {"show-options", "-w", "-t", "=odoo-dev:claude"}} {
		if got := run(args...); strings.Contains(got, "console-view") {
			t.Fatalf("%v: %s", args, got)
		}
	}
}

// I3: a session of the owner's that has the view's name is the owner's: Open refuses, and kills nothing.
func TestOpenViewRefusesASessionOfTheOwnersWithTheViewsName(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	run("new-session", "-d", "-s", viewName, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	_, _, err := s.OpenView(context.Background(), fixtureID)
	if !errors.Is(err, ErrRefused) || errors.Is(err, ErrEnded) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if !hasSession(run, viewName) {
		t.Fatal("the owner's session was killed")
	}
	if got := run("show-options", "-t", "="+viewName+":"); strings.Contains(got, "console-view") || strings.Contains(got, "cvnone") {
		t.Fatalf("the owner's session was changed:\n%s", got)
	}
}

// I3: makeView meets a session of the owner's with the view's name (made after Open looked): the one
// tmux command stops at new-session, so the owner's session is not tagged, linked into or killed.
func TestMakeViewLeavesAnOwnersSessionOfItsName(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	ctx := context.Background()
	f, ok := s.inspect(ctx, sock, pane)
	if !ok || !f.Exists {
		t.Fatalf("%+v", f)
	}
	run("new-session", "-d", "-s", viewName, "-n", "mine", "sleep", "600")
	before := run("list-windows", "-a", "-F", "#{session_name} #{window_id} #{window_name} #{pane_current_command}")
	if err := s.makeView(ctx, View{Server: sock, Name: viewName}, f); err == nil {
		t.Fatal("made a view over the owner's session")
	}
	if got := run("list-windows", "-a", "-F", "#{session_name} #{window_id} #{window_name} #{pane_current_command}"); got != before {
		t.Fatalf("the owner's windows changed:\n%s\nwas:\n%s", got, before)
	}
	if got := run("show-options", "-t", "="+viewName+":"); strings.Contains(got, "console-view") || strings.Contains(got, "cvnone") {
		t.Fatalf("the owner's session was changed:\n%s", got)
	}
}

// A view whose link to Claude's window fails is removed, its placeholder with it: nothing is left.
func TestAViewThatCannotShowClaudesWindowIsNotLeft(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	ctx := context.Background()
	f, ok := s.inspect(ctx, sock, pane)
	if !ok || !f.Exists {
		t.Fatalf("%+v", f)
	}
	f.WindowID = "@999" // a window that is not there
	if err := s.makeView(ctx, View{Server: sock, Name: viewName}, f); err == nil {
		t.Fatal("made a view of a window that is not there")
	}
	if got := views(run); got != nil {
		t.Fatalf("left behind: %v", got)
	}
}

// I3: a pane in an untagged session named cv-… is the owner's and opens; only a tagged one is a view.
func TestAPaneInTheOwnersCvSessionOpens(t *testing.T) {
	sock, run := newServer(t)
	run("new-session", "-d", "-s", "cv-site", "sleep 600")
	pane := run("display-message", "-p", "-t", "=cv-site:", "#{pane_id}")
	settle(run, pane, "sleep 600")
	s, _ := viewSupervisor(t)
	hookFrom(t, s, sock, pane)
	v, _, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	s.CloseView(context.Background(), v)
	if !hasSession(run, "cv-site") {
		t.Fatal("the owner's cv-site went")
	}
}

// endFrom reports a SessionEnd of id with reason from pane on server.
func endFrom(t *testing.T, s *Supervisor, server, pane, id, reason string) {
	t.Helper()
	ev := strings.ReplaceAll(string(fixture(t, "09-end.json", "/Users/owner")), fixtureID, id)
	ev = strings.Replace(ev, "prompt_input_exit", reason, 1)
	if err := s.Hook(pane, server+",1,0", []byte(ev)); err != nil {
		t.Fatal(err)
	}
}

// Claude exiting (a SessionEnd for any reason but /clear) closes the view at once; the poll is only
// the backstop.
func TestViewClosesAtOnceWhenClaudeExits(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	quietWatcher(s)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	other := run("new-window", "-d", "-t", "odoo-dev:", "-P", "-F", "#{pane_id}", "sleep 600")
	endFrom(t, s, sock, other, "77777777-7777-4777-8777-777777777777", "prompt_input_exit") // another pane
	otherSock, _ := newServer(t)
	endFrom(t, s, otherSock, pane, "88888888-8888-4888-8888-888888888888", "prompt_input_exit") // another server
	if isClosed(left) || !hasSession(run, v.Name) {
		t.Fatal("an end from another pane closed the view")
	}
	endFrom(t, s, sock, pane, fixtureID, "prompt_input_exit")
	if !isClosed(left) {
		t.Fatal("left did not close at once")
	}
	if hasSession(run, v.Name) {
		t.Fatal("the view did not go at once")
	}
	if v.Ended() != ClaudeLeft || !hasSession(run, "odoo-dev") {
		t.Fatalf("ended %v", v.Ended())
	}
}

// After /clear the view was opened on the first row, and Claude's exit is heard on the second: the
// view is matched by its pane, not by its row.
func TestExitAfterClearClosesTheViewOpenedBeforeIt(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	quietWatcher(s)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	const next = "9a8b7c6d-0000-4000-8000-000000000001"
	endFrom(t, s, sock, pane, fixtureID, "clear")
	start := strings.ReplaceAll(string(fixture(t, "01-startup.json", "/Users/owner")), fixtureID, next)
	start = strings.Replace(start, `"source": "startup"`, `"source": "clear"`, 1)
	if err := s.Hook(pane, sock+",1,0", []byte(start)); err != nil {
		t.Fatal(err)
	}
	if isClosed(left) || !hasSession(run, v.Name) {
		t.Fatal("/clear closed the view")
	}
	endFrom(t, s, sock, pane, next, "prompt_input_exit")
	if !isClosed(left) || hasSession(run, v.Name) {
		t.Fatal("the exit after /clear left the view open")
	}
}

// Only Claude's own exit closes the view at once: an in-session /resume ends one session and goes on in
// the pane, and a nested `claude -p` (run by Claude's Bash tool) has the same $TMUX_PANE and its own
// session id. Those are left to the poll, which sees Claude still there.
func TestViewStaysOnAResumeOrANestedClaudesEnd(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	quietWatcher(s)
	hookFrom(t, s, sock, pane)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	const nested = "7a7a7a7a-0000-4000-8000-000000000003"
	nestedStart := strings.ReplaceAll(string(fixture(t, "01-startup.json", "/Users/owner")), fixtureID, nested)
	if err := s.Hook(pane, sock+",1,0", []byte(nestedStart)); err != nil {
		t.Fatal(err)
	}
	endFrom(t, s, sock, pane, nested, "other")             // claude -p ending
	endFrom(t, s, sock, pane, nested, "prompt_input_exit") // whatever it says
	endFrom(t, s, sock, pane, fixtureID, "resume")         // /resume inside the running claude
	if isClosed(left) || !hasSession(run, v.Name) {
		t.Fatal("an end that is not Claude's exit closed the view")
	}
	endFrom(t, s, sock, pane, fixtureID, "logout")
	if !isClosed(left) || hasSession(run, v.Name) {
		t.Fatal("Claude's logout did not close the view at once")
	}
}

// failKills makes the Console's tmux refuse to kill its own sessions (cs-…), so End fails.
func failKills(t *testing.T, s *Supervisor) {
	t.Helper()
	w := s.o.Programs[hostprog.Tmux]
	b, err := os.ReadFile(w)
	if err != nil {
		t.Fatal(err)
	}
	guard := "#!/bin/sh\ncase \"$*\" in *\"kill-session -t =cs-\"*) echo 'kill refused' >&2; exit 1;; esac\n"
	if err := os.WriteFile(w, []byte(strings.Replace(string(b), "#!/bin/sh\n", guard, 1)), 0o755); err != nil {
		t.Fatal(err)
	}
}

// A Console off that fails leaves the Console on: an outside screen keeps its view and is not told the
// Console turned off.
func TestAFailedConsoleOffLeavesTheViews(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, own := viewSupervisor(t)
	s.o.EndWait = 100 * time.Millisecond
	hookFrom(t, s, sock, pane)
	// A session the Console started, whose end tmux refuses.
	own("new-session", "-d", "-s", "cs-0f0f0f0f", "sleep 600", ";",
		"set-option", "-t", "=cs-0f0f0f0f:", "@console-session", "0f0f0f0f-0000-4000-8000-000000000004")
	s.Sync(context.Background())
	failKills(t, s)
	v, left, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Shutdown(context.Background()); err == nil {
		t.Fatal("Console off succeeded although a session would not end")
	}
	if isClosed(left) || !hasSession(run, v.Name) {
		t.Fatal("a failed Console off closed the view")
	}
	if _, _, err := s.OpenView(context.Background(), fixtureID); err != nil {
		t.Fatalf("the Console stayed on but refuses: %v", err)
	}
}

// With detach-on-destroy off in the owner's config, the client of a destroyed session moves to another
// session, with the owner's keys. The view sets it on for itself: its client leaves instead.
func TestADestroyedViewTakesItsClientNowhere(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	run("set-option", "-g", "detach-on-destroy", "off")
	claudeWin := run("display-message", "-p", "-t", pane, "#{window_id}")

	// Control: a session without the option, so the test can see a move.
	run("new-session", "-d", "-s", "plain", "sleep", "600", ";", "link-window", "-k", "-s", claudeWin, "-t", "=plain:^")
	c := attach(t, sock, "plain")
	eventually(t, 3*time.Second, "plain attached", func() bool { return clientSession(run, c) == "plain" })
	run("kill-session", "-t", "=plain")
	eventually(t, 3*time.Second, "control: the client moved to another session", func() bool {
		at := clientSession(run, c)
		return at != "" && at != "plain"
	})
	_ = c.cmd.Process.Kill()

	s, _ := viewSupervisor(t)
	quietWatcher(s)
	hookFrom(t, s, sock, pane)
	v, _, err := s.OpenView(context.Background(), fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	c = attach(t, sock, v.Name)
	eventually(t, 3*time.Second, "view attached", func() bool { return clientSession(run, c) == v.Name })
	s.CloseView(context.Background(), v)
	eventually(t, 3*time.Second, "the client left with the view", func() bool { return clientSession(run, c) == "" })
}

// The owner unlinks Claude's window from their session, so the view alone holds it, and a second window
// appears in the view: the check of a live view moves that one and never Claude's. Removing the view
// still moves Claude's window out, which keeps Claude running.
func TestTheCheckNeverMovesClaudesWindowOutOfALiveView(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	quietWatcher(s)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	v, left, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	run("unlink-window", "-t", "=odoo-dev:claude")
	run("new-window", "-d", "-t", "="+v.Name+":", "-n", "stray", "sleep", "600")
	s.mu.Lock()
	u := s.views[viewKey(v)]
	s.mu.Unlock()
	if end, why := s.viewCheck(ctx, u); end {
		t.Fatalf("the view closed: %v", why)
	}
	if at, alive := windowOf(run, "stray"); at != "odoo-dev" || !alive {
		t.Fatalf("the new window is in %q (running: %v)", at, alive)
	}
	if got := run("display-message", "-p", "-t", "="+v.Name+":", "#{pane_id} #{session_windows}"); got != pane+" 1" {
		t.Fatalf("the view shows %q, Claude is %s", got, pane)
	}
	if isClosed(left) {
		t.Fatal("left closed")
	}
	s.CloseView(ctx, v)
	if at, alive := windowOf(run, "claude"); at != "odoo-dev" || !alive {
		t.Fatalf("Claude's window is in %q (running: %v)", at, alive)
	}
}

// failTmux makes the Console's tmux fail every command whose arguments match the shell pattern, until
// the returned func is called.
func failTmux(t *testing.T, s *Supervisor, pattern string) (restore func()) {
	t.Helper()
	w := s.o.Programs[hostprog.Tmux]
	b, err := os.ReadFile(w)
	if err != nil {
		t.Fatal(err)
	}
	guard := "#!/bin/sh\ncase \"$*\" in " + pattern + ") echo 'refused' >&2; exit 1;; esac\n"
	write := func(body string) {
		if err := os.WriteFile(w, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Replace(string(b), "#!/bin/sh\n", guard, 1))
	return func() { write(string(b)) }
}

// A window that cannot be moved out of a view keeps the view: nothing is killed, the other windows are
// still moved, a later Open makes nothing over it, and a later sweep moves what is left.
func TestAViewWhoseWindowsCannotBeMovedIsNotKilled(t *testing.T) {
	for _, c := range []struct {
		name string
		// fail is the tmux command that fails, for the view and its first stray window.
		fail func(view, first string) string
		// stuck is where the second stray is after the failed removal: the view if nothing was listed.
		stuck  string
		remove func(s *Supervisor, v View)
	}{
		{"close, a move fails", failMove, "odoo-dev", func(s *Supervisor, v View) { s.CloseView(context.Background(), v) }},
		{"sweep, a move fails", failMove, "odoo-dev", func(s *Supervisor, v View) { s.SweepViews(context.Background()) }},
		{"close, the list fails", failList, viewName, func(s *Supervisor, v View) { s.CloseView(context.Background(), v) }},
		{"sweep, the list fails", failList, viewName, func(s *Supervisor, v View) { s.SweepViews(context.Background()) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			sock, run := newServer(t)
			pane := ownerSession(run, "sleep 600")
			s, _ := viewSupervisor(t)
			quietWatcher(s)
			hookFrom(t, s, sock, pane)
			ctx := context.Background()
			v, _, err := s.OpenView(ctx, fixtureID)
			if err != nil {
				t.Fatal(err)
			}
			first := run("new-window", "-d", "-t", "="+v.Name+":", "-n", "stray1", "-P", "-F", "#{window_id}", "sleep", "600")
			run("new-window", "-d", "-t", "="+v.Name+":", "-n", "stray2", "sleep", "600")
			restore := failTmux(t, s, c.fail(v.Name, first))
			kept := func(when string) {
				t.Helper()
				if !hasSession(run, v.Name) {
					t.Fatalf("%s: the view was killed", when)
				}
				if at, alive := windowOf(run, "stray1"); at != v.Name || !alive {
					t.Fatalf("%s: stray1 is in %q (running: %v)", when, at, alive)
				}
				if at, alive := windowOf(run, "stray2"); at != c.stuck || !alive {
					t.Fatalf("%s: stray2 is in %q (running: %v), want %s", when, at, alive, c.stuck)
				}
			}
			c.remove(s, v)
			kept("removed")
			// The view is still there: an Open makes nothing over it.
			if _, _, err := s.OpenView(ctx, fixtureID); err == nil {
				t.Fatal("opened over a view whose windows could not be moved")
			}
			kept("opened again")

			restore()
			s.SweepViews(ctx)
			if hasSession(run, v.Name) {
				t.Fatal("the later sweep left the view")
			}
			for _, name := range []string{"stray1", "stray2"} {
				if at, alive := windowOf(run, name); at != "odoo-dev" || !alive {
					t.Fatalf("%s is in %q (running: %v)", name, at, alive)
				}
			}
		})
	}
}

// A list that fails leaves a session of the owner's with a view's name as it was.
func TestAFailedListChangesNoSessionOfTheOwners(t *testing.T) {
	sock, run := newServer(t)
	run("new-session", "-d", "-s", viewName, "sleep", "600")
	before := run("show-options", "-t", "="+viewName+":")
	s, _ := viewSupervisor(t)
	failTmux(t, s, failList("", ""))
	if err := s.killView(context.Background(), View{Server: sock, Name: viewName}, ""); err == nil {
		t.Fatal("no error from a list that fails")
	}
	if got := run("show-options", "-t", "="+viewName+":"); got != before || !hasSession(run, viewName) {
		t.Fatalf("the owner's session was changed:\n%s\nwas:\n%s", got, before)
	}
}

func failMove(view, first string) string {
	return `*"move-window -d -s =` + view + ":" + first + ` -t"*`
}

func failList(string, string) string { return `*"list-windows -a"*` }

// destroy-unattached would remove a view when its client leaves, with a window the check could not
// move: a failed move turns it off for that view.
func TestAViewWithAnUnmovableWindowStaysWhenItsClientLeaves(t *testing.T) {
	sock, run := newServer(t)
	pane := ownerSession(run, "sleep 600")
	s, _ := viewSupervisor(t)
	quietWatcher(s)
	hookFrom(t, s, sock, pane)
	ctx := context.Background()
	v, left, err := s.OpenView(ctx, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	c := attach(t, sock, v.Name)
	eventually(t, 3*time.Second, "view attached", func() bool { return clientSession(run, c) == v.Name })
	first := run("new-window", "-d", "-t", "="+v.Name+":", "-n", "stray", "-P", "-F", "#{window_id}", "sleep", "600")
	failTmux(t, s, failMove(v.Name, first))
	s.mu.Lock()
	u := s.views[viewKey(v)]
	s.mu.Unlock()
	if end, why := s.viewCheck(ctx, u); end {
		t.Fatalf("the view closed: %v", why)
	}
	if got := run("display-message", "-p", "-t", "="+v.Name+":", "#{pane_id}"); got != pane || isClosed(left) {
		t.Fatalf("the view shows %s, Claude is %s", got, pane)
	}
	_ = c.cmd.Process.Kill()
	eventually(t, 3*time.Second, "the client gone", func() bool { return clientSession(run, c) == "" })
	if at, alive := windowOf(run, "stray"); at != v.Name || !alive {
		t.Fatalf("the window is in %q (running: %v)", at, alive)
	}
}
