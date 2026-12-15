// Package local is the Console's Host-only endpoint: a Unix socket only the owner's user can open,
// never served on the tailnet. `console hook` sends Claude Code's hook events to it (SPEC: Session
// status), and `console hook --wait` asks it for the owner's answer to a permission prompt. The Menu
// bar item (ADR 0005) reads the Console's status from it and asks it to end what it started before
// turning it off.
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

	"github.com/darukristian16/mac-remote-dev/internal/quick"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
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
	// Hold applies the event as Hook does, then blocks until the owner answers its permission prompt
	// or ctx ends. "" means no decision.
	Hold(ctx context.Context, pane, tmux string, raw []byte) (sessions.Decision, error)
}

// answer is the body of a decision sent back to `console hook --wait`.
type answer struct {
	Decision sessions.Decision `json:"decision"`
}

// Console is what the local endpoint serves.
type Console interface {
	Hooks
	Usage(ctx context.Context) sessions.Usage
	Shutdown(ctx context.Context) error
}

// Combine is the Console the local endpoint serves: the Claude sessions and the Quick commands
// together (the sessions alone if q is nil). What is in use counts both; turning off stops both.
func Combine(s *sessions.Supervisor, q *quick.Service) Console {
	if q == nil {
		return s
	}
	return combined{s, q}
}

type combined struct {
	*sessions.Supervisor
	q *quick.Service
}

func (c combined) Usage(ctx context.Context) sessions.Usage {
	u := c.Supervisor.Usage(ctx)
	u.Quick = c.q.Running()
	return u
}

// Shutdown stops the Quick commands, then ends the sessions. If either fails the Console stays on:
// runs may start again, and sessions are allowed again by the Supervisor itself.
func (c combined) Shutdown(ctx context.Context) error {
	if err := c.q.Shutdown(ctx); err != nil {
		return err // before any session was ended
	}
	if err := c.Supervisor.Shutdown(ctx); err != nil {
		c.q.Resume()
		return err
	}
	return nil
}

// Handler serves the local endpoint.
func Handler(h Console) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h.Usage(r.Context()))
	})
	mux.HandleFunc("POST /off", func(w http.ResponseWriter, r *http.Request) {
		// Ending sessions once begun is finished, even if the asker goes away, but given up on before
		// the asker would: it must hear of a failure.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), offTimeout-15*time.Second)
		defer cancel()
		if err := h.Shutdown(ctx); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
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
	mux.HandleFunc("POST /ask", func(w http.ResponseWriter, r *http.Request) {
		// The whole body is read first: only then does r.Context() end when the hook goes away.
		var ev Event
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxEvent+4096))
		if err == nil {
			err = json.Unmarshal(b, &ev)
		}
		if err != nil {
			http.Error(w, "not a hook event: "+err.Error(), http.StatusBadRequest)
			return
		}
		d, err := h.Hold(r.Context(), ev.Pane, ev.Tmux, ev.Event)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if d != sessions.Allow && d != sessions.Deny {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer{d})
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
	c := client(socket)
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

// Ask sends a permission prompt's event to the Console at socket and waits up to timeout for the
// owner's answer. "" with no error means there is no decision. Only a complete 200 holding exactly
// allow or deny is a decision; anything else is "" and an error.
func Ask(socket, pane, tmux string, event []byte, timeout time.Duration) (sessions.Decision, error) {
	body, err := json.Marshal(Event{Pane: pane, Tmux: tmux, Event: event})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://console/ask", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	c := client(socket)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	const most = 1024 // an answer is a few bytes
	b, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err != nil {
		return "", err
	}
	switch res.StatusCode {
	case http.StatusNoContent:
		return "", nil
	case http.StatusOK:
		// A map, not a struct: struct fields match keys in any case.
		var a map[string]sessions.Decision
		if len(b) <= most && json.Unmarshal(b, &a) == nil && len(a) == 1 {
			if d := a["decision"]; d == sessions.Allow || d == sessions.Deny {
				return d, nil
			}
		}
		return "", errors.New("console: not a decision")
	}
	return "", fmt.Errorf("console: %s", bytes.TrimSpace(b))
}

// ErrUnreachable means no Console answers on the socket: it is off, or not working.
var ErrUnreachable = errors.New("the Console is not answering")

// offTimeout bounds ending every session; each is given a few seconds to exit, all at once.
const offTimeout = 45 * time.Second

func client(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			c, err := d.DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
			}
			return c, nil
		},
	}}
}

// ask makes one request of the Console and returns its answer if it is want.
func ask(ctx context.Context, socket, method, path string, want int, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://console"+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := client(socket).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, MaxEvent))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != want {
		return nil, fmt.Errorf("console: %s", bytes.TrimSpace(b))
	}
	return b, nil
}

// GetStatus asks the Console at socket what it is using.
func GetStatus(ctx context.Context, socket string) (sessions.Usage, error) {
	var u sessions.Usage
	b, err := ask(ctx, socket, http.MethodGet, "/status", http.StatusOK, 5*time.Second)
	if err != nil {
		return u, err
	}
	return u, json.Unmarshal(b, &u)
}

// Off asks the Console at socket to end everything it started. The Console itself keeps running.
func Off(ctx context.Context, socket string) error {
	_, err := ask(ctx, socket, http.MethodPost, "/off", http.StatusNoContent, offTimeout)
	return err
}
