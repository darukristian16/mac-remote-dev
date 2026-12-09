package server_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

// startAt starts a session with the page's terminal size in the request.
func startAt(t *testing.T, c *testkit.Console, path string, size map[string]any) (int, sessionView, string) {
	t.Helper()
	body := map[string]any{"path": path, "worktree": false}
	for k, v := range size {
		body[k] = v
	}
	res := c.Post(t, testkit.Phone, "/api/sessions", body)
	var r struct {
		Session *sessionView
		Error   string
	}
	code := res.StatusCode
	testkit.JSON(t, res, &r)
	if r.Session == nil {
		return code, sessionView{}, r.Error
	}
	return code, *r.Session, r.Error
}

// Claude draws its first screen at the size it starts at and again for each new one, and tmux keeps
// both: a session starts at the size the page's terminal will have, so there is one drawing.
func TestSessionStartsAtTheSizeThePageSendsAndTheTerminalThenChangesNothing(t *testing.T) {
	h := newRealHost(t, "sizes")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	code, s, msg := startAt(t, c, canon(t, filepath.Join(home, "dev/projects/app")), map[string]any{"cols": 48, "rows": 29})
	if code != 200 {
		t.Fatalf("start: %d %s", code, msg)
	}
	if got := h.read(t, "sizes"); got != "29 48\n" {
		t.Fatalf("claude started at %q, want \"29 48\\n\"", got)
	}

	ws := dialTerminal(t, c, s.ID, testkit.Phone, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	must(t, ws.Write(ctx, websocket.MessageText, []byte(`{"cols":48,"rows":29}`)))
	time.Sleep(800 * time.Millisecond) // a resize would show up here
	if got := h.read(t, "sizes"); got != "29 48\n" {
		t.Fatalf("sizes after attaching: %q, want only the start size", got)
	}
}

func TestSessionStartsAt120By40WithoutAUsableSize(t *testing.T) {
	for name, size := range map[string]map[string]any{
		"none":       nil,
		"zero":       {"cols": 0, "rows": 0},
		"huge":       {"cols": 5000, "rows": 5000},
		"negative":   {"cols": -3, "rows": 20},
		"only cols":  {"cols": 60},
		"too narrow": {"cols": 4, "rows": 30},
		"too short":  {"cols": 60, "rows": 2},
	} {
		t.Run(name, func(t *testing.T) {
			h := newRealHost(t, "sizes")
			home := t.TempDir()
			mkdir(t, home, "dev/projects/app/.git")
			c := startConsole(t, h, home)
			if code, _, msg := startAt(t, c, canon(t, filepath.Join(home, "dev/projects/app")), size); code != 200 {
				t.Fatalf("start: %d %s", code, msg)
			}
			if got := h.read(t, "sizes"); got != "40 120\n" {
				t.Fatalf("claude started at %q, want \"40 120\\n\"", got)
			}
		})
	}
}

func TestResumeStartsAtTheSizeThePageSends(t *testing.T) {
	h := newRealHost(t, "sizes")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	putTranscript(t, home, app, "cccccccc-0000-4000-8000-000000000000", "hello", time.Now())
	c := startConsole(t, h, home)
	res := c.Post(t, testkit.Phone, "/api/sessions/resume", map[string]any{"path": app, "id": "cccccccc-0000-4000-8000-000000000000", "cols": 52, "rows": 31})
	var r struct{ Error string }
	testkit.JSON(t, res, &r)
	if res.StatusCode != 200 {
		t.Fatalf("resume: %d %s", res.StatusCode, r.Error)
	}
	if got := strings.TrimSpace(h.read(t, "sizes")); got != "31 52" {
		t.Fatalf("claude resumed at %q, want \"31 52\"", got)
	}
}
