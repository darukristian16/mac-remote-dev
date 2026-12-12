package server_test

// The Terminal screen of a Claude session started in tmux elsewhere (issue 24): the Console opens it
// through a view on the pane's own tmux server. Two real tmux servers run here: the Console's (the
// wrapper of newRealHost) and an "owner" one on a -S socket of the test's own. Neither is the owner's.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/darukristian16/mac-remote-dev/internal/local"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

// claudeStandIn is what an outside pane runs as Claude. It answers in capitals, which the echo of the
// terminal that carries the typing never does: reading "HELLO" proves the pane got "hello".
const claudeStandIn = "tr a-z A-Z"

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
	run("new-session", "-d", "-s", "base", "sleep", "600")
	return sock, run
}

// outsideClaude puts a session on the owner's server running cmd in a pane (after a shell, not a login
// one) and reports it to the Console as its hook would. It returns the pane.
func outsideClaude(t *testing.T, c *testkit.Console, sock string, run func(args ...string) string, cmd string) string {
	t.Helper()
	run("new-session", "-d", "-s", "odoo-dev", "-n", "claude", "sh", "-i")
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
	pane := outsideClaude(t, c, sock, run, claudeStandIn)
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
	readUntil(t, ctx, ws, "HELLO")
	if got := viewsOf(run); len(got) != 1 {
		t.Fatalf("views on the owner's server: %v", got)
	}
	// The watcher lives as long as the connection: it is still on after several polls.
	time.Sleep(400 * time.Millisecond)
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("again\r")))
	readUntil(t, ctx, ws, "AGAIN")
}

func TestTerminalClosesWithEndedWhenClaudeLeaves(t *testing.T) {
	c, _, run, pane := outsideConsole(t)
	ws := dialTerminal(t, c, hookSessionID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":100,"rows":30}`)))
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("hello\r")))
	readUntil(t, ctx, ws, "HELLO")
	run("send-keys", "-t", pane, "C-c") // tr quits: the pane is back at its shell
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

	// Any other refusal answers 409 with the reason the board shows: here a session whose hook named
	// no tmux socket, so it was started outside tmux as far as the Console knows.
	run("kill-session", "-t", "odoo-dev")
	run("new-session", "-d", "-s", "second", "-n", "claude", "sh", "-i")
	pane2 := run("display-message", "-p", "-t", "second:claude", "#{pane_id}")
	run("send-keys", "-t", pane2, "cat", "Enter")
	waitFor(t, func() bool { return run("display-message", "-p", "-t", pane2, "#{pane_current_command}") == "cat" })
	other := "6c1d3b9f-2a4e-4d7f-8b8c-3e5f7a9b1c2d"
	raw := strings.ReplaceAll(string(recorded(t, "02-prompt.json", c.Home)), hookSessionID, other)
	must(t, c.Sessions.Hook(pane2, "", []byte(raw)))
	_, res, err := dial(t, c, other, testkit.Phone, "")
	if err == nil || res == nil || res.StatusCode != 409 {
		t.Fatalf("err %v, res %v, want 409", err, res)
	}
	var body struct{ Error string }
	testkit.JSON(t, res, &body)
	if body.Error != "Started outside tmux. Start it with the cc alias to open it here." {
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
	readUntil(t, ctx, ws, "HELLO")
	must(t, ws.Close(websocket.StatusNormalClosure, ""))
	waitFor(t, func() bool { return len(viewsOf(run)) == 0 })
	if !strings.Contains(run("list-sessions", "-F", "#{session_name}"), "odoo-dev") {
		t.Fatal("the owner's session went")
	}
}

// logTmux makes the Console's tmux wrapper, which every tmux command goes through (the owner's
// server's too, with -S), log its arguments. Call it before the Console starts. It returns the log.
func logTmux(t *testing.T, h realHost, extra string) func() string {
	t.Helper()
	b, err := os.ReadFile(h.tmux)
	must(t, err)
	log := filepath.Join(t.TempDir(), "tmux.log")
	must(t, os.WriteFile(h.tmux, []byte(strings.Replace(string(b), "#!/bin/sh\n",
		"#!/bin/sh\necho \"$*\" >> "+log+"\n"+extra, 1)), 0o755))
	return func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
}

// loggedConsole is outsideConsole with every tmux command logged.
func loggedConsole(t *testing.T, extra string) (*testkit.Console, func(args ...string) string, string, func() string) {
	t.Helper()
	h := newRealHost(t, "wait")
	log := logTmux(t, h, extra)
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	sock, run := ownerServer(t)
	pane := outsideClaude(t, c, sock, run, claudeStandIn)
	return c, run, pane, log
}

// A request that will not become a terminal must have no effect on anyone's tmux. Every tmux command
// about a view names it (cv-…), and the handler has returned by the time the reply arrives, so the
// log of tmux commands is complete then.
func TestTerminalChecksTheRequestBeforeOpeningAView(t *testing.T) {
	c, _, _, log := loggedConsole(t, "")
	for _, origin := range []string{"https://evil.example", "null"} {
		_, res, err := dial(t, c, hookSessionID, testkit.Phone, origin)
		if err == nil || res == nil || res.StatusCode != 403 {
			t.Fatalf("origin %q: err %v, res %v, want 403", origin, err, res)
		}
		var body struct{ Error string }
		testkit.JSON(t, res, &body)
		if body.Error == "" {
			t.Fatalf("origin %q: no message", origin)
		}
	}
	// A page's plain GET (an image, a fetch without CORS) carries no Origin.
	res := c.Get(t, testkit.Phone, "/api/sessions/"+hookSessionID+"/terminal")
	res.Body.Close()
	if res.StatusCode != 426 {
		t.Fatalf("plain GET: %d, want 426", res.StatusCode)
	}
	if got := log(); strings.Contains(got, "cv-") {
		t.Fatalf("a view was touched:\n%s", got)
	}
	ws := dialTerminal(t, c, hookSessionID, testkit.Phone, c.URL) // the Console's own page
	ws.CloseNow()
	waitFor(t, func() bool { return strings.Contains(log(), "cv-") }) // the log does see views
}

// Claude leaves after the upgrade and before the page has sent its size: the terminal ends at once,
// without waiting for the size, and nothing is attached.
func TestTerminalEndsWhenClaudeLeavesBeforeTheSizeArrives(t *testing.T) {
	c, run, pane, log := loggedConsole(t, "")
	ws := dialTerminal(t, c, hookSessionID, testkit.Phone, "")
	run("send-keys", "-t", pane, "C-c")
	// Well under terminal.SizeWait (2s).
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _, err := ws.Read(ctx)
	if websocket.CloseStatus(err) != 4000 {
		t.Fatalf("closed with %v, want 4000", err)
	}
	time.Sleep(200 * time.Millisecond) // an attach on the way would have run by now
	if got := log(); strings.Contains(got, "attach-session") {
		t.Fatalf("attached after Claude left:\n%s", got)
	}
}

func TestTerminalDoesNotRepeatTmuxsErrorToThePage(t *testing.T) {
	c, _, _, _ := loggedConsole(t, `case "$*" in *"link-window"*) echo "no good on /private/sock" >&2; exit 1;; esac
`)
	_, res, err := dial(t, c, hookSessionID, testkit.Phone, "")
	if err == nil || res == nil || res.StatusCode != 500 {
		t.Fatalf("err %v, res %v, want 500", err, res)
	}
	var body struct{ Error string }
	testkit.JSON(t, res, &body)
	if body.Error != "The Claude session could not be opened." {
		t.Fatalf("error %q", body.Error)
	}
}

// A session started outside the Console but on the Console's own tmux server: its view is there too,
// and attach needs no -S.
func TestTerminalAttachesToAnOutsideSessionOnTheConsolesServer(t *testing.T) {
	h := newRealHost(t, "wait")
	log := logTmux(t, h, "")
	run := func(args ...string) string {
		out, err := exec.Command(h.tmux, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	// The Console knows which server is its own from its own sessions.
	_, own, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)
	sock := run("display-message", "-p", "-t", own.Tmux+":", "#{socket_path}")
	outsideClaude(t, c, sock, run, claudeStandIn)

	ws := dialTerminal(t, c, hookSessionID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":100,"rows":30}`)))
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("hello\r")))
	readUntil(t, ctx, ws, "HELLO")
	if got := log(); !strings.Contains(got, "-u attach-session -t =cv-") {
		t.Fatalf("not attached without -S:\n%s", got)
	}
}

// closeOf reads ws until it closes and says how it was closed.
func closeOf(t *testing.T, ctx context.Context, ws *websocket.Conn) websocket.CloseError {
	t.Helper()
	for {
		_, _, err := ws.Read(ctx)
		if err == nil {
			continue
		}
		var ce websocket.CloseError
		if !errors.As(err, &ce) {
			t.Fatalf("not closed by the Console: %v", err)
		}
		return ce
	}
}

// openTerminal attaches a terminal to id and waits until typing reaches its pane.
func openTerminal(t *testing.T, ctx context.Context, c *testkit.Console, id string) *websocket.Conn {
	t.Helper()
	ws := dialTerminal(t, c, id, testkit.Phone, "")
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":100,"rows":30}`)))
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("hello\r")))
	readUntil(t, ctx, ws, "HELLO")
	return ws
}

// When the owner splits Claude's window, the new pane is the view's active one: the terminal closes
// for the page to try again, with the reason the board gives, and the view goes.
func TestTerminalClosesWhenAnotherPaneTakesClaudesWindow(t *testing.T) {
	c, _, run, pane := outsideConsole(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws := openTerminal(t, ctx, c, hookSessionID)
	run("split-window", "-t", pane, "sleep 600")
	ce := closeOf(t, ctx, ws)
	if ce.Code != websocket.StatusTryAgainLater || ce.Reason != "Claude shares its window with other panes" {
		t.Fatalf("closed with %d %q", ce.Code, ce.Reason)
	}
	waitFor(t, func() bool { return len(viewsOf(run)) == 0 })
}

// Console off removes the view but Claude runs on in the owner's tmux: the page is told the Console
// turned off (4001), not that the session ended. A session the Console started does end: 4000.
func TestConsoleOffClosesAnOutsideTerminalAsTurnedOff(t *testing.T) {
	c, _, run, _ := outsideConsole(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	code, own, msg := startSession(t, c, canon(t, filepath.Join(c.Home, "dev/projects/app")), false)
	if code != 200 {
		t.Fatalf("start: %d %s", code, msg)
	}
	mine := dialTerminal(t, c, own.ID, testkit.Phone, "")
	must(t, mine.Write(ctx, websocket.MessageText, []byte(`{"cols":100,"rows":30}`)))
	ws := openTerminal(t, ctx, c, hookSessionID)

	must(t, local.Off(ctx, c.HookSocket))
	if ce := closeOf(t, ctx, ws); ce.Code != 4001 || ce.Reason != "The Console turned off." {
		t.Fatalf("outside terminal closed with %d %q, want 4001", ce.Code, ce.Reason)
	}
	if ce := closeOf(t, ctx, mine); ce.Code != 4000 {
		t.Fatalf("the Console's own terminal closed with %d %q, want 4000", ce.Code, ce.Reason)
	}
	waitFor(t, func() bool { return len(viewsOf(run)) == 0 })
	if !strings.Contains(run("list-sessions", "-F", "#{session_name}"), "odoo-dev") {
		t.Fatal("Console off ended the owner's session")
	}
}

// The owner moves Claude's window, in its session or to another: the view is linked to the window and
// stays on it, so the terminal goes on as it was.
func TestTerminalStaysOnClaudeWhenItsWindowMoves(t *testing.T) {
	c, _, run, _ := outsideConsole(t)
	run("new-window", "-d", "-t", "=odoo-dev:", "-n", "other", "sleep", "600")
	run("new-session", "-d", "-s", "elsewhere", "sleep", "600")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ws := openTerminal(t, ctx, c, hookSessionID)
	run("move-window", "-s", "=odoo-dev:claude", "-t", "=odoo-dev:7")
	run("swap-window", "-s", "=odoo-dev:7", "-t", "=odoo-dev:other")
	run("move-window", "-s", "=odoo-dev:other", "-t", "=elsewhere:")
	time.Sleep(500 * time.Millisecond) // several of the watcher's polls
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("moved\r")))
	readUntil(t, ctx, ws, "MOVED")
}

// Someone kills the view in tmux while Claude stays alone in its window: the terminal closes for the
// page to try again, and the next open works.
func TestTerminalComesBackAfterItsViewIsKilled(t *testing.T) {
	c, _, run, _ := outsideConsole(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ws := openTerminal(t, ctx, c, hookSessionID)
	views := viewsOf(run)
	if len(views) != 1 {
		t.Fatalf("views %v", views)
	}
	run("kill-session", "-t", "="+views[0])
	if ce := closeOf(t, ctx, ws); ce.Code != websocket.StatusTryAgainLater || ce.Reason != "The view was closed in tmux" {
		t.Fatalf("closed with %d %q", ce.Code, ce.Reason)
	}
	again := openTerminal(t, ctx, c, hookSessionID)
	must(t, again.Write(ctx, websocket.MessageBinary, []byte("again\r")))
	readUntil(t, ctx, again, "AGAIN")
}

// The owner joins Claude's pane to another window: the terminal closes for the page to try again with
// the board's reason, and opening is refused while it is shared.
func TestTerminalSaysSharedAfterClaudesPaneJoinsAnotherWindow(t *testing.T) {
	c, _, run, pane := outsideConsole(t)
	run("new-window", "-d", "-t", "=odoo-dev:", "-n", "other", "sleep", "600")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ws := openTerminal(t, ctx, c, hookSessionID)
	run("join-pane", "-d", "-s", pane, "-t", "=odoo-dev:other")
	if ce := closeOf(t, ctx, ws); ce.Code != websocket.StatusTryAgainLater || ce.Reason != "Claude shares its window with other panes" {
		t.Fatalf("closed with %d %q", ce.Code, ce.Reason)
	}
	_, res, err := dial(t, c, hookSessionID, testkit.Phone, "")
	if err == nil || res == nil || res.StatusCode != 409 {
		t.Fatalf("err %v, res %v, want 409 while shared", err, res)
	}
}

// Claude's window closing because Claude went with it still says the session ended.
func TestTerminalSaysEndedWhenClaudesWindowCloses(t *testing.T) {
	c, _, run, _ := outsideConsole(t)
	run("new-window", "-d", "-t", "=odoo-dev:", "-n", "other", "sleep", "600")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ws := openTerminal(t, ctx, c, hookSessionID)
	run("kill-window", "-t", "=odoo-dev:claude")
	if ce := closeOf(t, ctx, ws); ce.Code != 4000 {
		t.Fatalf("closed with %d %q, want 4000", ce.Code, ce.Reason)
	}
}
