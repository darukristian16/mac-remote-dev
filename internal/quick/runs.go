package quick

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/config"
	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// Prefix starts the name of every tmux session the Console starts for a run.
const Prefix = "cq-"

// tagRun is the tmux session option that marks a session as a run, and says which.
const tagRun = "@console-run"

// State is where a run is.
type State string

const (
	Running State = "running"
	Done    State = "done"
	Failed  State = "failed"
	// Stopped: the owner stopped it, or the Console was turned off while it ran.
	Stopped State = "stopped"
	// Interrupted: it ended without anyone asking and without an exit code (its window was closed, or
	// the Host restarted).
	Interrupted State = "interrupted"
)

const hostTimeout = 15 * time.Second

// Run is one go at a Quick command. Name and Command are as they were when it started.
type Run struct {
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	CommandID string    `json:"command_id"`
	Name      string    `json:"name"`
	Command   string    `json:"command"`
	Started   time.Time `json:"started"`
	Ended     time.Time `json:"ended,omitzero"`
	State     State     `json:"state"`
	// Exit is the exit code of a Done or Failed run; Signal names the signal that killed one that had
	// none (tmux says "kill", "term").
	Exit   int    `json:"exit"`
	Signal string `json:"signal,omitempty"`
	// Outcome is the words for State: Done, Failed · exit 3, Stopped.
	Outcome string `json:"outcome"`
}

func outcome(r Run) string {
	switch r.State {
	case Running:
		return "Running"
	case Done:
		return "Done"
	case Failed:
		if r.Signal != "" {
			return "Failed · " + r.Signal
		}
		return "Failed · exit " + strconv.Itoa(r.Exit)
	case Stopped:
		return "Stopped"
	}
	return "Interrupted"
}

// Options configure a Service.
type Options struct {
	Programs hostprog.Programs
	Store    *config.Store
	// Shell is the owner's login shell, run with -i -l. Default: $SHELL, else /bin/zsh.
	Shell string
	// Dir is where each run's output is kept; State is the file that lists the recent runs.
	Dir, State string
	// OnChange tells that a run started or ended; OnEvent that one ended on its own.
	OnChange func()
	OnEvent  func(Run)
	// Poll is how often tmux is asked how the runs are. Default 500ms.
	Poll time.Duration
	// Keep is how many recent runs are kept with their output. Default 20.
	Keep int
	// MaxOutput is the most of one run's output that is kept, in bytes. Default 5 MiB.
	MaxOutput int64
}

// Errors the page shows as they are.
var (
	ErrOff          = &Reason{Code: 503, Msg: "The Console is turning off."}
	ErrNeedsConfirm = &Reason{Code: 422, Msg: "This Quick command asks before it runs: confirm it first."}
	ErrUnknownRun   = &Reason{Code: 404, Msg: "That run is gone."}
	ErrNotRunning   = &Reason{Code: 409, Msg: "That run has ended."}
)

// BusyError says the Quick command is running already.
type BusyError struct{ RunID string }

func (e *BusyError) Error() string { return "This Quick command is running already." }

// Service starts and follows runs.
type Service struct {
	o        Options
	commands Commands

	mu       sync.Mutex
	runs     []Run // newest first
	starting int
	off      bool
	busy     map[string]string // command id -> run id, while one runs or starts
}

// New returns a Service with the recent runs read from its file. Run follows tmux.
func New(o Options) *Service {
	if o.Shell == "" {
		o.Shell = os.Getenv("SHELL")
	}
	if o.Shell == "" {
		o.Shell = "/bin/zsh"
	}
	if o.Poll <= 0 {
		o.Poll = 500 * time.Millisecond
	}
	if o.Keep <= 0 {
		o.Keep = 20
	}
	if o.MaxOutput <= 0 {
		o.MaxOutput = 5 << 20
	}
	s := &Service{o: o, commands: Commands{o.Store}, busy: map[string]string{}}
	if o.State != "" {
		if b, err := os.ReadFile(o.State); err == nil {
			var f struct{ Runs []Run }
			if err := json.Unmarshal(b, &f); err != nil {
				log.Printf("quick: %s: %v; starting without it", o.State, err)
			} else {
				s.runs = f.Runs
			}
		}
	}
	for _, r := range s.runs {
		if r.State == Running {
			s.busy[r.CommandID] = r.ID
		}
	}
	return s
}

// Commands is the Quick commands this Service runs.
func (s *Service) Commands() Commands { return s.commands }

// Run follows tmux until ctx ends: a run whose command has ended is settled by its exit code.
func (s *Service) Run(ctx context.Context) {
	s.Sync(ctx)
	t := time.NewTicker(s.o.Poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sync(ctx)
		}
	}
}

func snapshot(r Run) Run {
	r.Outcome = outcome(r)
	return r
}

// List is the recent runs, newest first; of one Project if project is not empty.
func (s *Service) List(project string) []Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Run{}
	for _, r := range s.runs {
		if project == "" || r.Project == project {
			out = append(out, snapshot(r))
		}
	}
	return out
}

// Get is one run.
func (s *Service) Get(id string) (Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.runs {
		if r.ID == id {
			return snapshot(r), true
		}
	}
	return Run{}, false
}

// Running is how many runs are going.
func (s *Service) Running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.runs {
		if r.State == Running {
			n++
		}
	}
	return n
}

// Start runs one of a Project's Quick commands in the Project's folder. The command line is the saved
// one, never a caller's. One that asks first is run only when confirmed.
func (s *Service) Start(ctx context.Context, project, commandID string, confirmed bool) (Run, error) {
	cmd, err := s.commands.Find(project, commandID)
	if err != nil {
		return Run{}, err
	}
	if cmd.Confirm && !confirmed {
		return Run{}, ErrNeedsConfirm
	}
	if fi, err := os.Stat(project); err != nil || !fi.IsDir() {
		return Run{}, reason(422, "The Project's folder is gone, so nothing can run in it.")
	}
	id, err := newID(6)
	if err != nil {
		return Run{}, err
	}
	s.mu.Lock()
	switch {
	case s.off:
		s.mu.Unlock()
		return Run{}, ErrOff
	case s.busy[cmd.ID] != "":
		other := s.busy[cmd.ID]
		s.mu.Unlock()
		return Run{}, &BusyError{RunID: other}
	}
	s.busy[cmd.ID] = id
	s.starting++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.starting--
		s.mu.Unlock()
	}()

	// Once begun, a start is finished even if the request goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	fail := func(err error) (Run, error) {
		s.mu.Lock()
		delete(s.busy, cmd.ID)
		s.mu.Unlock()
		return Run{}, err
	}
	if err := os.MkdirAll(s.o.Dir, 0o700); err != nil {
		return fail(fmt.Errorf("the folder for outputs: %w", err))
	}
	out := s.outputPath(id)
	if err := os.WriteFile(out, nil, 0o600); err != nil {
		return fail(fmt.Errorf("the output file: %w", err))
	}
	name := Prefix + id[:8]
	// The window starts on a placeholder so it can be set to stay after the command ends, and so that
	// its output is being kept before the command writes any.
	for _, args := range [][]string{
		{"new-session", "-d", "-s", name, "-c", project, "-x", "120", "-y", "40", "sleep 3600"},
		{"set-option", "-t", name, tagRun, id},
		{"set-option", "-t", name, "status", "off"},
		{"set-option", "-w", "-t", name + ":", "remain-on-exit", "on"},
		{"pipe-pane", "-t", name + ":", strings.ReplaceAll(capture(s.o.MaxOutput, out), "#", "##")}, // tmux expands # in a command
		{"respawn-pane", "-k", "-t", name + ":", "-c", project, s.o.Shell, "-i", "-l", "-c", cmd.Command},
	} {
		if _, err := s.tmux(ctx, args...); err != nil {
			_, _ = s.tmux(ctx, "kill-session", "-t", "="+name)
			_ = os.Remove(out)
			return fail(err)
		}
	}
	r := Run{ID: id, Project: project, CommandID: cmd.ID, Name: cmd.Name, Command: cmd.Command,
		Started: time.Now().UTC().Truncate(time.Second), State: Running}
	s.mu.Lock()
	s.runs = append([]Run{r}, s.runs...)
	s.mu.Unlock()
	s.changed()
	return snapshot(r), nil
}

// Stop ends a run that is going; it is Stopped, whatever the command was doing.
func (s *Service) Stop(ctx context.Context, id string) (Run, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostTimeout)
	defer cancel()
	s.mu.Lock()
	i := slices.IndexFunc(s.runs, func(r Run) bool { return r.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return Run{}, ErrUnknownRun
	}
	if s.runs[i].State != Running {
		r := snapshot(s.runs[i])
		s.mu.Unlock()
		return r, ErrNotRunning
	}
	// Settled first, so a look at tmux in between does not call it Interrupted.
	was := s.runs[i]
	s.settle(i, Stopped, 0, "")
	r := snapshot(s.runs[i])
	s.mu.Unlock()
	if _, err := s.tmux(ctx, "kill-session", "-t", "="+Prefix+id[:8]); err != nil && !noSession(err) {
		// It is going still: it stays a run that is going, and the owner is told it was not stopped.
		s.mu.Lock()
		if j := slices.IndexFunc(s.runs, func(x Run) bool { return x.ID == id }); j >= 0 && s.runs[j].State == Stopped {
			s.runs[j] = was
			s.busy[was.CommandID] = id
		}
		s.mu.Unlock()
		log.Printf("quick: stop %s: %v", id, err)
		return snapshot(was), reason(500, "tmux could not close it, so it is still running.")
	}
	s.afterSettle()
	return r, nil
}

// settle ends run i, with the lock held.
func (s *Service) settle(i int, st State, exit int, signal string) {
	r := &s.runs[i]
	r.State, r.Exit, r.Signal, r.Ended = st, exit, signal, time.Now().UTC().Truncate(time.Second)
	delete(s.busy, r.CommandID)
}

// afterSettle saves the runs, drops the oldest, and tells the pages.
func (s *Service) afterSettle() {
	s.mu.Lock()
	var drop []Run
	if len(s.runs) > s.o.Keep {
		// The oldest that have ended; a run that is going is never dropped.
		for i := len(s.runs) - 1; i >= 0 && len(s.runs)-len(drop) > s.o.Keep; i-- {
			if s.runs[i].State != Running {
				drop = append(drop, s.runs[i])
			}
		}
		s.runs = slices.DeleteFunc(s.runs, func(r Run) bool {
			return slices.ContainsFunc(drop, func(d Run) bool { return d.ID == r.ID })
		})
	}
	s.mu.Unlock()
	for _, r := range drop {
		_ = os.Remove(s.outputPath(r.ID))
	}
	s.changed()
}

func (s *Service) changed() {
	s.mu.Lock()
	err := s.save()
	s.mu.Unlock()
	if err != nil {
		log.Printf("quick: %v", err)
	}
	if s.o.OnChange != nil {
		s.o.OnChange()
	}
}

// save writes the recent runs; the lock is held.
func (s *Service) save() error {
	if s.o.State == "" {
		return nil
	}
	b, err := json.MarshalIndent(struct {
		Version int   `json:"version"`
		Runs    []Run `json:"runs"`
	}{1, s.runs}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.o.State), 0o700); err != nil {
		return fmt.Errorf("save the runs: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.o.State), ".runs-*.tmp")
	if err != nil {
		return fmt.Errorf("save the runs: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(append(b, '\n'))
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.o.State)
	}
	if err != nil {
		return fmt.Errorf("save the runs: %w", err)
	}
	return nil
}

type pane struct {
	dead   bool
	status int
	signal string
}

// panes asks tmux how each run's window is. No tmux server is no windows; false if tmux could not
// be read, in which case nothing is settled.
func (s *Service) panes(ctx context.Context) (map[string]pane, bool) {
	res, err := s.o.Programs.Run(ctx, "", hostprog.Tmux, "-u", "list-panes", "-a", "-F",
		"#{session_name}\t#{pane_dead}\t#{pane_dead_status}\t#{pane_dead_signal}")
	if err != nil {
		return nil, false
	}
	if res.ExitCode != 0 {
		msg := string(res.Stderr)
		return map[string]pane{}, strings.Contains(msg, "no server running") || strings.Contains(msg, "no sessions") ||
			strings.Contains(msg, "error connecting")
	}
	out := map[string]pane{}
	for _, line := range strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			if line == "" {
				continue
			}
			return nil, false // not the format asked for: keep what is known
		}
		if !strings.HasPrefix(f[0], Prefix) {
			continue
		}
		st, _ := strconv.Atoi(f[2])
		out[f[0]] = pane{dead: f[1] == "1", status: st, signal: f[3]}
	}
	return out, true
}

// Sync settles every run whose command has ended, and every one whose window is gone.
func (s *Service) Sync(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, hostTimeout)
	defer cancel()
	// Only the runs going before tmux is asked: one that starts meanwhile is not in the answer.
	s.mu.Lock()
	asked := map[string]bool{}
	for _, r := range s.runs {
		if r.State == Running {
			asked[r.ID] = true
		}
	}
	s.mu.Unlock()
	found, ok := s.panes(ctx)
	if !ok || ctx.Err() != nil {
		return
	}
	var ended []Run
	var kill []string
	changed := false
	s.mu.Lock()
	for i, r := range s.runs {
		if r.State != Running || !asked[r.ID] {
			continue
		}
		name := Prefix + r.ID[:8]
		p, there := found[name]
		switch {
		case !there:
			s.settle(i, Interrupted, 0, "")
			changed = true
		case p.dead:
			st := Done
			if p.status != 0 || p.signal != "" {
				st = Failed
			}
			s.settle(i, st, p.status, p.signal)
			ended = append(ended, snapshot(s.runs[i]))
			kill = append(kill, name)
			changed = true
		}
	}
	s.mu.Unlock()
	for _, n := range kill {
		_, _ = s.tmux(ctx, "kill-session", "-t", "="+n)
	}
	if changed {
		s.afterSettle()
	}
	if s.o.OnEvent != nil {
		for _, r := range ended {
			s.o.OnEvent(r)
		}
	}
}

// Shutdown stops every run the Console started, all at once, and refuses new ones from then on. It
// looks at tmux, not at what it remembers, so a Console that was not running finds them too. If
// tmux cannot be read or a window does not close, it says so and runs may start again.
func (s *Service) Shutdown(ctx context.Context) (err error) {
	s.mu.Lock()
	s.off = true
	s.mu.Unlock()
	defer func() {
		if err != nil {
			s.mu.Lock()
			s.off = false
			s.mu.Unlock()
		}
	}()
	for { // a start under way finishes first, or it would leave a window behind
		s.mu.Lock()
		n := s.starting
		s.mu.Unlock()
		if n == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	res, err := s.o.Programs.Run(ctx, "", hostprog.Tmux, "-u", "list-sessions", "-F", "#{session_name}\t"+"#{"+tagRun+"}")
	if err != nil {
		return errors.New("tmux could not be read, so the Quick commands were not stopped")
	}
	var names []string
	if res.ExitCode != 0 {
		msg := string(res.Stderr)
		if !strings.Contains(msg, "no server running") && !strings.Contains(msg, "no sessions") && !strings.Contains(msg, "error connecting") {
			return errors.New("tmux could not be read, so the Quick commands were not stopped")
		}
	} else {
		for _, line := range strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n") {
			if n, tag, _ := strings.Cut(line, "\t"); strings.HasPrefix(n, Prefix) && tag != "" {
				names = append(names, n)
			}
		}
	}
	// Settled first, so a look at tmux while the windows close does not call them Interrupted.
	var settled []Run
	s.mu.Lock()
	for i, r := range s.runs {
		if r.State == Running {
			settled = append(settled, r)
			s.settle(i, Stopped, 0, "")
		}
	}
	s.mu.Unlock()
	var errs []error
	notClosed := map[string]bool{}
	for _, n := range names {
		// A window that is gone already (its command ended just now) is what was wanted.
		if _, err := s.tmux(ctx, "kill-session", "-t", "="+n); err != nil && !noSession(err) {
			errs = append(errs, err)
			notClosed[n] = true
		}
	}
	if err := errors.Join(errs...); err != nil {
		// The Console stays on; what did not close is going still, and only that is put back.
		s.mu.Lock()
		for _, r := range settled {
			if !notClosed[Prefix+r.ID[:8]] {
				continue
			}
			if i := slices.IndexFunc(s.runs, func(x Run) bool { return x.ID == r.ID }); i >= 0 {
				s.runs[i] = r
				s.busy[r.CommandID] = r.ID
			}
		}
		s.mu.Unlock()
		return err
	}
	s.afterSettle()
	return nil
}

// LastLine is the last line a run printed, cut to 100 characters; "" if it printed nothing. It often
// says how a command went ("41 passed, 1 failed").
func (s *Service) LastLine(id string) string {
	f, err := os.Open(s.outputPath(id))
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	from := max(0, fi.Size()-8192)
	buf := make([]byte, fi.Size()-from)
	if _, err := f.ReadAt(buf, from); err != nil && err != io.EOF {
		return ""
	}
	text, _ := clean(buf, true)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		if j := strings.LastIndexByte(l, '\r'); j >= 0 {
			l = l[j+1:]
		}
		if l = strings.TrimSpace(l); l != "" {
			if r := []rune(l); len(r) > 100 {
				l = string(r[:99]) + "…"
			}
			return l
		}
	}
	return ""
}

// Chunk is a piece of a run's output as text, and where the next piece starts.
type Chunk struct {
	Text string
	Next int64
}

// Follow sends a run's output from byte `from` as it is written, until the run has ended and all of
// it is sent (nil), the caller's send fails, or ctx ends. idle is called about once a second while
// nothing is written, to keep a connection open.
func (s *Service) Follow(ctx context.Context, id string, from int64, send func(Chunk) error, idle func() error) error {
	if _, ok := s.Get(id); !ok {
		return ErrUnknownRun
	}
	f, err := os.Open(s.outputPath(id))
	if err != nil {
		return fmt.Errorf("the output: %w", err)
	}
	defer f.Close()
	pos, quiet, graced := from, 0, false
	buf := make([]byte, 64<<10)
	for {
		r, ok := s.Get(id)
		over := !ok || r.State != Running // read to the end after this, then finish
		if over && !graced {
			// tmux may still be handing the last of the output to the file.
			graced = true
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
		}
		if _, err := f.Seek(pos, io.SeekStart); err != nil {
			return err
		}
		var raw []byte
		for {
			n, err := f.Read(buf)
			raw = append(raw, buf[:n]...)
			if err != nil || len(raw) >= 1<<20 {
				break
			}
		}
		if len(raw) > 0 {
			text, keep := clean(raw, over)
			next := pos + int64(len(raw)-keep)
			if text != "" || next != pos {
				if err := send(Chunk{Text: text, Next: next}); err != nil {
					return err
				}
			}
			pos = next
			quiet = 0
			if len(raw) >= 1<<20 {
				continue
			}
		}
		if over && len(raw) == 0 {
			return nil
		}
		if over {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		if quiet++; quiet%7 == 0 && idle != nil {
			if err := idle(); err != nil {
				return err
			}
		}
	}
}

func (s *Service) outputPath(id string) string { return filepath.Join(s.o.Dir, id+".log") }

func (s *Service) tmux(ctx context.Context, args ...string) (string, error) {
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

// capture is the command that tmux pipes a run's output to: it appends to the file as the output
// comes, without waiting for more, and stops after max bytes (head and dd keep it back).
func capture(max int64, file string) string {
	return "/usr/bin/perl -e '$|=1; $m=" + strconv.FormatInt(max, 10) +
		"; while ($m>0 && ($n=sysread(STDIN,$b,65536))) { $b=substr($b,0,$m) if $n>$m; $m-=length $b; syswrite(STDOUT,$b) }' >> " + shellQuote(file)
}

// noSession says tmux had no such session: it was closed already.
func noSession(err error) bool {
	m := err.Error()
	return strings.Contains(m, "can't find session") || strings.Contains(m, "no server running") || strings.Contains(m, "error connecting")
}

// Resume allows runs to start again after a Shutdown that was given up on, because something else
// the Console ends did not end: the Console is still on.
func (s *Service) Resume() {
	s.mu.Lock()
	s.off = false
	s.mu.Unlock()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
