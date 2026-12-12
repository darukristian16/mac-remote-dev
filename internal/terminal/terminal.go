// Package terminal joins a page's terminal (xterm.js) to a tmux session over a WebSocket: it runs
// `tmux attach` in a pseudo-terminal on the Host and copies bytes both ways. Binary messages carry the
// terminal's bytes; a text message from the page is a control message, {"cols":N,"rows":N}, which
// resizes the pseudo-terminal (and so the tmux client). The page sends its size first, and attach
// starts at it: Claude redraws for every new width, and tmux keeps each old drawing in the pane's
// history. When the tmux session ends, attach exits and the WebSocket closes with code 4000 (Ended);
// when the caller's gone channel closes, it closes the way the caller's end says.
package terminal

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
)

const (
	// Ended is the close code sent when the tmux session ended.
	Ended websocket.StatusCode = 4000
	// Off is the close code sent when the Console turned off and Claude runs on elsewhere: the page
	// says so instead of that the session ended.
	Off websocket.StatusCode = 4001
)

// End is how Attach closes the WebSocket once its gone channel has closed.
type End struct {
	Code   websocket.StatusCode
	Reason string
}

// ended is the End of a session whose tmux session ended.
var ended = End{Code: Ended, Reason: "session ended"}

// SizeWait is how long attach waits for the page's size before starting at 80x24.
const SizeWait = 2 * time.Second

// startPTY starts attach; a variable so a test can tell that none was started.
var startPTY = pty.StartWithSize

type message struct {
	typ websocket.MessageType
	b   []byte
}

// size reads a control message, {"cols":N,"rows":N}.
func size(m message) (*pty.Winsize, bool) {
	if m.typ != websocket.MessageText {
		return nil, false
	}
	var v struct{ Cols, Rows uint16 }
	if json.Unmarshal(m.b, &v) != nil || v.Cols == 0 || v.Rows == 0 {
		return nil, false
	}
	return &pty.Winsize{Cols: v.Cols, Rows: v.Rows}, true
}

// Attach upgrades the request and attaches it to the tmux session named target, using the tmux at
// tmuxPath, on the tmux server at the socket path server ("" is the Console's own, with no -S). When
// gone closes (the view was closed under it), it stops attaching and closes the WebSocket as end says,
// asked then; a nil end is Ended, and a nil gone never fires. An attach that exits after gone closed
// is closed as end says too: whoever closed gone may have removed the tmux session since. The
// WebSocket accepts only the Console's own page: its Origin must be the request's Host (the library's
// default check), so another site open in the Phone's browser cannot attach.
func Attach(w http.ResponseWriter, r *http.Request, tmuxPath, server, target string, gone <-chan struct{}, end func() End) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has replied
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	// how is how to close now: as end says once gone has closed, else as a session that ended.
	how := func() End {
		select {
		case <-gone:
			if end != nil {
				return end()
			}
		default:
		}
		return ended
	}
	closeAs := func(e End) { _ = c.Close(e.Code, e.Reason) }

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// One reader for the whole connection: cancelling a Read's context closes the WebSocket, so the
	// wait for the first message is a select on what this reader hands over, not a Read timeout.
	msgs := make(chan message)
	go func() {
		defer close(msgs)
		defer cancel()
		for {
			typ, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			select {
			case msgs <- message{typ, b}:
			case <-ctx.Done():
				return
			}
		}
	}()

	start := &pty.Winsize{Cols: 80, Rows: 24}
	var first *message
	select {
	case m, ok := <-msgs:
		if !ok {
			return
		}
		if ws, ok := size(m); ok {
			start = ws
		} else {
			first = &m
		}
	case <-time.After(SizeWait):
	case <-gone: // stop waiting for the size
	case <-ctx.Done():
		return
	}
	select {
	case <-gone:
		closeAs(how()) // closed before attach: attach to nothing
		return
	default:
	}

	args := []string{"-u"}
	if server != "" {
		args = append(args, "-S", server)
	}
	cmd := exec.Command(tmuxPath, append(args, "attach-session", "-t", "="+target)...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := startPTY(cmd, start)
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
		if first != nil && first.typ == websocket.MessageBinary {
			if _, err := f.Write(first.b); err != nil {
				return
			}
		}
		for m := range msgs {
			if ws, ok := size(m); ok {
				_ = pty.Setsize(f, ws)
				continue
			}
			if m.typ != websocket.MessageBinary {
				continue
			}
			if _, err := f.Write(m.b); err != nil {
				return
			}
		}
	}()

	select {
	case <-done:
		// attach ended: the session is gone (or tmux refused); tell the page.
		_ = cmd.Wait()
		closeAs(how())
	case <-gone:
		stop()
		<-done
		_ = cmd.Wait()
		closeAs(how())
	case <-ctx.Done():
		stop()
		<-done
		_ = cmd.Wait()
	}
}
