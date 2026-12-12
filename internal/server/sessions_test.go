package server_test

// Claude sessions through the API, against the real tmux on a socket of the test's own (so no test
// touches the owner's sessions) and a stand-in `claude` that records how it was started and echoes
// what it is sent.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/server"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

type realHost struct {
	tmux   string // wrapper: the real tmux on this test's socket
	claude string // the stand-in
	rec    string // where the stand-in writes what it saw
}

// newRealHost makes the wrapper and the stand-in. behaviour is "wait" (runs until sent /exit),
// "sizes" (writes its terminal's size to rec/sizes at start and on every resize, as Claude redraws on
// each) or a line to print before exiting 1 at once.
func newRealHost(t *testing.T, behaviour string) realHost {
	t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		for _, p := range []string{"/opt/homebrew/bin/tmux", "/usr/local/bin/tmux"} {
			if _, e := os.Stat(p); e == nil {
				real = p
			}
		}
	}
	if real == "" {
		t.Skip("tmux is not installed")
	}
	dir := t.TempDir()
	sock := fmt.Sprintf("ct%d", time.Now().UnixNano()%1e9)
	h := realHost{tmux: filepath.Join(dir, "tmux"), claude: filepath.Join(dir, "claude"), rec: filepath.Join(dir, "rec")}
	must(t, os.MkdirAll(h.rec, 0o755))
	must(t, os.WriteFile(h.tmux, []byte("#!/bin/sh\nexec "+real+" -L "+sock+" -f /dev/null \"$@\"\n"), 0o755))
	body := `printf '%s\n' "$@" > ` + h.rec + `/args
env > ` + h.rec + `/env
pwd > ` + h.rec + `/pwd
eval "last=\${$#}"; [ -d "$last" ] && echo yes > ` + h.rec + `/lastdir
`
	if behaviour == "wait" {
		body += `echo "Claude stand-in ready"
while IFS= read -r line; do
  echo "got $line"
  case "$line" in *"/exit") echo "$line" > ` + h.rec + `/exit; exit 0;; esac
done
`
	} else if behaviour == "sizes" {
		body += `stty size >> ` + h.rec + `/sizes
trap 'stty size >> ` + h.rec + `/sizes' WINCH
echo "Claude stand-in ready"
while :; do sleep 1 & wait $!; done
`
	} else {
		body += "echo '" + behaviour + "'\nexit 1\n"
	}
	must(t, os.WriteFile(h.claude, []byte("#!/bin/sh\n"+body), 0o755))
	t.Cleanup(func() {
		_ = exec.Command(h.tmux, "kill-server").Run()
		removeSocket(sock)
	})
	return h
}

// removeSocket removes the socket file of the tmux server named -L name, which tmux can leave behind
// after kill-server. It does not ask tmux where it is: the server has often exited by now.
func removeSocket(name string) {
	dir := os.Getenv("TMUX_TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}
	_ = os.Remove(filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), name))
}

func (h realHost) programs() hostprog.Programs {
	return hostprog.Programs{hostprog.Tmux: h.tmux, hostprog.Claude: h.claude}
}

func (h realHost) read(t *testing.T, name string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, err := os.ReadFile(filepath.Join(h.rec, name))
		if err == nil && len(b) > 0 {
			return string(b)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the stand-in never wrote %s", name)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h realHost) tmuxSessions(t *testing.T) []string {
	t.Helper()
	out, _ := exec.Command(h.tmux, "list-sessions", "-F", "#{session_name}").Output()
	return strings.Fields(string(out))
}

func startConsole(t *testing.T, h realHost, home string) *testkit.Console {
	t.Helper()
	return testkit.Start(t, testkit.Options{Home: home, Shell: "/bin/sh", Programs: h.programs()})
}

// startConsolePolling is startConsole with the Host's tmux sessions read only every poll.
func startConsolePolling(t *testing.T, h realHost, home string, poll time.Duration) *testkit.Console {
	t.Helper()
	return testkit.Start(t, testkit.Options{Home: home, Shell: "/bin/sh", Programs: h.programs(), Poll: poll})
}

func sessionList(t *testing.T, c *testkit.Console) []sessionView {
	t.Helper()
	var l struct{ Sessions []sessionView }
	res := c.Get(t, testkit.Phone, "/api/sessions")
	if res.StatusCode != 200 {
		t.Fatalf("GET /api/sessions: %d", res.StatusCode)
	}
	testkit.JSON(t, res, &l)
	return l.Sessions
}

// running is the list without ended sessions (they stay on the board as Ended).
func running(l []sessionView) []sessionView {
	var out []sessionView
	for _, x := range l {
		if x.Status != "ended" {
			out = append(out, x)
		}
	}
	return out
}

type sessionView struct {
	ID, Project, Worktree, Tmux, Status string
	Owned                               bool
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func startSession(t *testing.T, c *testkit.Console, path string, worktree bool) (int, sessionView, string) {
	t.Helper()
	res := c.Post(t, testkit.Phone, "/api/sessions", map[string]any{"path": path, "worktree": worktree})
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

func TestStartSessionRunsClaudeInTheProjectWithTheConsolesID(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	app := canon(t, filepath.Join(home, "dev/projects/app"))

	code, s, msg := startSession(t, c, app, false)
	if code != 200 {
		t.Fatalf("start: %d %s", code, msg)
	}
	if !uuidRe.MatchString(s.ID) || s.Tmux != "cs-"+s.ID[:8] || s.Project != app || s.Worktree != "" {
		t.Fatalf("session %+v", s)
	}
	if args := strings.Fields(h.read(t, "args")); strings.Join(args, " ") != "--session-id "+s.ID+" --add-dir "+filepath.Join(c.Uploads, s.ID[:8]) {
		t.Fatalf("claude args %q", args)
	}
	if h.read(t, "lastdir") != "yes\n" {
		t.Fatal("the uploads folder was not there when claude started")
	}
	if pwd := strings.TrimSpace(h.read(t, "pwd")); canon(t, pwd) != app {
		t.Fatalf("claude ran in %s", pwd)
	}
	env := h.read(t, "env")
	for _, kv := range []string{"DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "DISABLE_FEEDBACK_COMMAND=1", "CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1"} {
		if !strings.Contains(env, kv+"\n") {
			t.Errorf("claude's environment lacks %s", kv)
		}
	}
	if strings.Contains(env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC") {
		t.Error("claude's environment turns off non-essential traffic (and with it feature flags)")
	}
	if l := sessionList(t, c); len(l) != 1 || l[0].ID != s.ID {
		t.Fatalf("list %+v", l)
	}
	if got := h.tmuxSessions(t); len(got) != 1 || got[0] != s.Tmux {
		t.Fatalf("tmux sessions %v", got)
	}
	if out, _ := exec.Command(h.tmux, "show-options", "-s", "-v", "focus-events").Output(); strings.TrimSpace(string(out)) != "on" {
		t.Fatalf("focus-events %q, want on (Claude asks for it)", out)
	}
}

func TestSeveralSessionsPerProject(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	for i := 0; i < 2; i++ {
		if code, _, msg := startSession(t, c, app, false); code != 200 {
			t.Fatalf("start %d: %d %s", i, code, msg)
		}
	}
	if l := sessionList(t, c); len(l) != 2 || l[0].ID == l[1].ID {
		t.Fatalf("list %+v", l)
	}
}

func TestWorktreeSessionNeedsAGitRepo(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git", "notes")
	c := startConsole(t, h, home)
	notes := canon(t, filepath.Join(home, "notes"))
	res := c.Post(t, testkit.Phone, "/api/projects", map[string]string{"path": notes})
	res.Body.Close()

	if code, _, msg := startSession(t, c, notes, true); code != 400 || !strings.Contains(msg, "not a git repo") {
		t.Fatalf("worktree in a plain folder: %d %q", code, msg)
	}
	code, s, msg := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), true)
	if code != 200 || s.Worktree != "console-"+s.ID[:8] {
		t.Fatalf("worktree start: %d %q %+v", code, msg, s)
	}
	if args := strings.Join(strings.Fields(h.read(t, "args")), " "); args != "--session-id "+s.ID+" --worktree "+s.Worktree+" --add-dir "+filepath.Join(c.Uploads, s.ID[:8]) {
		t.Fatalf("claude args %q", args)
	}
}

func TestUnknownProjectIsRefused(t *testing.T) {
	h := newRealHost(t, "wait")
	c := startConsole(t, h, t.TempDir())
	if code, _, msg := startSession(t, c, "/nowhere", false); code != 404 || !strings.Contains(msg, "not a Project") {
		t.Fatalf("got %d %q", code, msg)
	}
	if got := h.tmuxSessions(t); len(got) != 0 {
		t.Fatalf("tmux sessions %v", got)
	}
}

func TestClaudeThatExitsAtOnceIsAFailedStartWithItsReason(t *testing.T) {
	h := newRealHost(t, "Not logged in · Please run /login")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	code, _, msg := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)
	if code != 422 || !strings.Contains(msg, "Not logged in") {
		t.Fatalf("got %d %q", code, msg)
	}
	if l := sessionList(t, c); len(l) != 0 {
		t.Fatalf("list %+v", l)
	}
	if got := h.tmuxSessions(t); len(got) != 0 {
		t.Fatalf("tmux sessions left: %v", got)
	}
}

func TestEndAsksClaudeToExitAndClosesTheSession(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	_, s, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)

	res := c.Post(t, testkit.Phone, "/api/sessions/end", map[string]string{"id": s.ID})
	if res.StatusCode != 200 {
		t.Fatalf("end: %d", res.StatusCode)
	}
	res.Body.Close()
	if !strings.HasSuffix(strings.TrimSpace(h.read(t, "exit")), "/exit") {
		t.Fatal("claude was not sent /exit")
	}
	if l := sessionList(t, c); len(l) != 1 || l[0].ID != s.ID || l[0].Status != "ended" || !l[0].Owned || l[0].Tmux != "" {
		t.Fatalf("an ended session stays on the board as Ended: %+v", l)
	}
	if got := h.tmuxSessions(t); len(got) != 0 {
		t.Fatalf("tmux sessions left: %v", got)
	}
	// Ending it again is not an error.
	res = c.Post(t, testkit.Phone, "/api/sessions/end", map[string]string{"id": s.ID})
	if res.StatusCode != 200 {
		t.Fatalf("second end: %d", res.StatusCode)
	}
	res.Body.Close()
}

func TestARestartedConsoleAdoptsRunningSessions(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	first := startConsole(t, h, home)
	_, s, _ := startSession(t, first, app, false)

	second := startConsole(t, h, home)
	waitFor(t, func() bool { l := sessionList(t, second); return len(l) == 1 && l[0].ID == s.ID && l[0].Project == app })
}

func TestASessionClosedOutsideTheConsoleLeavesTheList(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	_, s, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)
	must(t, exec.Command(h.tmux, "kill-session", "-t", s.Tmux).Run())
	waitFor(t, func() bool {
		l := sessionList(t, c)
		return len(running(l)) == 0 && len(l) == 1 && l[0].Status == "ended"
	})
}

func TestTerminalCarriesBothWaysAndClosesWhenTheSessionEnds(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	_, s, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)

	ws := dialTerminal(t, c, s.ID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":100,"rows":30}`)))
	readUntil(t, ctx, ws, "Claude stand-in ready")
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("hello\r")))
	readUntil(t, ctx, ws, "got hello")

	res := c.Post(t, testkit.Phone, "/api/sessions/end", map[string]string{"id": s.ID})
	res.Body.Close()
	for {
		_, _, err := ws.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != 4000 {
				t.Fatalf("closed with %v, want 4000", err)
			}
			break
		}
	}
}

// Claude redraws for every new width, and tmux keeps the old drawing in the history Scrollback shows:
// a terminal attaches at the size the page sends first, never at a size of its own on the way.
func TestTerminalAttachesAtThePagesSizeWithNoOtherSizeOnTheWay(t *testing.T) {
	h := newRealHost(t, "sizes")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	_, s, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)
	before := h.read(t, "sizes")

	ws := dialTerminal(t, c, s.ID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	time.Sleep(500 * time.Millisecond) // the page sizes its terminal once shown, a round trip later
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":48,"rows":29}`)))
	waitFor(t, func() bool { return strings.HasSuffix(h.read(t, "sizes"), "29 48\n") })
	time.Sleep(300 * time.Millisecond) // a later size would show up here
	if got := strings.TrimPrefix(h.read(t, "sizes"), before); got != "29 48\n" {
		t.Fatalf("sizes after attaching: %q, want only \"29 48\\n\"", got)
	}
}

// A page that sends no size first (or bytes first) still gets its terminal.
func TestTerminalAttachesWithoutASizeFirst(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	_, s, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)

	ws := dialTerminal(t, c, s.ID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, ws.Write(ctx, websocket.MessageBinary, []byte("first\r")))
	readUntil(t, ctx, ws, "got first")

	ws2 := dialTerminal(t, c, s.ID, testkit.Phone, "")
	readUntil(t, ctx, ws2, "got first") // tmux draws the screen on attach, with no size sent
}

func TestTerminalRefusesStrangersForeignPagesAndEndedSessions(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	_, s, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)

	for _, tc := range []struct {
		name, device, origin, id string
		want                     int
	}{
		{"unknown device", testkit.Stranger, "", s.ID, 403},
		{"foreign page", testkit.Phone, "https://evil.example", s.ID, 403},
		{"no such session", testkit.Phone, "", "00000000-0000-4000-8000-000000000000", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, res, err := dial(t, c, tc.id, tc.device, tc.origin)
			if err == nil || res == nil || res.StatusCode != tc.want {
				code := 0
				if res != nil {
					code = res.StatusCode
				}
				t.Fatalf("err %v, status %d, want %d", err, code, tc.want)
			}
		})
	}
}

// ---- helpers ------------------------------------------------------------------------------------

var _ = server.SessionList{}

func canon(t *testing.T, p string) string {
	t.Helper()
	c, err := filepath.EvalSymlinks(p)
	must(t, err)
	return c
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func dial(t *testing.T, c *testkit.Console, id, device, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	hdr := http.Header{}
	if device != testkit.NoDevice {
		hdr.Set(testkit.DeviceHeader, device)
	}
	if origin != "" {
		hdr.Set("Origin", origin)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(c.URL, "http")+"/api/sessions/"+id+"/terminal", &websocket.DialOptions{HTTPHeader: hdr})
}

func dialTerminal(t *testing.T, c *testkit.Console, id, device, origin string) *websocket.Conn {
	t.Helper()
	ws, _, err := dial(t, c, id, device, origin)
	must(t, err)
	t.Cleanup(func() { ws.CloseNow() })
	return ws
}

func readUntil(t *testing.T, ctx context.Context, ws *websocket.Conn, want string) {
	t.Helper()
	var seen strings.Builder
	for !strings.Contains(seen.String(), want) {
		_, b, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %q: %v; saw %q", want, err, seen.String())
		}
		seen.Write(b)
	}
}
