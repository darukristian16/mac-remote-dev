package local

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/sessions"
)

// sockDir is a short folder: macOS limits a socket path to 104 bytes, which t.TempDir() can pass.
func sockDir(t *testing.T) string {
	d, err := os.MkdirTemp("", "cs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

type rec struct {
	mu    sync.Mutex
	offBy time.Time
	pane  string
	tmux  string
	raw   string
	err   error
}

func (r *rec) Hook(pane, tmux string, raw []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pane, r.tmux, r.raw = pane, tmux, string(raw)
	return r.err
}

func (r *rec) Usage(context.Context) sessions.Usage { return sessions.Usage{} }
func (r *rec) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.offBy, _ = ctx.Deadline()
	return nil
}

func TestSendReachesTheHandler(t *testing.T) {
	p := filepath.Join(sockDir(t), "console.sock")
	ln, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode: %v %v", fi.Mode(), err)
	}
	r := &rec{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Serve(ctx, ln, Handler(r))
	if err := Send(p, "%3", "/tmp/tmux-1/default,99,0", strings.NewReader(`{"session_id":"x","hook_event_name":"Stop"}`), time.Second); err != nil {
		t.Fatal(err)
	}
	if r.pane != "%3" || r.tmux != "/tmp/tmux-1/default,99,0" || !strings.Contains(r.raw, `"Stop"`) {
		t.Fatalf("got %+v", r)
	}
	r.err = errors.New("bad")
	if err := Send(p, "", "", strings.NewReader(`{}`), time.Second); err == nil {
		t.Fatal("a refused event reported success")
	}
	if err := Send(p, "", "", strings.NewReader(`not json`), time.Second); err == nil {
		t.Fatal("sent input that is not JSON")
	}
	if err := Send(p, "", "", strings.NewReader(strings.Repeat(" ", MaxEvent+1)), time.Second); err == nil {
		t.Fatal("sent an event over the limit")
	}
}

func TestSendGivesUpWhenNothingListens(t *testing.T) {
	p := filepath.Join(sockDir(t), "none.sock")
	start := time.Now()
	if err := Send(p, "", "", strings.NewReader(`{}`), time.Second); err == nil {
		t.Fatal("no error with no Console")
	}
	// A listener that never answers: Send stops at its deadline.
	q := filepath.Join(sockDir(t), "mute.sock")
	ln, err := net.Listen("unix", q)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := Send(q, "", "", strings.NewReader(`{}`), 300*time.Millisecond); err == nil {
		t.Fatal("no error from a mute listener")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestListenRemovesAStaleSocketOnly(t *testing.T) {
	d := sockDir(t)
	p := filepath.Join(d, "console.sock")
	ln, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	// Still answering: a second Console is refused.
	if _, err := Listen(p); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("got %v", err)
	}
	// A stopped Console leaves the file (as after a crash): it is replaced.
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	if _, err := os.Stat(p); err != nil {
		t.Fatal("test setup: the stale socket file is gone")
	}
	ln2, err := Listen(p)
	if err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	ln2.Close()
	// A file that is not a socket is never removed.
	f := filepath.Join(d, "file.sock")
	os.WriteFile(f, []byte("keep"), 0o600)
	if _, err := Listen(f); err == nil {
		t.Fatal("listened over a regular file")
	}
	if b, _ := os.ReadFile(f); string(b) != "keep" {
		t.Fatal("a regular file was removed")
	}
}

// The Console must give up before whoever asked does. Otherwise `off` reports a failure while the
// Console goes on, and is left refusing new sessions.
func TestOffGivesUpBeforeTheAskerDoes(t *testing.T) {
	p := filepath.Join(sockDir(t), "console.sock")
	ln, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	r := &rec{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Serve(ctx, ln, Handler(r))
	asked := time.Now()
	if err := Off(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.offBy.IsZero() || !r.offBy.Before(asked.Add(offTimeout)) {
		t.Fatalf("shutting down has until %v; the asker waits until %v", r.offBy, asked.Add(offTimeout))
	}
}
