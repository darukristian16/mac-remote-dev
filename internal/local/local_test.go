package local

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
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
	// decision is what Hold answers; with block set it waits for ctx instead, then closes gone.
	decision sessions.Decision
	block    bool
	gone     chan struct{}
}

func (r *rec) Hold(ctx context.Context, pane, tmux string, raw []byte) (sessions.Decision, error) {
	r.mu.Lock()
	r.pane, r.tmux, r.raw = pane, tmux, string(raw)
	d, err, block, gone := r.decision, r.err, r.block, r.gone
	r.mu.Unlock()
	if block {
		<-ctx.Done()
		if gone != nil {
			close(gone)
		}
		return "", nil
	}
	return d, err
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

// serve runs h on a new socket and returns the socket's path.
func serve(t *testing.T, h http.Handler) string {
	t.Helper()
	p := filepath.Join(sockDir(t), "console.sock")
	ln, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go Serve(ctx, ln, h)
	return p
}

func TestAskReturnsTheDecision(t *testing.T) {
	for _, want := range []sessions.Decision{sessions.Allow, sessions.Deny, ""} {
		r := &rec{decision: want}
		p := serve(t, Handler(r))
		got, err := Ask(p, "%3", "/tmp/tmux-1/default,99,0", []byte(`{"hook_event_name":"PermissionRequest"}`), time.Second)
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
		r.mu.Lock()
		if r.pane != "%3" || r.tmux != "/tmp/tmux-1/default,99,0" || !strings.Contains(r.raw, `"PermissionRequest"`) {
			t.Fatalf("Hold got %q %q %q", r.pane, r.tmux, r.raw)
		}
		r.mu.Unlock()
	}
}

// A Console that refuses the event, or answers with something that is not a decision, gives none.
func TestAskRefusesAnythingElse(t *testing.T) {
	refused := serve(t, Handler(&rec{decision: sessions.Allow, err: errors.New("bad")}))
	if d, err := Ask(refused, "", "", []byte(`{}`), time.Second); d != "" || err == nil {
		t.Fatalf("a refused event: got %q, %v", d, err)
	}
	unknown := serve(t, Handler(&rec{decision: "maybe"}))
	if d, err := Ask(unknown, "", "", []byte(`{}`), time.Second); d != "" || err != nil {
		t.Fatalf("an unknown decision from Hold: got %q, %v", d, err)
	}
	for _, c := range []struct {
		status int
		body   string
	}{
		{200, `{"decision":"maybe"}`},
		{200, `junk`},
		{200, ``},
		{200, `{}`},
		{200, `null`},
		{200, `"allow"`},
		{200, `{"decision":""}`},
		{200, `{"decision":"Allow"}`},
		{200, `{"Decision":"allow"}`},
		{200, `{"decision":"allow","more":"x"}`},
		{200, `{"decision":"allow"} junk`},
		{200, `{"decision":"allow"}` + strings.Repeat(" ", 4096)},
		{201, `{"decision":"allow"}`},
		{500, `{"decision":"allow"}`},
	} {
		p := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		}))
		if d, err := Ask(p, "", "", []byte(`{}`), time.Second); d != "" || err == nil {
			t.Errorf("%d %.60q: got %q, %v", c.status, c.body, d, err)
		}
	}
	// A redirect is not followed to an answer.
	moved := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ask" {
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
			return
		}
		_, _ = io.WriteString(w, `{"decision":"allow"}`)
	}))
	if d, err := Ask(moved, "", "", []byte(`{}`), time.Second); d != "" || err == nil {
		t.Errorf("redirect: got %q, %v", d, err)
	}
	// An answer cut off before its end is not one.
	cut := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, `{"decision":"allow"}`)
	}))
	if d, err := Ask(cut, "", "", []byte(`{}`), time.Second); d != "" || err == nil {
		t.Errorf("cut off: got %q, %v", d, err)
	}
}

func TestAskGivesUp(t *testing.T) {
	start := time.Now()
	none := filepath.Join(sockDir(t), "none.sock")
	if d, err := Ask(none, "", "", []byte(`{}`), time.Minute); d != "" || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("nothing listening: got %q, %v", d, err)
	}
	held := serve(t, Handler(&rec{block: true}))
	if d, err := Ask(held, "", "", []byte(`{}`), 100*time.Millisecond); d != "" || err == nil {
		t.Fatalf("held past the timeout: got %q, %v", d, err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestAHookThatGoesAwayEndsTheHold(t *testing.T) {
	r := &rec{block: true, gone: make(chan struct{})}
	p := serve(t, Handler(r))
	if _, err := Ask(p, "", "", []byte(`{}`), 100*time.Millisecond); err == nil {
		t.Fatal("no error from a held ask")
	}
	select {
	case <-r.gone:
	case <-time.After(time.Second):
		t.Fatal("the hold went on after the hook left")
	}
}
