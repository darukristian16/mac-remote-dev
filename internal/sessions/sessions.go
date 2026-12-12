// Package sessions supervises the Claude sessions the Console starts (ADR 0006). Each one is the real
// `claude` CLI in a tmux session of its own, named cs-<first 8 of its id>, started with the owner's
// interactive login shell so Claude's tools get the owner's full environment (PATH, mise, node)
// rather than launchd's short one. A tmux session per Claude session, not a window in a shared one,
// lets the Phone, the Laptop and a terminal on the Host each look at a different Claude session, and
// lets every client of one see exactly that one; `tmux attach -t cs-…` reaches it from Termius.
//
// The Console passes Claude its session id (--session-id), so the id the page shows is the one Claude
// writes in its transcript and sends to hooks. The tmux session is tagged with that id and the Project,
// which is how a restarted Console finds the sessions it started. Quitting Claude ends its tmux
// session: the pane runs `exec claude`, so there is never a bare shell behind it (ADR 0003 amendment).
package sessions

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// Session is one Claude session the Console started.
type Session struct {
	// ID is Claude's session id (a UUID).
	ID string `json:"id"`
	// Project is the Project's canonical path, where the session was started.
	Project string `json:"project"`
	// Worktree is the name of the git worktree Claude created for it; empty for the Project's folder.
	Worktree string `json:"worktree,omitempty"`
	// Started is when the session started.
	Started time.Time `json:"started"`
	// Tmux is the tmux session to attach to; empty for a session the Console did not start or one that ended.
	Tmux string `json:"tmux,omitempty"`
	// Owned is set for a session the Console started: only those open a Terminal screen.
	Owned bool `json:"owned"`
	// Status, Mode (Claude's permission_mode) and Detail (what it is doing or last said) come from
	// the hooks; Changed is when Status or Detail last changed.
	Status  Status    `json:"status"`
	Mode    string    `json:"mode,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	Changed time.Time `json:"changed"`
	// Ask is the permission prompt the owner can answer from the board: the oldest one waiting.
	Ask *Ask `json:"ask,omitempty"`
	// Openable and Why say whether a session the Console did not start can open as a Terminal screen,
	// and if not, why.
	Openable bool   `json:"openable,omitempty"`
	Why      string `json:"why,omitempty"`
	// Next is the id of the row /clear started in this session's pane, for one the Console did not
	// start: the newest of the chain, so one step follows it.
	Next string `json:"next,omitempty"`
}

// Tmux session options that tag a Console session.
const (
	tagID       = "@console-session"
	tagProject  = "@console-project"
	tagWorktree = "@console-worktree"
)

// Prefix starts the name of every tmux session the Console starts for Claude.
const Prefix = "cs-"

// hostTimeout bounds one start or end on the Host.
const hostTimeout = 15 * time.Second

// Env is added to every Claude session the Console starts: no usage metrics, error reports, feedback
// or surveys go to Anthropic (data-usage docs). Not CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC, which
// also turns off feature flags.
var Env = []string{
	"DISABLE_TELEMETRY=1",
	"DISABLE_ERROR_REPORTING=1",
	"DISABLE_FEEDBACK_COMMAND=1",
	"CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY=1",
}

// Options configures a Supervisor.
type Options struct {
	Programs hostprog.Programs
	// Shell is the owner's login shell, run with -i -l. Default: $SHELL, else /bin/zsh.
	Shell string
	// Poll is how often the tmux sessions are read. Default 1s.
	Poll time.Duration
	// ViewPoll is how often each open view of a session started elsewhere is checked: one tmux command
	// that reads its active pane. Default ViewPoll (200ms).
	ViewPoll time.Duration
	// StartCheck is how long a new session must stay up for Start to report success; one that ends
	// sooner failed to start, and its last lines are the reason. Default 1.5s.
	StartCheck time.Duration
	// EndWait is how long End waits for Claude to exit before closing its tmux session. Default 3s.
	EndWait time.Duration
	// OnChange is called (without locks held) after the list changed.
	OnChange func()
	// OnEvent is called (without locks held) when a hook says a session needs the owner, is done or
	// has failed. It must not block: a hook is waiting.
	OnEvent func(Event)
	// ProjectOf maps the folder a session runs in to its Project (for sessions the Console did not
	// start). Default: the folder itself.
	ProjectOf func(cwd string) string
	// Now is the clock. Default time.Now.
	Now func() time.Time
	// Quiet is how long after its last hook event a working session's transcript is read for an
	// interrupt. Default 3s.
	Quiet time.Duration
	// IdleDone is how long a working session with no tool running may be silent (no event, transcript
	// untouched) before it counts as Done. Default 60s.
	IdleDone time.Duration
	// StaleEnded is how long a session the Console did not start may be silent before it counts as
	// Ended (a killed claude sends no SessionEnd). Default 2h.
	StaleEnded time.Duration
	// Board is the file the board is kept in, so it outlives the Console. Empty: kept in memory only.
	Board string
	// Boot is when the Host last started; sessions last heard of before it are Ended. Default: macOS
	// kern.boottime.
	Boot func() time.Time
	// Uploads is the folder files sent from the page land in, one folder per session (UploadDir);
	// each session starts with --add-dir on its own, so Claude reads them without asking. Empty: none.
	Uploads string
	// AskWait is how long a permission prompt is held for the owner's answer. Default 590s, a little
	// less than the hook waits.
	AskWait time.Duration
	// Home is the owner's home folder, written "~" in a prompt's folder. Default os.UserHomeDir.
	Home string
}

// Supervisor starts, ends and watches Claude sessions.
type Supervisor struct {
	o        Options
	mu       sync.Mutex
	sessions map[string]*Session // by id
	starting map[string]bool     // ids whose Start has not returned: Start alone judges them
	changed  bool
	panes    map[string]string   // a running session's tmux pane id, by session id
	tracks   map[string]*track   // what the hooks said about a running session, by session id
	others   map[string]*other   // sessions the Console did not start, and ended ones, by id
	socket   string              // the tmux server's socket path, as tmux reports it
	saveMu   sync.Mutex          // one board file write at a time
	off      bool                // Shutdown has begun: no new sessions
	url      string              // the Console's address on the tailnet (SetURL)
	views    map[string]*viewUse // views open on sessions the Console did not start, by viewKey
	viewMu   sync.Mutex          // one view made or removed at a time

	onWatchEnd func() // tests: called as a view's watcher stops
}

// New returns a Supervisor. Call Run to watch the sessions.
func New(o Options) *Supervisor {
	if o.Shell == "" {
		o.Shell = os.Getenv("SHELL")
	}
	if o.Shell == "" {
		o.Shell = "/bin/zsh"
	}
	if o.Poll <= 0 {
		o.Poll = time.Second
	}
	if o.ViewPoll <= 0 {
		o.ViewPoll = ViewPoll
	}
	if o.StartCheck <= 0 {
		o.StartCheck = 1500 * time.Millisecond
	}
	if o.EndWait <= 0 {
		o.EndWait = 3 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Quiet <= 0 {
		o.Quiet = 3 * time.Second
	}
	if o.IdleDone <= 0 {
		o.IdleDone = 60 * time.Second
	}
	if o.StaleEnded <= 0 {
		o.StaleEnded = 2 * time.Hour
	}
	if o.Boot == nil {
		o.Boot = bootTime
	}
	if o.AskWait <= 0 {
		o.AskWait = 590 * time.Second
	}
	if o.Home == "" {
		o.Home, _ = os.UserHomeDir() // without one, folders are shown in full
	}
	s := &Supervisor{o: o, sessions: map[string]*Session{}, starting: map[string]bool{},
		panes: map[string]string{}, tracks: map[string]*track{}, others: map[string]*other{},
		views: map[string]*viewUse{}}
	s.load()
	return s
}

// List returns every session on the board, oldest first: the running ones the Console started, the
// others the hooks reported, and the ended ones.
func (s *Supervisor) List() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Session, 0, len(s.sessions)+len(s.others))
	for _, x := range s.sessions {
		out = append(out, withTrack(*x, s.tracks[x.ID], true))
	}
	for _, o := range s.others {
		out = append(out, withTrack(o.s, o.t, o.owned))
	}
	slices.SortFunc(out, func(a, b Session) int {
		if c := a.Started.Compare(b.Started); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Get returns one running session the Console started.
func (s *Supervisor) Get(id string) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, ok := s.sessions[id]
	if !ok {
		return Session{}, false
	}
	return withTrack(*x, s.tracks[id], true), true
}

// Run reads the tmux sessions until ctx ends: it adopts the ones an earlier Console started and drops
// the ones that ended. Views an earlier Console left are removed first.
func (s *Supervisor) Run(ctx context.Context) {
	s.SweepViews(ctx)
	t := time.NewTicker(s.o.Poll)
	defer t.Stop()
	for n := 0; ; n++ {
		s.Sync(ctx)
		s.check(ctx, n%10 == 0)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sync reads the tmux sessions once.
func (s *Supervisor) Sync(ctx context.Context) {
	found, ok := s.read(ctx)
	if !ok {
		return // tmux could not run: keep what we know
	}
	var dead []string
	s.mu.Lock()
	live := map[string]bool{}
	for _, f := range found {
		if s.starting[f.s.ID] {
			live[f.s.ID] = true
			continue
		}
		if f.dead {
			dead = append(dead, f.s.Tmux)
			continue
		}
		live[f.s.ID] = true
		if f.pane != "" {
			s.panes[f.s.ID] = f.pane
		}
		if f.sock != "" {
			s.socket = f.sock
		}
		if _, ok := s.sessions[f.s.ID]; !ok {
			x := f.s
			s.sessions[x.ID] = &x
			if o := s.others[x.ID]; o != nil {
				releaseAll(o.t) // the row it waits on goes away
				delete(s.others, x.ID)
			}
			s.changed = true
		}
	}
	for id, x := range s.sessions {
		if !live[id] && !s.starting[id] {
			delete(s.sessions, id)
			s.endOwned(*x)
			s.changed = true
		}
	}
	changed := s.takeChanged()
	s.mu.Unlock()
	for _, name := range dead {
		_, _ = s.tmux(ctx, "kill-session", "-t", "="+name)
	}
	if changed {
		s.notify()
	}
}

// Size is a terminal's size in character cells.
type Size struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// DefaultSize is where a session starts when the page sent no usable size.
var DefaultSize = Size{Cols: 120, Rows: 40}

// OrDefault is z if it is a size a terminal can have (what tmux and a phone or laptop screen
// reach), else DefaultSize: a size from a page is never a reason not to start.
func (z Size) OrDefault() Size {
	if z.Cols < 20 || z.Cols > 500 || z.Rows < 5 || z.Rows > 200 {
		return DefaultSize
	}
	return z
}

// Start starts a Claude session in the Project folder dir, in a new git worktree if worktree is set.
// It returns once the session has stayed up for StartCheck, or the reason it ended sooner.
func (s *Supervisor) Start(ctx context.Context, project string, worktree bool, size Size) (Session, error) {
	id, err := newID()
	if err != nil {
		return Session{}, err
	}
	x := Session{ID: id, Project: project}
	args := "--session-id " + id
	if worktree {
		x.Worktree = "console-" + id[:8]
		args += " --worktree " + x.Worktree
	}
	return s.start(ctx, x, project, args, size)
}

// ErrRunning is returned by Resume for a session that is running, here or elsewhere: two claude
// processes must never write one transcript.
var ErrRunning = errors.New("This session is running. Open it from the Sessions tab.")

// Resume starts `claude --resume id` in a new tmux session in dir (where the session ran, a worktree
// of project or project itself; project when dir is gone), keeping the session's id. Its Ended row
// on the board is replaced by the running one.
func (s *Supervisor) Resume(ctx context.Context, project, id, dir, worktree string, size Size) (Session, error) {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		dir, worktree = project, ""
	}
	if s.Running(id) {
		return Session{}, ErrRunning
	}
	x := Session{ID: id, Project: project, Worktree: worktree}
	return s.start(ctx, x, dir, "--resume "+id, size)
}

// Running reports whether the Claude session id runs anywhere: a session on the board that has not
// ended, one starting, or the current id of a running one (after /clear Claude goes on in the same
// process under a new id, which its hooks report).
func (s *Supervisor) Running(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[id]; ok || s.starting[id] {
		return true
	}
	if o := s.others[id]; o != nil && o.t.status != Ended {
		return true
	}
	for sid, t := range s.tracks {
		if _, ok := s.sessions[sid]; ok && t.hookID == id {
			return true
		}
	}
	for _, o := range s.others {
		if o.t.status != Ended && o.t.hookID == id {
			return true
		}
	}
	return false
}

// UploadDir is the folder a session's uploads land in, or "" when uploads are not set up.
func (s *Supervisor) UploadDir(id string) string {
	if s.o.Uploads == "" || len(id) < 8 {
		return ""
	}
	return filepath.Join(s.o.Uploads, id[:8])
}

// start runs claude with args in a new tmux session for x in dir, size cells big (the size of the
// terminal that will show it, so Claude draws its first screen once). It returns once the session has
// stayed up for StartCheck, or the reason it ended sooner.
func (s *Supervisor) start(ctx context.Context, x Session, dir, args string, size Size) (Session, error) {
	size = size.OrDefault()
	// Once begun, a start is finished even if the request goes away; otherwise tmux may hold a session
	// the Console does not know about.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	id := x.ID
	x.Started, x.Tmux = time.Now().UTC().Truncate(time.Second), Prefix+id[:8]
	s.mu.Lock()
	if s.off {
		s.mu.Unlock()
		return Session{}, ErrOff
	}
	if s.starting[id] {
		s.mu.Unlock()
		return Session{}, ErrRunning
	}
	s.starting[id] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.starting, id)
		s.mu.Unlock()
	}()
	if up := s.UploadDir(id); up != "" {
		if err := os.MkdirAll(up, 0o700); err != nil {
			return Session{}, fmt.Errorf("the uploads folder: %w", err)
		}
		// Last: --add-dir takes every value after it.
		args += " --add-dir " + shellQuote(up)
	}
	if s.exists(ctx, x.Tmux) {
		// A tmux session of that name is still there (Sync closes one whose Claude ended within a poll).
		return Session{}, ErrRunning
	}
	// The session starts on a placeholder so it can be set to stay after its process exits before the
	// real process runs: an immediate exit then still leaves its output to read.
	if _, err := s.tmux(ctx, "new-session", "-d", "-s", x.Tmux, "-c", dir, "-x", strconv.Itoa(size.Cols), "-y", strconv.Itoa(size.Rows), "sleep 3600"); err != nil {
		return Session{}, err
	}
	claude := "exec env " + strings.Join(Env, " ") + " " + shellQuote(s.o.Programs[hostprog.Claude]) + " " + args
	project := x.Project
	for _, args := range [][]string{
		{"set-option", "-t", x.Tmux, tagID, id},
		{"set-option", "-t", x.Tmux, tagProject, project},
		{"set-option", "-t", x.Tmux, tagWorktree, x.Worktree},
		{"set-option", "-t", x.Tmux, "status", "off"},
		// Claude asks for focus events (it says so in its status line); a server option in tmux.
		{"set-option", "-s", "focus-events", "on"},
		{"set-option", "-w", "-t", x.Tmux + ":", "remain-on-exit", "on"},
		{"respawn-pane", "-k", "-t", x.Tmux + ":", "-c", dir, s.o.Shell, "-i", "-l", "-c", claude},
	} {
		if _, err := s.tmux(ctx, args...); err != nil {
			_, _ = s.tmux(ctx, "kill-session", "-t", "="+x.Tmux)
			return Session{}, err
		}
	}
	// The pane and the tmux server's socket, so a hook event that comes at once (Claude changes its id
	// on /clear) is matched to this session without waiting for the next poll; the poll skips a
	// session while it starts. Not learned here: the poll learns them.
	var pane, sock string
	if out, err := s.tmux(ctx, "display-message", "-p", "-t", x.Tmux+":", "#{pane_id}\t#{socket_path}"); err == nil {
		pane, sock, _ = strings.Cut(strings.TrimSpace(out), "\t")
	}
	s.mu.Lock()
	s.sessions[id] = &x
	if pane != "" {
		s.panes[id] = pane
	}
	if sock != "" {
		s.socket = sock
	}
	ended := s.others[id] // a resumed session's Ended row, back if the resume fails
	if ended != nil {
		releaseAll(ended.t) // the row it waits on goes away
	}
	delete(s.others, id)
	s.changed = true
	changed := s.takeChanged()
	s.mu.Unlock()
	if changed {
		s.notify()
	}

	select {
	case <-time.After(s.o.StartCheck):
	case <-ctx.Done():
		return x, nil
	}
	if dead, code := s.paneDead(ctx, x.Tmux); dead {
		screen := s.capture(ctx, x.Tmux)
		_, _ = s.tmux(ctx, "kill-session", "-t", "="+x.Tmux)
		s.drop(id, true)
		if ended != nil {
			s.mu.Lock()
			if _, back := s.sessions[id]; !back {
				s.others[id] = ended
			}
			s.mu.Unlock()
			s.notify()
		}
		return Session{}, errors.New(exitReason(screen, code))
	}
	return x, nil
}

// End asks Claude to exit, then closes its tmux session if it is still there after EndWait.
// Ending a session that is already gone is not an error.
func (s *Supervisor) End(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	x, ok := s.Get(id)
	if !ok {
		return nil
	}
	// Escape interrupts whatever Claude is doing; /exit then quits it, which saves the session.
	_, _ = s.tmux(ctx, "send-keys", "-t", x.Tmux+":", "Escape")
	_, _ = s.tmux(ctx, "send-keys", "-t", x.Tmux+":", "-l", "/exit")
	_, _ = s.tmux(ctx, "send-keys", "-t", x.Tmux+":", "Enter")
	deadline := time.Now().Add(s.o.EndWait)
	for time.Now().Before(deadline) {
		if dead, _ := s.paneDead(ctx, x.Tmux); dead || !s.exists(ctx, x.Tmux) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if s.exists(ctx, x.Tmux) {
		if _, err := s.tmux(ctx, "kill-session", "-t", "="+x.Tmux); err != nil && s.exists(ctx, x.Tmux) {
			return err
		}
	}
	s.drop(id, false)
	return nil
}

// ---- internals ----------------------------------------------------------------------------------

func (s *Supervisor) notify() {
	s.save()
	if s.o.OnChange != nil {
		s.o.OnChange()
	}
}

func (s *Supervisor) takeChanged() bool {
	c := s.changed
	s.changed = false
	return c
}

// drop removes a session that ended; failed is set for one that never started, which is not kept.
func (s *Supervisor) drop(id string, failed bool) {
	s.mu.Lock()
	x, ok := s.sessions[id]
	delete(s.sessions, id)
	if ok {
		if failed {
			if t := s.tracks[id]; t != nil {
				releaseAll(t)
			}
			delete(s.tracks, id)
			delete(s.panes, id)
		} else {
			s.endOwned(*x)
		}
	}
	s.mu.Unlock()
	if ok {
		s.notify()
	}
}

type found struct {
	s    Session
	dead bool
	pane string
	sock string
}

// read lists the tmux sessions the Console started. No tmux server is no sessions.
func (s *Supervisor) read(ctx context.Context) ([]found, bool) {
	res, err := s.o.Programs.Run(ctx, "", hostprog.Tmux, "-u", "list-sessions", "-F",
		"#{session_name}\t#{"+tagID+"}\t#{"+tagProject+"}\t#{"+tagWorktree+"}\t#{session_created}\t#{pane_dead}\t#{pane_id}\t#{socket_path}")
	if err != nil {
		return nil, false
	}
	if res.ExitCode != 0 {
		// "no server running" or "no sessions": nothing is running. Anything else: keep what we know.
		msg := string(res.Stderr)
		return nil, strings.Contains(msg, "no server running") || strings.Contains(msg, "no sessions") ||
			strings.Contains(msg, "error connecting")
	}
	var out []found
	for _, line := range strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 8 {
			// Not the format asked for (a tmux without a UTF-8 locale prints tabs as "_"): reading it
			// as "no sessions" would drop every running one, so keep what we know.
			return nil, false
		}
		if !strings.HasPrefix(f[0], Prefix) || f[1] == "" {
			continue
		}
		created, _ := strconv.ParseInt(f[4], 10, 64)
		out = append(out, found{
			s:    Session{ID: f[1], Project: f[2], Worktree: f[3], Started: time.Unix(created, 0).UTC(), Tmux: f[0]},
			dead: f[5] == "1",
			pane: f[6],
			sock: f[7],
		})
	}
	return out, true
}

func (s *Supervisor) exists(ctx context.Context, name string) bool {
	_, err := s.tmux(ctx, "has-session", "-t", "="+name)
	return err == nil
}

func (s *Supervisor) paneDead(ctx context.Context, name string) (bool, int) {
	out, err := s.tmux(ctx, "display-message", "-p", "-t", name+":", "#{pane_dead}\t#{pane_dead_status}")
	if err != nil {
		return false, 0
	}
	f := strings.Split(strings.TrimSpace(out), "\t")
	if len(f) != 2 {
		return false, 0
	}
	code, _ := strconv.Atoi(f[1])
	return f[0] == "1", code
}

// HistoryMax caps the history History gives: past it, only the newest part is kept.
const HistoryMax = 1 << 20

// Scrollback is a Console session's pane history as text, and the pane's width in columns.
type Scrollback struct {
	Text string `json:"text"`
	Cols int    `json:"cols"`
}

// History is a Console session's whole pane history and screen as plain text: wrapped lines joined
// (so the page can wrap them at its own width), no colours, no trailing spaces or blank lines, at
// most HistoryMax bytes; with the pane's width, so the page can make a full row fit as it did in
// the terminal. false if the Console runs no such session.
func (s *Supervisor) History(ctx context.Context, id string) (Scrollback, bool, error) {
	x, ok := s.Get(id)
	if !ok {
		return Scrollback{}, false, nil
	}
	w, err := s.tmux(ctx, "display-message", "-p", "-t", x.Tmux+":", "#{pane_width}")
	if err != nil {
		return Scrollback{}, true, err
	}
	cols, _ := strconv.Atoi(strings.TrimSpace(w))
	out, err := s.tmux(ctx, "capture-pane", "-p", "-J", "-S", "-", "-E", "-", "-t", x.Tmux+":")
	if err != nil {
		return Scrollback{}, true, err
	}
	ls := strings.Split(clean(out), "\n")
	for i, l := range ls {
		ls[i] = strings.TrimRight(l, " \t")
	}
	text := strings.TrimRight(strings.Join(ls, "\n"), "\n")
	if len(text) > HistoryMax {
		text = text[len(text)-HistoryMax:]
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:] // from a whole line, which also starts it on a whole character
		}
	}
	return Scrollback{Text: text, Cols: cols}, true, nil
}

// capture returns the session's screen and recent history, without colours.
func (s *Supervisor) capture(ctx context.Context, name string) string {
	out, err := s.tmux(ctx, "capture-pane", "-p", "-J", "-S", "-200", "-t", name+":")
	if err != nil {
		return ""
	}
	return clean(out)
}

func (s *Supervisor) tmux(ctx context.Context, args ...string) (string, error) {
	// -u: tmux treats the client as UTF-8 even without a locale (launchd sets none).
	res, err := s.o.Programs.Run(ctx, "", hostprog.Tmux, append([]string{"-u"}, args...)...)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(string(res.Stderr))
		if msg == "" {
			msg = fmt.Sprintf("exit status %d", res.ExitCode)
		}
		return "", fmt.Errorf("tmux %s: %s", args[0], msg)
	}
	return string(res.Stdout), nil
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\x1b[()][0-9A-Za-z]`)

func clean(s string) string {
	s = ansi.ReplaceAllString(s, "")
	return strings.ReplaceAll(s, "\r", "")
}

// exitReason is the last few lines Claude printed, or its exit status if it printed nothing.
func exitReason(screen string, code int) string {
	var ls []string
	for _, l := range strings.Split(screen, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "Pane is dead") {
			continue
		}
		ls = append(ls, l)
	}
	if len(ls) > 3 {
		ls = ls[len(ls)-3:]
	}
	if len(ls) == 0 {
		return fmt.Sprintf("Claude exited (%d) without saying why.", code)
	}
	return "Claude exited: " + strings.Join(ls, "\n")
}

// newID returns a random UUID (version 4), the form Claude's --session-id takes.
func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
