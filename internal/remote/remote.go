// Package remote supervises each Project's Remote Control: one `claude remote-control` process per
// Project folder, run inside its own window of the Console's tmux session with the owner's
// interactive login shell, so the Claude sessions it spawns get the owner's full environment (PATH,
// mise, node) rather than launchd's short one, and the owner can attach to look.
//
// The window is kept after its process ends (remain-on-exit), so the exit status and the last lines
// the process printed can be read back as the reason it failed. A window is tagged with the Project's
// path in the tmux option @console-rc, which is how a restarted Console finds the servers it started.
package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// State is where a Project's Remote Control is.
type State string

const (
	Stopped  State = "stopped"
	Starting State = "starting"
	Running  State = "running"
	Failed   State = "failed"
)

// Spawn modes: where Remote Control starts new Claude sessions.
const (
	SameDir  = "same-dir"
	Worktree = "worktree"
)

// Status is what the page shows for one Project.
type Status struct {
	State State `json:"state"`
	// Reason says why it failed, taken from the process's output where it said something.
	Reason string `json:"reason,omitempty"`
	// URL opens the Project's sessions in the Claude app or claude.ai/code. Set while running.
	URL string `json:"url,omitempty"`
}

// Session is the tmux session that holds the Console's windows. It is the Console's own, never the
// owner's default session.
const Session = "console"

// tag is the tmux window option that marks a window as a Project's Remote Control.
const tag = "@console-rc"

// hostTimeout bounds one start or stop on the Host.
const hostTimeout = 15 * time.Second

// DefaultURL is opened when Remote Control printed no link of its own.
const DefaultURL = "https://claude.ai/code"

// Options configures a Supervisor.
type Options struct {
	Programs hostprog.Programs
	// Shell is the owner's login shell, run with -i -l. Default: $SHELL, else /bin/zsh.
	Shell string
	// Home is where the tmux session starts.
	Home string
	// Poll is how often windows are checked. Default 1s.
	Poll time.Duration
	// ReadyAfter is how long a process must stay up, without waiting on a question, to count as
	// running when it has not printed its link. Default 5s.
	ReadyAfter time.Duration
	// OnChange is called (without locks held) after any Project's status changed.
	OnChange func()
}

type proc struct {
	window  string // tmux window id, e.g. @7
	status  Status
	started time.Time
	linked  bool // it printed its link, so it is past every question it could ask
}

// Supervisor starts, stops and watches Remote Control servers.
type Supervisor struct {
	o       Options
	mu      sync.Mutex
	procs   map[string]*proc // by Project path
	adopted bool             // the windows an earlier Console left have been taken over
	changed bool             // a status changed since OnChange was last called
}

// New returns a Supervisor. Call Run to watch the windows.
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
	if o.ReadyAfter <= 0 {
		o.ReadyAfter = 5 * time.Second
	}
	return &Supervisor{o: o, procs: map[string]*proc{}}
}

// Status returns a Project's Remote Control status; Stopped if the Console knows nothing of it.
func (s *Supervisor) Status(path string) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.procs[path]; ok {
		return p.status
	}
	return Status{State: Stopped}
}

// Count returns how many Remote Control servers are starting or running.
func (s *Supervisor) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, p := range s.procs {
		if p.status.State == Running || p.status.State == Starting {
			n++
		}
	}
	return n
}

// Run watches the windows until ctx ends. It first adopts the windows a previous Console left.
func (s *Supervisor) Run(ctx context.Context) {
	t := time.NewTicker(s.o.Poll)
	defer t.Stop()
	for {
		s.mu.Lock()
		s.syncLocked(ctx)
		changed := s.takeChanged()
		s.mu.Unlock()
		if changed {
			s.notify()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Start runs Remote Control for the Project folder dir in the given spawn mode. Starting one that is
// already starting or running does nothing.
func (s *Supervisor) Start(ctx context.Context, dir, mode string) error {
	if mode != SameDir && mode != Worktree {
		return fmt.Errorf("unknown spawn mode %q", mode)
	}
	// Once begun, a start is finished even if the request that asked for it goes away; otherwise
	// tmux may have started a server the Console does not know about.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	s.mu.Lock()
	err := s.startLocked(ctx, dir, mode)
	changed := s.takeChanged()
	s.mu.Unlock()
	if changed {
		s.notify()
	}
	return err
}

// Stop ends a Project's Remote Control and closes its window. Stopping one that is not running
// clears a failure.
func (s *Supervisor) Stop(ctx context.Context, dir string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	s.mu.Lock()
	err := s.stopLocked(ctx, dir)
	changed := s.takeChanged()
	s.mu.Unlock()
	if changed {
		s.notify()
	}
	return err
}

// ---- internals ----------------------------------------------------------------------------------

func (s *Supervisor) notify() {
	if s.o.OnChange != nil {
		s.o.OnChange()
	}
}

func (s *Supervisor) takeChanged() bool {
	c := s.changed
	s.changed = false
	return c
}

func (s *Supervisor) set(dir string, p *proc, st Status) {
	if p.status != st {
		p.status = st
		s.changed = true
	}
	s.procs[dir] = p
}

func (s *Supervisor) startLocked(ctx context.Context, dir, mode string) error {
	if !s.adopted {
		s.syncLocked(ctx)
	}
	if p, ok := s.procs[dir]; ok && (p.status.State == Running || p.status.State == Starting) {
		return nil
	}
	if err := s.ensureSession(ctx); err != nil {
		return err
	}
	// The window starts on a placeholder so it can be set to stay after its process exits before
	// the real process runs: an immediate exit then still leaves its output to read.
	out, err := s.tmux(ctx, "new-window", "-d", "-P", "-F", "#{window_id}", "-t", "="+Session+":",
		"-n", windowName(dir), "-c", dir, "sleep 3600")
	if err != nil {
		return err
	}
	win := strings.TrimSpace(out)
	if win == "" {
		return errors.New("tmux did not say which window it opened")
	}
	cmd := "exec " + shellQuote(s.o.Programs[hostprog.Claude]) + " remote-control --spawn " + mode
	for _, args := range [][]string{
		{"set-option", "-w", "-t", win, "remain-on-exit", "on"},
		{"set-option", "-w", "-t", win, tag, dir},
		{"respawn-pane", "-k", "-t", win, "-c", dir, s.o.Shell, "-i", "-l", "-c", cmd},
	} {
		if _, err := s.tmux(ctx, args...); err != nil {
			_, _ = s.tmux(ctx, "kill-window", "-t", win)
			return err
		}
	}
	s.set(dir, &proc{window: win, started: time.Now()}, Status{State: Starting})
	return nil
}

func (s *Supervisor) stopLocked(ctx context.Context, dir string) error {
	if !s.adopted {
		s.syncLocked(ctx)
	}
	p, ok := s.procs[dir]
	if !ok {
		return nil
	}
	if p.window != "" {
		if _, err := s.tmux(ctx, "kill-window", "-t", p.window); err != nil && s.windowExists(ctx, p.window) {
			return err
		}
	}
	delete(s.procs, dir)
	s.changed = true
	return nil
}

func (s *Supervisor) ensureSession(ctx context.Context) error {
	if _, err := s.tmux(ctx, "has-session", "-t", "="+Session); err == nil {
		return nil
	}
	_, err := s.tmux(ctx, "new-session", "-d", "-s", Session, "-c", s.o.Home)
	return err
}

type window struct {
	id, dir  string
	dead     bool
	exitCode int
}

// windows lists the Console session's windows. A missing session (or tmux server) is no windows.
func (s *Supervisor) windows(ctx context.Context) ([]window, bool) {
	res, err := s.o.Programs.Run(ctx, "", hostprog.Tmux, "-u", "list-windows", "-t", "="+Session, "-F",
		"#{window_id}\t#{"+tag+"}\t#{pane_dead}\t#{pane_dead_status}")
	if err != nil {
		return nil, false // tmux could not run: keep what we know
	}
	if res.ExitCode != 0 {
		return nil, true
	}
	var ws []window
	for _, line := range strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			// Not the format asked for (a tmux without a UTF-8 locale prints tabs as "_"): reading
			// it as "no windows" would fail every running server, so keep what we know.
			return nil, false
		}
		if f[1] == "" {
			continue
		}
		code, _ := strconv.Atoi(f[3])
		ws = append(ws, window{id: f[0], dir: f[1], dead: f[2] == "1", exitCode: code})
	}
	return ws, true
}

func (s *Supervisor) windowExists(ctx context.Context, id string) bool {
	ws, ok := s.windows(ctx)
	if !ok {
		return true
	}
	for _, w := range ws {
		if w.id == id {
			return true
		}
	}
	return false
}

// syncLocked reads every window and moves each Project's status on.
func (s *Supervisor) syncLocked(ctx context.Context) {
	ws, ok := s.windows(ctx)
	if !ok {
		return
	}
	byID := map[string]window{}
	for _, w := range ws {
		byID[w.id] = w
	}
	// Windows the Console does not track: left by an earlier Console, or by a start whose request
	// went away halfway. A live one is taken over; a dead one is closed, there is nothing to show.
	s.adopted = true
	tracked := map[string]bool{}
	for _, p := range s.procs {
		tracked[p.window] = true
	}
	for _, w := range ws {
		if tracked[w.id] {
			continue
		}
		if w.dead {
			_, _ = s.tmux(ctx, "kill-window", "-t", w.id)
			continue
		}
		if p, ok := s.procs[w.dir]; ok && p.window != "" {
			continue // another window already serves this folder; not ours to judge
		}
		s.set(w.dir, &proc{window: w.id, started: time.Now().Add(-s.o.ReadyAfter)}, Status{State: Starting})
	}
	for dir, p := range s.procs {
		if p.window == "" {
			continue // a failure kept for the page
		}
		w, ok := byID[p.window]
		switch {
		case !ok:
			s.fail(dir, p, "Its tmux window was closed outside the Console.")
		case w.dead:
			screen := s.capture(ctx, p.window)
			_, _ = s.tmux(ctx, "kill-window", "-t", p.window)
			s.fail(dir, p, exitReason(screen, w.exitCode))
		default:
			s.watchAlive(ctx, dir, p)
		}
	}
}

// watchAlive reads a live window's screen until the process has printed its link. Until then a
// question can still appear (a slow shell start can take longer than ReadyAfter), so it is looked
// for even after the process counts as running.
func (s *Supervisor) watchAlive(ctx context.Context, dir string, p *proc) {
	if p.linked {
		return
	}
	screen := s.capture(ctx, p.window)
	if q := pendingQuestion(screen); q != "" {
		_, _ = s.tmux(ctx, "kill-window", "-t", p.window)
		s.fail(dir, p, questionReason(q))
		return
	}
	url := sessionURL(screen)
	if url != "" {
		p.linked = true
		s.set(dir, p, Status{State: Running, URL: url})
		return
	}
	if time.Since(p.started) >= s.o.ReadyAfter {
		s.set(dir, p, Status{State: Running, URL: DefaultURL})
	}
}

func (s *Supervisor) fail(dir string, p *proc, reason string) {
	p.window = ""
	s.set(dir, p, Status{State: Failed, Reason: reason})
}

// capture returns the window's screen and recent history, without colours.
func (s *Supervisor) capture(ctx context.Context, win string) string {
	out, err := s.tmux(ctx, "capture-pane", "-p", "-J", "-S", "-200", "-t", win)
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

// ---- reading the screen -------------------------------------------------------------------------

var (
	ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\x1b[()][0-9A-Za-z]`)
	// A question: "(y/n)", "[y/N]", or a numbered choice such as "Choose [1/2] (default: 1):".
	question = regexp.MustCompile(`(?i)(\(y/n\)|\[y/n\]|\[\d+(/\d+)+\][^\n]*:)\s*$`)
	urlRe    = regexp.MustCompile(`https://claude\.ai/code[^\s"'<>)\]]*`)
)

func clean(s string) string {
	s = ansi.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}

func lines(screen string) []string {
	var out []string
	for _, l := range strings.Split(screen, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "Pane is dead") {
			continue
		}
		out = append(out, l)
	}
	return out
}

// pendingQuestion is the last line when it asks a question: the process is waiting for an answer
// that only a person at a terminal may give.
func pendingQuestion(screen string) string {
	ls := lines(screen)
	if len(ls) == 0 {
		return ""
	}
	last := ls[len(ls)-1]
	if question.MatchString(last) {
		return last
	}
	return ""
}

func questionReason(q string) string {
	switch {
	case strings.Contains(q, "Trust"):
		return "This folder has not been trusted yet. In a terminal on the Host, run claude in it once and trust it, then switch Remote Control on again."
	case strings.Contains(q, "Enable Remote Control"):
		return "Remote Control has not been enabled on the Host yet. In a terminal on the Host, run claude remote-control once and answer y, then switch it on again."
	default:
		return fmt.Sprintf("Remote Control is waiting for an answer: “%s” In a terminal on the Host, run claude remote-control in this folder once to answer it.", q)
	}
}

// exitReason is the last few lines the process printed, or its exit status if it printed nothing.
func exitReason(screen string, code int) string {
	ls := lines(screen)
	if len(ls) > 3 {
		ls = ls[len(ls)-3:]
	}
	if len(ls) == 0 {
		return fmt.Sprintf("Remote Control exited (%d) without saying why.", code)
	}
	return strings.Join(ls, "\n")
}

func sessionURL(screen string) string {
	m := urlRe.FindAllString(screen, -1)
	if len(m) == 0 {
		return ""
	}
	return strings.TrimRight(m[len(m)-1], ".,;:")
}

func windowName(dir string) string {
	return "rc-" + filepath.Base(dir)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
