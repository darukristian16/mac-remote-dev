package server_test

// Session status through the real seam: recorded Claude Code hook events (internal/sessions/testdata)
// piped into the built `console hook`, read back from GET /api/sessions.

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/sessions"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

const hookSessionID = "5b0c2a8e-1f3d-4c6e-9a7b-2d4e6f8a0b1c"

func recorded(t *testing.T, name, home string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "sessions", "testdata", "hooks", name))
	if err != nil {
		t.Fatal(err)
	}
	return []byte(strings.ReplaceAll(string(b), "{{home}}", home))
}

// runHook runs `console hook` as Claude Code would and checks it stayed silent and exited 0.
func runHook(t *testing.T, bin, socket, pane string, stdin []byte) {
	t.Helper()
	cmd := exec.Command(bin, "hook")
	cmd.Env = append(os.Environ(), "CONSOLE_HOOK_SOCKET="+socket, "TMUX_PANE="+pane, "TMUX=", "CLAUDE_CODE_SESSION_ATTENDED=1")
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	start := time.Now()
	if err := cmd.Run(); err != nil {
		t.Fatalf("console hook: %v (stderr %q)", err, errOut.String())
	}
	if out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("console hook printed %q / %q", out.String(), errOut.String())
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("console hook took %v", d)
	}
}

// startWaitHook starts `console hook --wait` as Claude Code would, with attended as
// CLAUDE_CODE_SESSION_ATTENDED. The function it returns waits a few seconds for the hook to exit,
// checks it exited 0 with nothing on stderr, and gives its stdout.
func startWaitHook(t *testing.T, bin, socket, attended string, stdin []byte) func() string {
	t.Helper()
	cmd := exec.Command(bin, "hook", "--wait")
	cmd.Env = append(os.Environ(), "CONSOLE_HOOK_SOCKET="+socket, "TMUX_PANE=", "TMUX=", "CLAUDE_CODE_SESSION_ATTENDED="+attended)
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var exit error
	go func() { exit = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	return func() string {
		t.Helper()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("console hook --wait did not exit")
		}
		if exit != nil || errOut.Len() != 0 {
			t.Fatalf("console hook --wait: %v (stderr %q)", exit, errOut.String())
		}
		return out.String()
	}
}

// waitForAsk polls the board until session id shows a prompt to answer.
func waitForAsk(t *testing.T, c *testkit.Console, id string) sessions.Ask {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if x, ok := boardRow(t, c, id); ok && x.Ask != nil {
			return *x.Ask
		}
	}
	t.Fatal("the board never showed the prompt")
	return sessions.Ask{}
}

type row struct {
	ID, Project, Status, Mode, Detail string
	Owned                             bool
	Ask                               *sessions.Ask
}

func boardRow(t *testing.T, c *testkit.Console, id string) (none row, ok bool) {
	t.Helper()
	var l struct {
		Sessions []row `json:"sessions"`
	}
	testkit.JSON(t, c.Get(t, testkit.Phone, "/api/sessions"), &l)
	for _, x := range l.Sessions {
		if x.ID == id {
			return x, true
		}
	}
	return none, false
}

func TestHookEventsReachTheBoard(t *testing.T) {
	bin := testkit.ConsoleBinary(t)
	c := testkit.Start(t, testkit.Options{})
	alpha := filepath.Join(c.Home, "dev", "projects", "alpha")
	must(t, os.MkdirAll(filepath.Join(alpha, ".git"), 0o755))
	stream := c.Get(t, testkit.Phone, "/api/events")
	defer stream.Body.Close()

	steps := []struct{ file, status, mode, detail string }{
		{"01-startup.json", "done", "", ""},
		{"02-prompt.json", "working", "default", "Run the shell command: touch made-by-claude.txt"},
		{"04-permission.json", "needs_you", "default", "Asks to use Bash: Create empty file made-by-claude.txt"},
		{"07-stop.json", "done", "default", "Done. Created made-by-claude.txt."},
		{"08-stopfailure.json", "failed", "auto", "Stopped: rate limited"},
		{"09-end.json", "ended", "auto", ""},
	}
	for _, st := range steps {
		runHook(t, bin, c.HookSocket, "%12", recorded(t, st.file, c.Home))
		x, ok := boardRow(t, c, hookSessionID)
		if !ok {
			t.Fatalf("after %s: not on the board", st.file)
		}
		if x.Status != st.status || x.Mode != st.mode || x.Detail != st.detail {
			t.Fatalf("after %s: got %s/%q/%q, want %s/%q/%q", st.file, x.Status, x.Mode, x.Detail, st.status, st.mode, st.detail)
		}
		if x.Owned {
			t.Fatal("a session started outside the Console is owned")
		}
		if want, _ := filepath.EvalSymlinks(alpha); x.Project != want && x.Project != alpha {
			t.Fatalf("project = %q, want %q", x.Project, alpha)
		}
	}
	saw := false
	for _, e := range testkit.ReadEvents(t, stream, 40, 5*time.Second) {
		saw = saw || e.Name == "sessions"
	}
	if !saw {
		t.Fatal("the live stream did not say the sessions changed")
	}
	// A session the Console did not start opens no terminal.
	_, res, err := dial(t, c, hookSessionID, testkit.Phone, "")
	if err == nil || res == nil || res.StatusCode != http.StatusNotFound {
		t.Fatalf("terminal of another session: %v, %v", res, err)
	}
}

// The hook never disturbs Claude: silent, exit 0, quick, with the Console off, a bad event, or a
// PermissionRequest (whose output Claude Code could read as a decision).
func TestHookIsSilentWhateverHappens(t *testing.T) {
	bin := testkit.ConsoleBinary(t)
	c := testkit.Start(t, testkit.Options{})
	runHook(t, bin, c.HookSocket, "", recorded(t, "04-permission.json", c.Home))
	runHook(t, bin, c.HookSocket, "", []byte("not json"))
	runHook(t, bin, c.HookSocket, "", []byte(`{"hook_event_name":"Stop"}`))
	runHook(t, bin, c.HookSocket, "", nil)
	off := filepath.Join(t.TempDir(), "off.sock")
	runHook(t, bin, off, "", recorded(t, "04-permission.json", c.Home))
}

// permissionConsole is a Console with the Project the recorded permission prompt comes from.
func permissionConsole(t *testing.T) *testkit.Console {
	t.Helper()
	c := testkit.Start(t, testkit.Options{})
	must(t, os.MkdirAll(filepath.Join(c.Home, "dev", "projects", "alpha", ".git"), 0o755))
	return c
}

// What `console hook --wait` prints is what runs a command: only the owner's own answer.
func TestWaitHookPrintsTheOwnersDecision(t *testing.T) {
	bin := testkit.ConsoleBinary(t)
	for _, tc := range []struct {
		decision sessions.Decision
		stdout   string
	}{
		{sessions.Allow, `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}` + "\n"},
		{sessions.Deny, `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"Denied from the Console by the owner."}}}` + "\n"},
	} {
		t.Run(string(tc.decision), func(t *testing.T) {
			c := permissionConsole(t)
			wait := startWaitHook(t, bin, c.HookSocket, "1", recorded(t, "04-permission.json", c.Home))
			ask := waitForAsk(t, c, hookSessionID)
			if ask.Command != "touch made-by-claude.txt" || ask.Folder != "~/dev/projects/alpha" {
				t.Fatalf("ask = %+v", ask)
			}
			must(t, c.Sessions.Answer(hookSessionID, ask.ID, tc.decision))
			if got := wait(); got != tc.stdout {
				t.Fatalf("printed %q, want %q", got, tc.stdout)
			}
		})
	}
}

// A run nobody is watching, and a subagent's prompt, are reported and left to the terminal.
func TestWaitHookDoesNotWait(t *testing.T) {
	bin := testkit.ConsoleBinary(t)
	for _, tc := range []struct{ name, attended, file string }{
		{"attended unset", "", "04-permission.json"},
		{"not attended", "0", "04-permission.json"},
		{"subagent", "1", "10-permission-subagent.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := permissionConsole(t)
			if got := startWaitHook(t, bin, c.HookSocket, tc.attended, recorded(t, tc.file, c.Home))(); got != "" {
				t.Fatalf("printed %q", got)
			}
			x, ok := boardRow(t, c, hookSessionID)
			if !ok || x.Status != "needs_you" || x.Ask != nil {
				t.Fatalf("on the board: %v %+v", ok, x)
			}
		})
	}
}

func TestWaitHookIsSilentWhenTheConsoleIsOff(t *testing.T) {
	bin := testkit.ConsoleBinary(t)
	c := permissionConsole(t)
	off := filepath.Join(t.TempDir(), "off.sock")
	for name, wait := range map[string]func() string{
		"console off": startWaitHook(t, bin, off, "1", recorded(t, "04-permission.json", c.Home)),
		"not JSON":    startWaitHook(t, bin, c.HookSocket, "1", []byte("not json")),
		"no input":    startWaitHook(t, bin, c.HookSocket, "1", nil),
		"no session":  startWaitHook(t, bin, c.HookSocket, "1", []byte(`{"hook_event_name":"PermissionRequest"}`)),
	} {
		if got := wait(); got != "" {
			t.Fatalf("%s: printed %q", name, got)
		}
	}
}

func TestWaitHookIsSilentWhenTheConsoleStops(t *testing.T) {
	bin := testkit.ConsoleBinary(t)
	c := permissionConsole(t)
	wait := startWaitHook(t, bin, c.HookSocket, "1", recorded(t, "04-permission.json", c.Home))
	waitForAsk(t, c, hookSessionID)
	c.StopSocket()
	if got := wait(); got != "" {
		t.Fatalf("printed %q", got)
	}
}
