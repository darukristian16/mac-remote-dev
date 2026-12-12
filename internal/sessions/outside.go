package sessions

// Outside sessions: Claude sessions started in tmux elsewhere than by the Console. The board checks
// that the pane still holds Claude and that its tmux server is the owner's, and says whether the
// session can open as a Terminal screen.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Why texts the board shows for an outside session that cannot open.
const (
	whyNoTmux       = "Started outside tmux. Start it with the cc alias to open it here."
	whyForeignTmux  = "This tmux server is not the owner's"
	whyLeft         = "Claude is no longer in this pane"
	whyConsole      = "This is a Console session: open it from its own row"
	whyShared       = "Claude shares its window with other panes"
	whyConsoleView  = "This is a Console view"
	consoleViewName = "cv-"
)

// checkSocket is nil only if path is an absolute, clean, unlinked socket owned by uid that nobody else
// can write to: never world-writable, and group-writable only inside a folder private to uid, where the
// group cannot reach it. tmux makes its default and -L sockets that way (measured, tmux 3.8).
func checkSocket(path string, uid int) error {
	if !filepath.IsAbs(path) {
		return errors.New("socket path is not absolute")
	}
	if path != filepath.Clean(path) {
		return errors.New("socket path is not clean")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("not a socket")
	}
	if !ownedBy(fi, uid) {
		return errors.New("socket is not owned by the owner")
	}
	if fi.Mode().Perm()&0o002 != 0 {
		return errors.New("socket is writable by others")
	}
	if fi.Mode().Perm()&0o020 != 0 {
		dir, err := os.Lstat(filepath.Dir(path))
		if err != nil {
			return err
		}
		if !dir.IsDir() || !ownedBy(dir, uid) || dir.Mode().Perm()&0o077 != 0 {
			return errors.New("socket is group-writable outside a private folder")
		}
	}
	return nil
}

// ownedBy reports whether fi's file belongs to uid.
func ownedBy(fi os.FileInfo, uid int) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// paneFacts is what tmux says about one pane.
type paneFacts struct {
	Exists   bool
	Command  string
	Panes    int
	Active   bool
	Session  string
	SessID   string // Session's id ($N): never used again on its server
	WindowID string
	Dead     bool // its process exited and the pane stays (remain-on-exit); Command is still that process's
	View     bool // Session is a Console view (tagged), the only session the pane is in
}

// left reports whether Claude has left the pane: it is gone, dead or back at a shell.
func (f paneFacts) left() bool { return !f.Exists || f.Dead || atShell(f.Command) }

// tmuxOn runs tmux on server: the Console's own (or "") by default, any other with -S.
func (s *Supervisor) tmuxOn(ctx context.Context, server string, args ...string) (string, error) {
	if server != "" && !s.isOwnServer(server) {
		args = append([]string{"-S", server}, args...)
	}
	return s.tmux(ctx, args...)
}

// isOwnServer reports whether server is the Console's own tmux server. It takes s.mu.
func (s *Supervisor) isOwnServer(server string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isOwnServerLocked(server)
}

// isOwnServerLocked is isOwnServer for a caller that holds s.mu.
func (s *Supervisor) isOwnServerLocked(server string) bool {
	return s.socket != "" && filepath.Clean(server) == filepath.Clean(s.socket)
}

// inspect reads pane on server. ok is false when tmux cannot be read: keep what we know.
func (s *Supervisor) inspect(ctx context.Context, server, pane string) (paneFacts, bool) {
	out, err := s.tmuxOn(ctx, server, "display-message", "-p", "-t", pane,
		"#{pane_id}\t#{pane_current_command}\t#{window_panes}\t#{pane_active}\t#{session_name}\t#{window_id}\t#{pane_dead}\t#{"+tagView+"}\t#{session_id}")
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "can't find pane") || strings.Contains(msg, "no server running") {
			return paneFacts{}, true
		}
		return paneFacts{}, false
	}
	f := strings.Split(strings.TrimRight(out, "\r\n"), "\t")
	if len(f) != 9 {
		return paneFacts{}, false
	}
	if f[0] != pane {
		return paneFacts{}, true // tmux answered for another pane: this one does not exist
	}
	n, _ := strconv.Atoi(f[2])
	facts := paneFacts{Exists: true, Command: f[1], Panes: n, Active: f[3] == "1", Session: f[4], WindowID: f[5],
		Dead: f[6] == "1", View: f[7] != "", SessID: f[8]}
	if facts.View {
		// A view's window is linked to the owner's session too, and tmux may name either: it is a
		// view's pane only if no other session has it (the owner killed their session while the view
		// was open). A view is known by its tag, not its name: the owner may name a session cv-… too.
		if out, err := s.tmuxOn(ctx, server, "list-panes", "-a", "-F", "#{pane_id}\t#{session_name}\t#{"+tagView+"}\t#{session_id}"); err == nil {
			for _, l := range strings.Split(out, "\n") {
				g := strings.Split(strings.TrimRight(l, "\r"), "\t")
				if len(g) == 4 && g[0] == pane && g[2] == "" {
					facts.Session, facts.SessID, facts.View = g[1], g[3], false
					break
				}
			}
		}
	}
	return facts, true
}

// atShell reports whether cmd is a shell, which is what a pane shows once Claude has left. A pane
// running Claude reports its version, so "not claude" proves nothing.
func atShell(cmd string) bool {
	switch strings.TrimPrefix(cmd, "-") {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "tcsh":
		return true
	}
	return false
}

// refusal is "" when the pane may be opened, else why not.
func (s *Supervisor) refusal(server string, f paneFacts) string {
	if why := s.serverRefusal(server); why != "" {
		return why
	}
	switch {
	case f.left():
		return whyLeft
	case strings.HasPrefix(f.Session, Prefix):
		return whyConsole
	case f.Panes > 1:
		return whyShared // tmux would draw the other panes on the Phone beside Claude's
	case f.View:
		return whyConsoleView
	}
	return ""
}
