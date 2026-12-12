package sessions

// Views (issue 24): a Claude session started in tmux elsewhere opens as a Terminal screen through a
// view, a tmux session cv-<id8> of its own on the pane's own tmux server, tagged as the Console's
// (@console-view), whose one window is Claude's, linked to it: the window is in the owner's session
// and in the view. The view shows Claude's pane and nothing else: it has no other window, and its keys
// are locked (no prefix, no root table), so a binding in the owner's tmux.conf cannot move its client
// elsewhere, and keys reach Claude unchanged. Nothing on the owner's side is selected or moved. What
// the owner does can still change what the view shows: tmux removes the view when Claude's window
// closes or Claude's pane leaves it, and the view goes within ViewPoll when it shows more than
// Claude's pane (a split, another pane selected). Moving or swapping Claude's window leaves the view on
// it. Measured on tmux 3.8.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrRefused is wrapped by the error of an Open that is refused; the error's text is the reason,
// worded for the board.
var ErrRefused = errors.New("refused")

// ErrEnded is matched by the refusal of an Open for an id that names no running outside session: it is
// not on the board, Claude has left its pane, or the id cannot name a view.
var ErrEnded = errors.New("ended")

// refused is an ErrRefused whose text is only the reason.
type refused string

func (r refused) Error() string { return string(r) }
func (r refused) Is(target error) bool {
	return target == ErrRefused || target == ErrEnded && (r == whyGone || r == whyLeft || r == whyBadID)
}

// Refusals of an Open that the board does not show.
const (
	whyGone     = "This session is no longer on the board"
	whyBadID    = "This session's id cannot name a view"
	whyTaken    = "Another session's view has this name"
	whyTurnsOff = "The Console is turning off."
	whyNotView  = "A tmux session of the owner's has this view's name"
	whyViewShut = "The view was closed in tmux"
)

// whyViewMade is why an Open is refused when tmux made the view other than asked: a hook in the
// owner's tmux config (session-created, after-new-session) added a window to it, or an option removed
// it. The board shows it for viewHold, and Open runs no tmux meanwhile: the page tries again every
// few seconds, and each view made would run that hook again.
const whyViewMade = "A hook or option in your tmux config changes new sessions, so a view cannot show Claude alone"

// viewHold is how long whyViewMade holds after a view came out wrong.
const viewHold = time.Minute

// tagView is the session option that tags a view as the Console's. Only a tagged session is ever
// removed as a view: the owner may name a session cv-… too.
const tagView = "@console-view"

// viewNames is what a view's name can be: cv- and at most 8 characters of a session id. It goes into
// tmux command strings (hooks, if-shell), so it must never hold a space, quote or semicolon.
var viewNames = regexp.MustCompile(`^cv-[0-9A-Za-z-]{1,8}$`)

// sessionID is a tmux session id, as list-sessions gives it.
var sessionID = regexp.MustCompile(`^\$[0-9]+$`)

// ViewPoll is how often an open view is checked by default (Options.ViewPoll): the longest the
// owner's other pane can show on the Phone after a split or another pane selected, and a shell Claude
// was typed into after Claude was killed.
const ViewPoll = 200 * time.Millisecond

// viewTable is the key table a view uses. It has no bindings and needs none: a client's key table is
// made when it is first used, and a key not found in the session's own key-table goes to the pane
// rather than to the root table (measured, tmux 3.8). So no key of the owner's root table, and no
// prefix, reaches the view.
const viewTable = "cvnone"

// View is a view session to attach to: Name on the tmux server Server, "" for the Console's own.
// Each OpenView hands out its own View; give that one to CloseView. Closing it again, or a copy of
// it, does nothing, and so does closing a View OpenView did not hand out. Two Views of one view are
// not equal: compare Server and Name, never Views.
type View struct {
	Server, Name string
	open         *viewOpen // the open this View was handed out for
}

// viewOpen is one OpenView call. Its fields are guarded by s.mu.
type viewOpen struct {
	u      *viewUse
	closed bool
	after  func() bool // stops the context.AfterFunc that counts its context's end
}

// viewUse is one view and who uses it. Its fields after users are guarded by s.mu.
type viewUse struct {
	v        View
	key      string
	t        *track
	row      string // the id of the row it was opened on
	srv      string // the track's server, as inspect takes it
	pane     string
	home     string        // the id of the owner's session Claude's pane was in at open ($N)
	users    int           // OpenView calls not yet closed
	live     int           // OpenView calls whose context has not ended
	left     chan struct{} // closed when the view was closed under its users (leave)
	end      ViewEnd       // why; written once, before left is closed
	once     sync.Once
	watching bool               // a watcher runs and has not been told to stop
	stop     context.CancelFunc // tells the current watcher to stop
	done     chan struct{}      // closed when the current watcher has stopped
	opens    map[*viewOpen]bool // the opens not yet closed
}

// ViewEnd is why a view was closed under its users.
type ViewEnd int

const (
	// ClaudeLeft: its pane is gone, dead or back at a shell, the view's session sent its exit
	// (claudeExited), or the session moved to another pane.
	ClaudeLeft ViewEnd = iota
	// NotClaudeOnly: the view showed more than Claude's pane: its window has another pane, or another
	// pane is its active one (the owner split Claude's window or selected another pane of it). Claude
	// may still run: a new Open is judged again.
	NotClaudeOnly
	// ConsoleOff: the Console turned off. Claude runs on in the owner's tmux.
	ConsoleOff
)

// String is the reason in words.
func (e ViewEnd) String() string {
	switch e {
	case NotClaudeOnly:
		return whyShared
	case ConsoleOff:
		return "The Console turned off."
	}
	return whyLeft
}

// Ended says why the view was closed under its users. It is ClaudeLeft until the channel OpenView
// gave with v has closed.
func (v View) Ended() ViewEnd {
	if v.open == nil {
		return ClaudeLeft
	}
	u := v.open.u
	select {
	case <-u.left:
		return u.end // written before left was closed
	default:
		return ClaudeLeft
	}
}

func viewKey(v View) string { return v.Server + "\x00" + v.Name }

// leave tells u's users, once, that the view was closed under them, and why.
func (u *viewUse) leave(why ViewEnd) {
	u.once.Do(func() {
		u.end = why
		close(u.left)
	})
}

// OpenView opens a running session the Console did not start, by its row's id or Claude's id: it
// checks the pane again, makes the view (or counts one more user of it) and returns it with a
// channel that is closed when the view is closed under its users; View.Ended says why. That is when
// Claude has left (the pane is gone, dead or back at a shell, or the view's session sent its exit,
// claudeExited), when the view shows more than Claude's pane, or when the Console turns off.
// /clear's SessionEnd does not close it: /clear starts the next session in the same pane. Each
// OpenView needs one CloseView. ctx bounds the open; once the contexts of all of a view's users have
// ended, nobody watches it any more.
func (s *Supervisor) OpenView(ctx context.Context, id string) (View, <-chan struct{}, error) {
	row, t, server, pane, err := s.outside(id)
	if err != nil {
		return View{}, nil, err
	}
	if why := s.serverRefusal(server); why != "" {
		return View{}, nil, refused(why)
	}
	s.mu.Lock()
	held := s.o.Now().Before(t.viewHeld)
	s.mu.Unlock()
	if held {
		return View{}, nil, refused(whyViewMade) // a view came out wrong just now: make none
	}
	f, ok := s.inspect(ctx, server, pane)
	if !ok {
		return View{}, nil, errors.New("tmux could not be read")
	}
	rowID := row
	if len(row) > 8 {
		row = row[:8]
	}
	v := View{Name: consoleViewName + row}
	if !s.isOwnServer(server) {
		v.Server = server
	}
	key := viewKey(v)
	why := s.refusal(server, f)
	s.mu.Lock()
	// The owner ended their session while this session's view was open: Claude runs on in that view,
	// which a new open shares. Never a view nobody counts: removing it would end Claude.
	inView := why == whyConsoleView && s.inItsView(t, server, pane, f)
	if inView {
		why = ""
	}
	news := t.pane == pane && t.server == server && t.opening(why)
	s.mu.Unlock()
	if news {
		s.notify()
	}
	if why != "" {
		return View{}, nil, refused(why)
	}

	s.viewMu.Lock()
	defer s.viewMu.Unlock()
	if err := ctx.Err(); err != nil {
		return View{}, nil, err // waited for another view too long: make nothing
	}
	tctx, cancel := context.WithTimeout(ctx, hostTimeout)
	defer cancel()
	s.mu.Lock()
	u, off := s.views[key], s.off
	s.mu.Unlock()
	switch {
	case off:
		return View{}, nil, refused(whyTurnsOff)
	case u != nil && u.t != t:
		return View{}, nil, refused(whyTaken) // never hand out another session's view
	case inView && (u == nil || u.pane != pane || u.srv != server):
		return View{}, nil, refused(whyConsoleView) // its view went meanwhile: Claude with it
	case u != nil && (u.pane != pane || u.srv != server):
		// The session moved to another pane: its old view goes, and its users are told.
		s.mu.Lock()
		s.dropView(u)
		s.mu.Unlock()
		u.leave(ClaudeLeft)
		if err := s.killView(tctx, u.v, u.home); err != nil {
			return View{}, nil, err // its windows are not all moved out: make nothing over it
		}
		u = nil
	}
	exists, ours, err := s.viewState(tctx, v)
	if err != nil {
		return View{}, nil, err // tmux could not say: make nothing, remove nothing
	}
	if exists && !ours {
		return View{}, nil, refused(whyNotView) // the owner's own session: never touched
	}
	if u == nil && exists {
		// One left behind, by an earlier Console or by a removal that failed.
		if err := s.killView(tctx, v, ""); err != nil {
			return View{}, nil, err // makeView would remove it, windows and all
		}
	}
	if u == nil || !exists {
		// A new view, or one tmux removed when its last client left: (re)make it, locked.
		if err := s.makeView(tctx, v, f); err != nil {
			if errors.Is(err, ErrRefused) {
				s.holdView(t, server, pane)
			}
			return View{}, nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if u == nil {
		u = &viewUse{v: v, key: key, t: t, row: rowID, srv: server, pane: pane, home: f.SessID, left: make(chan struct{}), opens: map[*viewOpen]bool{}}
		s.views[key] = u
	}
	u.users++
	u.live++
	if !u.watching {
		wctx, stop := context.WithCancel(context.WithoutCancel(ctx))
		u.stop, u.done, u.watching = stop, make(chan struct{}), true
		go s.watchView(wctx, u, u.done)
	}
	o := &viewOpen{u: u}
	u.opens[o] = true
	o.after = context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.unwatchedBy(u) // runs at most once, and then CloseView's o.after() is false
	})
	out := v
	out.open = o
	return out, u.left, nil
}

// CloseView closes the open v was handed out for, once, and removes the view when no open is left.
// A View whose view has gone already (Claude left, Console off, a new pane) closes nothing more.
func (s *Supervisor) CloseView(ctx context.Context, v View) {
	o := v.open
	if o == nil {
		return // not handed out by OpenView
	}
	s.viewMu.Lock()
	defer s.viewMu.Unlock()
	s.mu.Lock()
	u := o.u
	if o.closed {
		s.mu.Unlock()
		return
	}
	o.closed = true
	delete(u.opens, o)
	if o.after() {
		s.unwatchedBy(u) // its context had not ended: it no longer counts as watching
	}
	if s.views[u.key] != u {
		s.mu.Unlock()
		return
	}
	u.users--
	last := u.users <= 0
	if last {
		s.dropView(u)
	}
	s.mu.Unlock()
	if last {
		_ = s.killView(ctx, u.v, u.home) // a view it could not remove is left for a sweep or an Open
	}
}

// SweepViews removes every view (a tmux session tagged as one) on the Console's own tmux server and on
// the servers of the outside sessions it knows, and nothing else, and forgets the views it counted;
// their users are told the Console turned off. A view outlives its users only if the Console stopped
// before closing it.
func (s *Supervisor) SweepViews(ctx context.Context) {
	s.viewMu.Lock() // a view being made now is not swept between its list and its kill
	defer s.viewMu.Unlock()
	servers := []string{""}
	var dropped []*viewUse
	homes := map[string]string{} // a counted view's owner's session, by server and name
	s.mu.Lock()
	for _, u := range s.views {
		if u.v.Server != "" && !slices.Contains(servers, u.v.Server) {
			servers = append(servers, u.v.Server) // its row may have left the board
		}
		s.dropView(u)
		dropped = append(dropped, u)
		homes[u.v.Server+"\x00"+u.v.Name] = u.home
	}
	for _, o := range s.others {
		if !o.owned && o.t.server != "" && !s.isOwnServerLocked(o.t.server) && !slices.Contains(servers, o.t.server) {
			servers = append(servers, o.t.server)
		}
	}
	s.mu.Unlock()
	for _, u := range dropped {
		u.leave(ConsoleOff) // whoever waits only on left is told
	}
	for _, srv := range servers {
		if s.viewRefusal(srv) != "" {
			continue // never run tmux on a server that is not the owner's
		}
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
		// By its id: an id is never used again on a server, so the session killed is the one listed.
		out, err := s.tmuxOn(sctx, srv, "list-sessions", "-F", "#{session_id}\t#{session_name}\t#{"+tagView+"}")
		if err == nil {
			for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
				if f := strings.Split(l, "\t"); len(f) == 3 && f[2] != "" && sessionID.MatchString(f[0]) && viewNames.MatchString(f[1]) {
					// Windows made in it since are kept: unless all are moved out, so is the view.
					if _, err := s.rescueStrays(sctx, View{Server: srv, Name: f[1]}, homes[srv+"\x00"+f[1]], ""); err == nil {
						_, _ = s.tmuxOn(sctx, srv, "kill-session", "-t", f[0])
					}
				}
			}
		}
		cancel()
	}
}

// dropView forgets u: it is no longer handed out or counted, its watcher stops and its opens'
// AfterFuncs are released. Called with s.mu held.
func (s *Supervisor) dropView(u *viewUse) {
	if s.views[u.key] == u {
		delete(s.views, u.key)
	}
	s.stopWatch(u)
	for o := range u.opens {
		o.after()
	}
	clear(u.opens)
}

// unwatchedBy counts one open fewer whose context lives, and stops the watcher when none is left.
// Called with s.mu held.
func (s *Supervisor) unwatchedBy(u *viewUse) {
	if u.live--; u.live <= 0 {
		s.stopWatch(u)
	}
}

// stopWatch tells u's watcher to stop. Called with s.mu held.
func (s *Supervisor) stopWatch(u *viewUse) {
	if u.watching {
		u.stop()
		u.watching = false
	}
}

// outside finds the running outside session id names (its row's id or Claude's id) and where its
// pane is.
func (s *Supervisor) outside(id string) (row string, t *track, server, pane string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.off {
		return "", nil, "", "", refused(whyTurnsOff)
	}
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
	case !hookID.MatchString(row):
		return "", nil, "", "", refused(whyBadID) // it names the view and goes into a tmux command
	case o.owned:
		return "", nil, "", "", refused(whyConsole)
	case o.t.status == Ended:
		return "", nil, "", "", refused(whyLeft)
	case o.t.pane == "":
		return "", nil, "", "", refused(whyNoTmux)
	case o.t.server == "":
		return "", nil, "", "", refused(whyForeignTmux) // a pane id from no known server
	}
	return row, o.t, o.t.server, o.t.pane, nil
}

// serverRefusal is "" if tmux may be run on a session's server, else why not. A socket that is gone
// is a server that stopped, which took Claude's pane with it. An empty server is not the Console's:
// a pane id never crosses servers.
func (s *Supervisor) serverRefusal(server string) string {
	if s.isOwnServer(server) {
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

// viewRefusal is serverRefusal for a View's server, where "" is the Console's own.
func (s *Supervisor) viewRefusal(server string) string {
	if server == "" {
		return ""
	}
	return s.serverRefusal(server)
}

// viewHolder is what a new view runs until Claude's window takes its place: a program tmux starts from
// its argv, not through a shell, that ends by itself. A window made with no command would run the
// default shell as a login shell, and the window then dropped can leave that shell running with no
// parent (measured, tmux 3.8).
var viewHolder = []string{"/bin/sleep", "10"}

// makeView makes the view v of the pane f in one tmux command, which stops at the first that fails: a
// session of its own on a placeholder (viewHolder), tagged as the Console's at once (so no untagged
// view ever exists), keys locked, and last Claude's window linked in place of the placeholder (-k), so
// the view has that one window and shows nothing else. destroy-unattached is set by a hook when a
// client attaches: set on a view nobody has attached yet, it removes the view at once. tmux removes the
// view itself when Claude's window closes, its only window; the window stays linked to it when the
// owner moves or swaps it, and killing the view unlinks it and leaves it to the owner's session
// (measured, tmux 3.8). If the sequence fails, the view is removed, the placeholder with it; a session
// it could not make (one of that name is there) is not its own and is left.
func (s *Supervisor) makeView(ctx context.Context, v View, f paneFacts) error {
	if !viewNames.MatchString(v.Name) {
		return errors.New("not a view name")
	}
	target := "=" + v.Name + ":"
	args := append([]string{"new-session", "-d", "-s", v.Name}, viewHolder...)
	args = append(args, ";",
		// A global destroy-unattached on (the owner's config) would remove the view at once; the
		// client-attached hook turns it on.
		"set-option", "-t", target, "destroy-unattached", "off", ";",
		// A global detach-on-destroy off in the owner's config would move the Phone's client into a
		// session of theirs, with their keys, when the view goes.
		"set-option", "-t", target, "detach-on-destroy", "on", ";",
		"set-option", "-t", target, tagView, "1", ";",
		"set-option", "-t", target, "status", "off", ";",
		"set-option", "-t", target, "prefix", "None", ";",
		"set-option", "-t", target, "prefix2", "None", ";",
		"set-option", "-t", target, "key-table", viewTable, ";",
		"set-hook", "-t", target, "client-attached", "set-option -t "+target+" destroy-unattached on", ";",
		"link-window", "-k", "-s", f.WindowID, "-t", target+"^") // ^: its one window, whatever its index
	if _, err := s.tmuxOn(ctx, v.Server, args...); err != nil {
		s.killTagged(ctx, v)
		return err
	}
	// The owner's hooks ran as tmux made the session (session-created, after-new-session): the view
	// must still be there with Claude's window as its only one. Any other window is the hook's, made
	// in the view alone, so it goes with the view (it is not moved to the owner's session, as a
	// window made in the view later is).
	out, err := s.tmuxOn(ctx, v.Server, "display-message", "-p", "-t", target, "#{session_name}\t#{session_windows}\t#{window_id}")
	if got := strings.TrimRight(out, "\r\n"); err != nil || got != v.Name+"\t1\t"+f.WindowID {
		s.killTagged(ctx, v)
		if err != nil && !strings.Contains(err.Error(), "can't find session") {
			return err
		}
		return refused(whyViewMade)
	}
	return nil
}

// holdView makes Open refuse t with whyViewMade, and the board show it, for viewHold.
func (s *Supervisor) holdView(t *track, server, pane string) {
	s.mu.Lock()
	t.viewHeld = s.o.Now().Add(viewHold)
	news := t.pane == pane && t.server == server && t.opening(whyViewMade)
	s.mu.Unlock()
	if news {
		s.notify()
	}
}

// inItsView reports whether f, a pane whose only session is a view, is in the view counted for t on
// that pane: the owner ended their session while it was open, and Claude runs on there. Called with
// s.mu held.
func (s *Supervisor) inItsView(t *track, server, pane string, f paneFacts) bool {
	if !f.View {
		return false
	}
	for _, u := range s.views {
		if u.v.Name == f.Session && u.t == t && u.pane == pane && u.srv == server {
			return true
		}
	}
	return false
}

// viewState reports whether a session named like the view v is there and whether it is a view (tagged
// as the Console's); err is set when tmux could not say. tmux 3.8 answers display-message for a
// session it cannot find with no session at all, so the name it gives back is compared.
func (s *Supervisor) viewState(ctx context.Context, v View) (exists, ours bool, err error) {
	out, err := s.tmuxOn(ctx, v.Server, "display-message", "-p", "-t", "="+v.Name+":", "#{session_name}\t#{"+tagView+"}")
	if err != nil {
		if msg := err.Error(); strings.Contains(msg, "can't find session") || strings.Contains(msg, "no such session") {
			return false, false, nil
		}
		return false, false, err
	}
	name, tag, _ := strings.Cut(strings.TrimRight(out, "\r\n"), "\t")
	if name != v.Name {
		return false, false, nil
	}
	return true, tag != "", nil
}

// killView removes the view v, if its server may be run and the session of that name is tagged as a
// view, after moving out the windows made in it since (rescueStrays): the tag is checked and the
// session killed in one tmux command, so a session of the owner's with the name is never killed. It
// runs even when ctx has ended, for at most hostTimeout. When the windows could not be listed or
// moved, it kills nothing and returns why.
func (s *Supervisor) killView(ctx context.Context, v View, home string) error {
	if !viewNames.MatchString(v.Name) || s.viewRefusal(v.Server) != "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	if _, err := s.rescueStrays(ctx, v, home, ""); err != nil {
		return err
	}
	s.killTagged(ctx, v)
	return nil
}

// killTagged is killView without moving any window out first: for a view that makeView could not
// finish, whose other windows the owner's hooks made in it as it was born.
func (s *Supervisor) killTagged(ctx context.Context, v View) {
	if !viewNames.MatchString(v.Name) || s.viewRefusal(v.Server) != "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	target := "=" + v.Name
	_, _ = s.tmuxOn(ctx, v.Server, "if-shell", "-F", "-t", target+":", "#{"+tagView+"}", "kill-session -t "+target)
}

// rescueStrays moves each window of the view v that no other session holds to the owner's session
// that holds Claude's window (the view's window another session holds), else to home, the id of the
// owner's session Claude's pane was in at open, while that session is there (ids are never used
// again on a server, so it is that session); -d, at its next free index, selecting nothing there.
// Such a window was made in the view after it was: tmux makes a window that a program in Claude's
// pane asks for (`tmux new-window`) in the session last used of those holding the pane, which is the
// view while the Phone types (measured, tmux 3.8), or the owner made or moved one there. Removing the
// view would destroy it; the Console never does. The window keep is never moved: a live view's check
// gives Claude's window, which the view alone holds if the owner unlinked it from their session. With
// keep "" (the view is being removed) Claude's window is moved as any other, which keeps Claude.
//
// left reports that such a window stays in the view because there is nowhere to put it: the owner
// ended their session (Claude's window stays too, if it is the view's alone then). err is set when the
// windows could not be listed or one could not be moved: the view must then not be killed, and its
// destroy-unattached is turned off so that its client leaving does not remove it either. Each window
// is moved on its own, so one that fails does not leave the rest. Only a tagged view is touched.
func (s *Supervisor) rescueStrays(ctx context.Context, v View, home, keep string) (left bool, err error) {
	defer func() {
		if err != nil {
			// The tag is checked in the same command: the list may not have been read.
			target := "=" + v.Name + ":"
			_, _ = s.tmuxOn(ctx, v.Server, "if-shell", "-F", "-t", target, "#{"+tagView+"}", "set-option -t "+target+" destroy-unattached off")
		}
	}()
	out, err := s.tmuxOn(ctx, v.Server, "list-windows", "-a", "-F", "#{session_id}\t#{session_name}\t#{"+tagView+"}\t#{window_id}")
	if err != nil {
		return false, err
	}
	var mine []string             // the view's windows
	held := map[string]bool{}     // windows another session holds
	owners := map[string]string{} // window → an untagged session holding it, by id
	untagged := map[string]bool{} // the sessions that are not views, by id
	tagged := false
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		if len(f) != 4 || !sessionID.MatchString(f[0]) {
			continue
		}
		sid, name, tag, win := f[0], f[1], f[2], f[3]
		if name == v.Name {
			mine, tagged = append(mine, win), tagged || tag != ""
			continue
		}
		held[win] = true
		if tag == "" {
			untagged[sid] = true
			if owners[win] == "" {
				owners[win] = sid
			}
		}
	}
	if !tagged {
		return false, nil
	}
	dest := ""
	var strays []string
	for _, w := range mine {
		switch {
		case !held[w] && w != keep:
			strays = append(strays, w)
		case dest == "":
			dest = owners[w]
		}
	}
	if len(strays) == 0 {
		return false, nil
	}
	if dest == "" && untagged[home] {
		dest = home
	}
	if dest == "" {
		return true, nil
	}
	for _, w := range strays {
		if _, e := s.tmuxOn(ctx, v.Server, "move-window", "-d", "-s", "="+v.Name+":"+w, "-t", dest+":"); e != nil && err == nil {
			err = e
		}
	}
	return false, err
}

// watchView checks u every ViewPoll (viewCheck) until it must close; then it closes u.left and, if u
// is still the view counted under its name, removes it.
func (s *Supervisor) watchView(ctx context.Context, u *viewUse, done chan struct{}) {
	defer close(done)
	if s.onWatchEnd != nil {
		defer s.onWatchEnd()
	}
	tick := time.NewTicker(s.o.ViewPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if end, why := s.viewCheck(ctx, u); end {
			s.endViews(ctx, why, func(x *viewUse) bool { return x == u })
			u.leave(why) // also when u was no longer counted
			return
		}
	}
}

// viewCheck reports whether u's view must close, and why. One tmux command reads what the view shows:
// Claude's pane alone in its window, alive and not at a shell. A view that is not there (its last
// client left; tmux removed it with Claude's window) is judged by Claude's pane. The session's
// status is not asked: /clear ends one session and starts the next in the same pane, and the view
// stays for it.
func (s *Supervisor) viewCheck(ctx context.Context, u *viewUse) (bool, ViewEnd) {
	switch s.serverRefusal(u.srv) {
	case whyLeft:
		return true, ClaudeLeft
	case whyForeignTmux:
		return false, ClaudeLeft // not ours to run any more; the board says so, and the view is swept later
	}
	read := func() ([]string, bool) {
		out, err := s.tmuxOn(ctx, u.v.Server, "display-message", "-p", "-t", "="+u.v.Name+":",
			"#{session_name}\t#{"+tagView+"}\t#{pane_id}\t#{window_panes}\t#{pane_dead}\t#{pane_current_command}\t#{session_windows}")
		f := strings.Split(strings.TrimRight(out, "\r\n"), "\t")
		return f, err == nil && len(f) == 7 && f[0] == u.v.Name && f[1] != ""
	}
	f, ok := read()
	if ok && f[6] != "1" {
		// A window was made in the view or moved into it: it goes to the owner's session, and the view
		// shows Claude's window again. With nowhere to put it, or a move that failed (tried again at the
		// next check), both stay, the view on Claude's window. Claude's window is never the one moved.
		if w, err := s.tmuxOn(ctx, u.srv, "display-message", "-p", "-t", u.pane, "#{window_id}"); err == nil {
			claude := strings.TrimSpace(w)
			if left, err := s.rescueStrays(ctx, u.v, u.home, claude); left || err != nil {
				_, _ = s.tmuxOn(ctx, u.v.Server, "select-window", "-t", "="+u.v.Name+":"+claude)
			}
		}
		f, ok = read()
	}
	if ok {
		pane, panes, dead, cmd := f[2], f[3], f[4], f[5]
		switch {
		case pane != u.pane || panes != "1":
			// Another pane is what the view shows (the owner split Claude's window or selected another
			// pane of it): unless Claude has left its own pane, it may open again.
			if c, ok := s.inspect(ctx, u.srv, u.pane); ok && c.left() {
				return true, ClaudeLeft
			}
			return true, NotClaudeOnly
		case dead == "1" || atShell(cmd):
			return true, ClaudeLeft
		}
		return false, ClaudeLeft
	}
	c, ok := s.inspect(ctx, u.srv, u.pane)
	return ok && c.left(), ClaudeLeft
}

// endViews closes, for why, every counted view that match picks: it is no longer counted, its users
// are told, and it is removed from tmux. Called with no lock held.
func (s *Supervisor) endViews(ctx context.Context, why ViewEnd, match func(u *viewUse) bool) {
	s.viewMu.Lock()
	defer s.viewMu.Unlock()
	var ended []*viewUse
	s.mu.Lock()
	for _, u := range s.views {
		if match(u) {
			s.dropView(u)
			ended = append(ended, u)
		}
	}
	s.mu.Unlock()
	for _, u := range ended {
		u.leave(why)
		_ = s.killView(ctx, u.v, u.home) // a view it could not remove is left for a sweep or an Open
	}
}

// claudeExited closes at once the views a SessionEnd says Claude has exited: its reason is an exit
// (prompt_input_exit, logout), it came from the view's pane on the view's server, and the session
// that ended is the view's row or the row /clear led that one to (its next). Any other end is left
// to the watchers, which see whether Claude is still in the pane: /clear and an in-session /resume go
// on in the pane, and a nested `claude -p` (run by Claude's Bash tool) has the same $TMUX_PANE and
// a session of its own. The hooks are async and a killed claude sends none, so the watchers stay the
// backstop.
func (s *Supervisor) claudeExited(ev HookEvent, server, pane string) {
	if ev.Event != "SessionEnd" || ev.Reason != "prompt_input_exit" && ev.Reason != "logout" ||
		pane == "" || !filepath.IsAbs(server) || strings.ContainsRune(server, 0) {
		return
	}
	server = filepath.Clean(server)
	s.endViews(context.Background(), ClaudeLeft, func(u *viewUse) bool { // s.mu is held
		if u.srv != server || u.pane != pane {
			return false
		}
		if ev.SessionID == u.row {
			return true
		}
		o := s.others[u.row]
		return o != nil && o.t.next != "" && o.t.next == ev.SessionID
	})
}

// ViewWent judges, for a view tmux removed under its users without the Console closing it (Claude's
// window closed, Claude's pane was joined to another window, or someone killed the view), whether
// Claude is still in its pane, and if so why it cannot open now (whyViewShut if it can). The page
// tries again in that case. Claude is taken to be there when tmux cannot be read: a new open judges
// again.
func (s *Supervisor) ViewWent(ctx context.Context, v View) (claudeHere bool, why string) {
	if v.open == nil {
		return false, ""
	}
	u := v.open.u
	if s.serverRefusal(u.srv) != "" {
		return false, ""
	}
	f, ok := s.inspect(ctx, u.srv, u.pane)
	switch {
	case !ok:
		return true, whyViewShut
	case f.left():
		return false, ""
	}
	if why := s.refusal(u.srv, f); why != "" {
		return true, why
	}
	return true, whyViewShut
}
