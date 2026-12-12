package sessions

// Views (issue 24): a Claude session started in tmux elsewhere opens as a Terminal screen through a
// view, a tmux session cv-<id8> grouped with the pane's session on the pane's own tmux server. The
// view shows Claude's window and nothing else: its keys are locked (no prefix, no root table), so a
// binding in the owner's tmux.conf cannot move it, and keys reach Claude unchanged. The current
// window is per session, so nothing on the owner's side is selected or moved. Measured on tmux 3.8.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrRefused is wrapped by the error of an Open that is refused; the error's text is the reason,
// worded for the board.
var ErrRefused = errors.New("refused")

// refused is an ErrRefused whose text is only the reason.
type refused string

func (r refused) Error() string        { return string(r) }
func (r refused) Is(target error) bool { return target == ErrRefused }

// whyGone is the refusal of an id that is not on the board.
const whyGone = "This session is no longer on the board"

// viewTable is the key table a view uses: one that exists (tmux needs that) and binds nothing that
// matters, so no key of the owner's root table reaches the view.
const viewTable = "cvnone"

// View is a view session to attach to: Name on the tmux server Server, "" for the Console's own.
type View struct{ Server, Name string }

// viewUse is one view and who uses it.
type viewUse struct {
	v     View
	t     *track
	srv   string // the track's server, as inspect takes it
	pane  string
	users int           // OpenView calls not yet closed
	live  int           // OpenView calls whose context has not ended
	left  chan struct{} // closed when Claude has left
	once  sync.Once
	stop  context.CancelFunc // stops the watcher
	done  chan struct{}      // closed when the watcher has stopped
}

func viewKey(v View) string { return v.Server + "\x00" + v.Name }

// OpenView opens a running session the Console did not start, by its row's id or Claude's id: it
// checks the pane again, makes the view (or counts one more user of it) and returns it with a
// channel that is closed when Claude has left (the session ended, the pane is gone or back at a
// shell). Each OpenView needs one CloseView. ctx bounds the open; once the contexts of all of a
// view's users have ended, nobody watches it any more.
func (s *Supervisor) OpenView(ctx context.Context, id string) (View, <-chan struct{}, error) {
	row, t, server, pane, err := s.outside(id)
	if err != nil {
		return View{}, nil, err
	}
	if why := s.serverRefusal(server); why != "" {
		return View{}, nil, refused(why)
	}
	f, ok := s.inspect(ctx, server, pane)
	if !ok {
		return View{}, nil, errors.New("tmux could not be read")
	}
	why := s.refusal(server, f)
	s.mu.Lock()
	if t.pane == pane && t.server == server {
		t.refusal, t.checked = why, true
	}
	s.mu.Unlock()
	if why != "" {
		return View{}, nil, refused(why)
	}
	if len(row) > 8 {
		row = row[:8]
	}
	v := View{Name: consoleViewName + row}
	if !s.isOwnServer(server) {
		v.Server = server
	}
	key := viewKey(v)

	s.viewMu.Lock()
	defer s.viewMu.Unlock()
	s.mu.Lock()
	u := s.views[key]
	s.mu.Unlock()
	if u == nil || !s.viewExists(ctx, v) {
		// A new view, or one tmux removed when its last client left: (re)make it, locked.
		if u == nil {
			s.killView(ctx, v) // one an earlier Console left behind
		}
		if err := s.makeView(ctx, v, f); err != nil {
			return View{}, nil, err
		}
	}
	s.mu.Lock()
	if u == nil {
		u = &viewUse{v: v, t: t, srv: server, pane: pane, left: make(chan struct{})}
		s.views[key] = u
	}
	u.users++
	u.live++
	if u.done == nil || isDone(u.done) {
		wctx, stop := context.WithCancel(context.WithoutCancel(ctx))
		u.stop, u.done = stop, make(chan struct{})
		go s.watchView(wctx, key, u, u.done)
	}
	s.mu.Unlock()
	context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if u.live--; u.live <= 0 {
			u.stop()
		}
	})
	return v, u.left, nil
}

// CloseView counts one user of v down and removes the view when none is left.
func (s *Supervisor) CloseView(ctx context.Context, v View) {
	key := viewKey(v)
	s.viewMu.Lock()
	defer s.viewMu.Unlock()
	s.mu.Lock()
	u := s.views[key]
	if u == nil {
		s.mu.Unlock()
		return // closed already, or Claude left
	}
	u.users--
	last := u.users <= 0
	if last {
		delete(s.views, key)
		u.stop()
	}
	s.mu.Unlock()
	if last {
		s.killView(ctx, v)
	}
}

// SweepViews removes every view (a tmux session named cv-…) on the Console's own tmux server and on
// the servers of the outside sessions it knows, and nothing else. A view outlives its user only if
// the Console stopped before closing it.
func (s *Supervisor) SweepViews(ctx context.Context) {
	s.viewMu.Lock() // a view being made now is not swept between its list and its kill
	defer s.viewMu.Unlock()
	servers := []string{""}
	s.mu.Lock()
	for _, o := range s.others {
		if !o.owned && o.t.server != "" && !s.isOwnServer(o.t.server) && !slices.Contains(servers, o.t.server) {
			servers = append(servers, o.t.server)
		}
	}
	s.mu.Unlock()
	for _, srv := range servers {
		if s.serverRefusal(srv) != "" {
			continue // never run tmux on a server that is not the owner's
		}
		out, err := s.tmuxOn(ctx, srv, "list-sessions", "-F", "#{session_name}")
		if err != nil {
			continue // no server, or none to read: nothing to sweep
		}
		for _, name := range strings.Split(strings.TrimSpace(out), "\n") {
			if strings.HasPrefix(name, consoleViewName) {
				s.killView(ctx, View{Server: srv, Name: name})
			}
		}
	}
}

// outside finds the running outside session id names (its row's id or Claude's id) and where its
// pane is.
func (s *Supervisor) outside(id string) (row string, t *track, server, pane string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[id]; ok {
		return "", nil, "", "", refused(whyConsole)
	}
	for sid, x := range s.tracks {
		if _, ok := s.sessions[sid]; ok && x.hookID == id {
			return "", nil, "", "", refused(whyConsole)
		}
	}
	o, row := s.others[id], id
	if o == nil {
		for rid, x := range s.others {
			if x.t.hookID == id {
				o, row = x, rid
				break
			}
		}
	}
	switch {
	case o == nil:
		return "", nil, "", "", refused(whyGone)
	case o.owned:
		return "", nil, "", "", refused(whyConsole)
	case o.t.status == Ended:
		return "", nil, "", "", refused(whyLeft)
	case o.t.pane == "":
		return "", nil, "", "", refused(whyNoTmux)
	}
	return row, o.t, o.t.server, o.t.pane, nil
}

// serverRefusal is "" if tmux may be run on server, else why not: a socket that is gone is a server
// that stopped, which took Claude's pane with it.
func (s *Supervisor) serverRefusal(server string) string {
	if server == "" || s.isOwnServer(server) {
		return ""
	}
	if err := checkSocket(server, os.Getuid()); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return whyLeft
		}
		return whyForeignTmux
	}
	return ""
}

// makeView makes the view v of the pane f: grouped with its session, showing its window, keys locked.
// destroy-unattached is set by a hook when a client attaches: set on a view nobody has attached yet,
// it removes the view at once (measured, tmux 3.8). Anything half made is removed.
func (s *Supervisor) makeView(ctx context.Context, v View, f paneFacts) error {
	target := "=" + v.Name + ":"
	_, err := s.tmuxOn(ctx, v.Server,
		"bind-key", "-T", viewTable, "F12", "send-keys", "F12", ";",
		"new-session", "-d", "-t", "="+f.Session, "-s", v.Name, ";",
		"set-option", "-t", target, "status", "off", ";",
		"set-option", "-t", target, "prefix", "None", ";",
		"set-option", "-t", target, "prefix2", "None", ";",
		"set-option", "-t", target, "key-table", viewTable, ";",
		"set-hook", "-t", target, "client-attached", "set-option -t "+target+" destroy-unattached on", ";",
		"select-window", "-t", target+f.WindowID)
	if err != nil {
		s.killView(ctx, v)
		return err
	}
	return nil
}

func (s *Supervisor) viewExists(ctx context.Context, v View) bool {
	_, err := s.tmuxOn(ctx, v.Server, "has-session", "-t", "="+v.Name)
	return err == nil
}

// killView removes the view v, if its server may be run. It runs even when ctx has ended.
func (s *Supervisor) killView(ctx context.Context, v View) {
	if !strings.HasPrefix(v.Name, consoleViewName) || s.serverRefusal(v.Server) != "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	_, _ = s.tmuxOn(ctx, v.Server, "kill-session", "-t", "="+v.Name)
}

// watchView checks every Poll whether Claude has left u's pane; then it closes u.left and removes
// the view.
func (s *Supervisor) watchView(ctx context.Context, key string, u *viewUse, done chan struct{}) {
	defer close(done)
	tick := time.NewTicker(s.o.Poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if !s.claudeLeft(ctx, u) {
			continue
		}
		s.viewMu.Lock()
		s.mu.Lock()
		if s.views[key] == u {
			delete(s.views, key)
		}
		s.mu.Unlock()
		u.once.Do(func() { close(u.left) })
		s.killView(ctx, u.v)
		s.viewMu.Unlock()
		return
	}
}

// claudeLeft reports whether u's session ended, or its pane is gone or back at a shell.
func (s *Supervisor) claudeLeft(ctx context.Context, u *viewUse) bool {
	s.mu.Lock()
	ended := u.t.status == Ended
	s.mu.Unlock()
	if ended {
		return true
	}
	switch s.serverRefusal(u.srv) {
	case whyLeft:
		return true
	case whyForeignTmux:
		return false // not ours to run any more; the board says so, and the view is swept later
	}
	f, ok := s.inspect(ctx, u.srv, u.pane)
	return ok && (!f.Exists || atShell(f.Command))
}

func isDone(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
