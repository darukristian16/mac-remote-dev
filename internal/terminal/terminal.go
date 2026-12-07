// Package terminal joins a page's terminal (xterm.js) to a tmux session over a WebSocket: it runs
// `tmux attach` in a pseudo-terminal on the Host and copies bytes both ways. Binary messages carry the
// terminal's bytes; a text message from the page is a control message, {"cols":N,"rows":N}, which
// resizes the pseudo-terminal (and so the tmux client). When the tmux session ends, attach exits and
// the WebSocket closes with code 4000.
package terminal

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"sync"

	"github.com/coder/websocket"
	"github.com/creack/pty"
)

// Ended is the close code sent when the tmux session ended.
const Ended websocket.StatusCode = 4000

// Attach upgrades the request and attaches it to the tmux session named target, using the tmux at
// tmuxPath. The WebSocket accepts only the Console's own page: its Origin must be the request's Host
// (the library's default check), so another site open in the Phone's browser cannot attach.
func Attach(w http.ResponseWriter, r *http.Request, tmuxPath, target string) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has replied
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	cmd := exec.Command(tmuxPath, "-u", "attach-session", "-t", "="+target)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		_ = c.Close(websocket.StatusInternalError, "could not attach")
		return
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = f.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		})
	}
	defer stop()

	// tmux → page
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 32<<10)
		for {
			n, err := f.Read(buf)
			if n > 0 {
				if werr := c.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// page → tmux
	go func() {
		defer cancel()
		for {
			typ, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				var m struct{ Cols, Rows uint16 }
				if json.Unmarshal(b, &m) == nil && m.Cols > 0 && m.Rows > 0 {
					_ = pty.Setsize(f, &pty.Winsize{Cols: m.Cols, Rows: m.Rows})
				}
				continue
			}
			if _, err := f.Write(b); err != nil {
				return
			}
		}
	}()

	select {
	case <-done:
		// attach ended: the session is gone (or tmux refused); tell the page.
		_ = cmd.Wait()
		_ = c.Close(Ended, "session ended")
	case <-ctx.Done():
		stop()
		<-done
		_ = cmd.Wait()
	}
}
