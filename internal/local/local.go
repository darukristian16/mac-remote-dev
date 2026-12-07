// Package local is the Console's Host-only endpoint: a Unix socket only the owner's user can open,
// never served on the tailnet. `console hook` sends Claude Code's hook events to it (SPEC: Session
// status); the Menu bar item (ADR 0005) will read the Console's status from it.
package local

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// MaxEvent bounds one hook event. Claude Code's events are a few kilobytes; a tool's input can be
// larger, and nothing beyond this is needed for the board.
const MaxEvent = 1 << 20

// Event is what `console hook` sends: the hook's input as Claude Code gave it, $TMUX_PANE, and $TMUX
// (which names the tmux server: pane ids repeat across servers).
type Event struct {
	Pane  string          `json:"pane"`
	Tmux  string          `json:"tmux"`
	Event json.RawMessage `json:"event"`
}

// Hooks receives hook events.
type Hooks interface {
	Hook(pane, tmux string, raw []byte) error
}

// Handler serves the local endpoint.
func Handler(h Hooks) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) {
		var ev Event
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxEvent+4096)).Decode(&ev); err != nil {
			http.Error(w, "not a hook event: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := h.Hook(ev.Pane, ev.Tmux, ev.Event); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// Listen opens the socket at path with mode 0600. A socket file left by a Console that stopped is
// removed; one that answers belongs to a Console still running, and is an error.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(path); err == nil {
		if c, err := net.DialTimeout("unix", path, 500*time.Millisecond); err == nil {
			c.Close()
			return nil, fmt.Errorf("%s is in use: another Console is running", path)
		}
		fi, _ := os.Lstat(path)
		if fi == nil || fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket; move it away", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// Serve serves h on ln until ctx ends.
func Serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Send reads one hook event from in and sends it with pane and tmux to the Console at socket, within timeout.
func Send(socket, pane, tmux string, in io.Reader, timeout time.Duration) error {
	b, err := io.ReadAll(io.LimitReader(in, MaxEvent+1))
	if err != nil {
		return err
	}
	if len(b) > MaxEvent {
		return errors.New("hook event too large")
	}
	if !json.Valid(b) {
		return errors.New("hook input is not JSON")
	}
	body, _ := json.Marshal(Event{Pane: pane, Tmux: tmux, Event: b})
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://console/hook", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("console: %s", bytes.TrimSpace(msg))
	}
	return nil
}
