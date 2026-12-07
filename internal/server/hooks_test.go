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
	cmd.Env = append(os.Environ(), "CONSOLE_HOOK_SOCKET="+socket, "TMUX_PANE="+pane, "TMUX=")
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

func boardRow(t *testing.T, c *testkit.Console, id string) (row struct {
	ID, Project, Status, Mode, Detail string
	Owned                             bool
}, ok bool) {
	t.Helper()
	var l struct {
		Sessions []struct {
			ID, Project, Status, Mode, Detail string
			Owned                             bool
		} `json:"sessions"`
	}
	testkit.JSON(t, c.Get(t, testkit.Phone, "/api/sessions"), &l)
	for _, x := range l.Sessions {
		if x.ID == id {
			return x, true
		}
	}
	return row, false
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
	res := c.Get(t, testkit.Phone, "/api/sessions/"+hookSessionID+"/terminal")
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("terminal of another session: %d", res.StatusCode)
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
