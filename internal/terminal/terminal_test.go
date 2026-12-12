package terminal

// Attach against a stand-in for tmux that records how it was run and then stays attached, so the test
// decides when the pane is "gone" while attach is still running.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
)

// attachTo serves Attach with a stand-in tmux and dials it. args reads how tmux was run, "" if never.
func attachTo(t *testing.T, server string, gone <-chan struct{}) (ws *websocket.Conn, ctx context.Context, args func() string) {
	t.Helper()
	dir := t.TempDir()
	rec := filepath.Join(dir, "args")
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$*\" > "+rec+"\necho attached\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Attach(w, r, fake, server, "name", gone)
	}))
	t.Cleanup(s.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	t.Cleanup(cancel)
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(s.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	return ws, ctx, func() string {
		b, _ := os.ReadFile(rec)
		return strings.TrimSpace(string(b))
	}
}

func sizeAndWaitAttached(t *testing.T, ctx context.Context, ws *websocket.Conn) {
	t.Helper()
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"cols":80,"rows":24}`)); err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	for !strings.Contains(seen.String(), "attached") {
		_, b, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("not attached: %v; saw %q", err, seen.String())
		}
		seen.Write(b)
	}
}

func closeStatus(ctx context.Context, ws *websocket.Conn) (websocket.StatusCode, error) {
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			return websocket.CloseStatus(err), err
		}
	}
}

func TestAttachArguments(t *testing.T) {
	for _, tc := range []struct{ name, server, want string }{
		{"the Console's own server", "", "-u attach-session -t =name"},
		{"another server", "/sock/s", "-u -S /sock/s attach-session -t =name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws, ctx, args := attachTo(t, tc.server, nil)
			sizeAndWaitAttached(t, ctx, ws)
			if got := args(); got != tc.want {
				t.Fatalf("tmux run with %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGoneWhileAttachedEndsTheTerminal(t *testing.T) {
	gone := make(chan struct{})
	ws, ctx, _ := attachTo(t, "", gone)
	sizeAndWaitAttached(t, ctx, ws)
	close(gone) // the stand-in is still attached: only gone can end this
	if code, err := closeStatus(ctx, ws); code != Ended {
		t.Fatalf("closed with %v, want %v", err, Ended)
	}
}

func TestGoneBeforeAttachStartsNoTmux(t *testing.T) {
	var started atomic.Int32
	real := startPTY
	startPTY = func(c *exec.Cmd, s *pty.Winsize) (*os.File, error) { started.Add(1); return real(c, s) }
	t.Cleanup(func() { startPTY = real })

	gone := make(chan struct{})
	close(gone)
	ws, ctx, _ := attachTo(t, "", gone) // no size is sent
	short, cancel := context.WithTimeout(ctx, SizeWait/2)
	defer cancel()
	if code, err := closeStatus(short, ws); code != Ended {
		t.Fatalf("closed with %v, want %v at once", err, Ended)
	}
	if n := started.Load(); n != 0 {
		t.Fatalf("attach was started %d times", n)
	}
}
