package server_test

// The Terminal screen of a Claude session started in tmux elsewhere (issue 24): the Console opens it
// through a view on the pane's own tmux server. Two real tmux servers run here: the Console's (the
// wrapper of newRealHost) and an "owner" one on a -S socket of the test's own. Neither is the owner's.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

// ownerServer starts a tmux server on a socket of its own and returns the socket and a runner.
func ownerServer(t *testing.T) (string, func(args ...string) string) {
	t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("", "ot")
	must(t, err)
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

// outsideClaude puts a session on the owner's server running cmd in a pane (after a shell) and
// reports it to the Console as its hook would. It returns the pane.
func outsideClaude(t *testing.T, c *testkit.Console, sock string, run func(args ...string) string, cmd string) string {
	t.Helper()
	run("new-session", "-d", "-s", "odoo-dev", "-n", "claude", "sh")
	pane := run("display-message", "-p", "-t", "odoo-dev:claude", "#{pane_id}")
	run("send-keys", "-t", pane, cmd, "Enter")
	want, _, _ := strings.Cut(cmd, " ")
	waitFor(t, func() bool { return run("display-message", "-p", "-t", pane, "#{pane_current_command}") == want })
	must(t, c.Sessions.Hook(pane, sock+",1,0", recorded(t, "02-prompt.json", c.Home)))
	return pane
}

func outsideConsole(t *testing.T) (*testkit.Console, string, func(args ...string) string, string) {
	t.Helper()
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	sock, run := ownerServer(t)
	pane := outsideClaude(t, c, sock, run, "cat")
	return c, sock, run, pane
}

func viewsOf(run func(args ...string) string) []string {
	var out []string
	for _, n := range strings.Fields(run("list-sessions", "-F", "#{session_name}")) {
		if strings.HasPrefix(n, "cv-") {
			out = append(out, n)
		}
	}
	return out
}

func TestTerminalAttachesToAnOutsideSession(t *testing.T) {
	c, _, run, _ := outsideConsole(t)
	ws := dialTerminal(t, c, hookSessionID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":100,"rows":30}`)))
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("hello\r")))
	readUntil(t, ctx, ws, "hello")
	if got := viewsOf(run); len(got) != 1 {
		t.Fatalf("views on the owner's server: %v", got)
	}
	// The watcher lives as long as the connection: it is still on after several polls.
	time.Sleep(400 * time.Millisecond)
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("again\r")))
	readUntil(t, ctx, ws, "again")
}

func TestTerminalClosesWithEndedWhenClaudeLeaves(t *testing.T) {
	c, _, run, pane := outsideConsole(t)
	ws := dialTerminal(t, c, hookSessionID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":100,"rows":30}`)))
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("hello\r")))
	readUntil(t, ctx, ws, "hello")
	run("send-keys", "-t", pane, "C-c") // cat quits: the pane is back at its shell
	for {
		_, _, err := ws.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != 4000 {
				t.Fatalf("closed with %v, want 4000", err)
			}
			break
		}
	}
	waitFor(t, func() bool { return len(viewsOf(run)) == 0 })
}

func TestTerminalRefusesAnOutsideSessionWithTheReason(t *testing.T) {
	c, _, run, pane := outsideConsole(t)
	run("send-keys", "-t", pane, "C-c")
	// Claude is back at a shell: gone, so ended (404), the same as an unknown id.
	waitFor(t, func() bool {
		_, res, err := dial(t, c, hookSessionID, testkit.Phone, "")
		return err != nil && res != nil && res.StatusCode == 404
	})

	// A session that is not in tmux at all
	// cannot open: it answers 409 and the text the board shows.
	run("kill-session", "-t", "odoo-dev")
	run("new-session", "-d", "-s", "second", "-n", "claude", "sh")
	pane2 := run("display-message", "-p", "-t", "second:claude", "#{pane_id}")
	run("send-keys", "-t", pane2, "cat", "Enter")
	waitFor(t, func() bool { return run("display-message", "-p", "-t", pane2, "#{pane_current_command}") == "cat" })
	other := "6c1d3b9f-2a4e-4d7f-8b8c-3e5f7a9b1c2d"
	raw := strings.ReplaceAll(string(recorded(t, "02-prompt.json", c.Home)), hookSessionID, other)
	// reported with no tmux socket: the pane cannot be opened
	must(t, c.Sessions.Hook(pane2, "", []byte(raw)))
	_, res, err := dial(t, c, other, testkit.Phone, "")
	if err == nil || res == nil || res.StatusCode != 409 {
		t.Fatalf("err %v, res %v, want 409", err, res)
	}
	var body struct{ Error string }
	testkit.JSON(t, res, &body)
	if body.Error != "Started outside tmux" {
		t.Fatalf("reason %q", body.Error)
	}
}

func TestClosingTheTerminalRemovesTheView(t *testing.T) {
	c, _, run, _ := outsideConsole(t)
	ws := dialTerminal(t, c, hookSessionID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":100,"rows":30}`)))
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("hello\r")))
	readUntil(t, ctx, ws, "hello")
	must(t, ws.Close(websocket.StatusNormalClosure, ""))
	waitFor(t, func() bool { return len(viewsOf(run)) == 0 })
	if !strings.Contains(run("list-sessions", "-F", "#{session_name}"), "odoo-dev") {
		t.Fatal("the owner's session went")
	}
}
