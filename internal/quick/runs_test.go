package quick

// Runs through real tmux, on a private socket, with zsh (no rc files) as the owner's shell: what a command
// prints and exits with is what the Console reports. The default tmux server is never used.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/config"
	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

type host struct {
	t       *testing.T
	tmux    string // wrapper: the real tmux on this test's socket, recording its arguments
	calls   string
	project string
	dir     string
	store   *config.Store
	shell   string
	state   string
	events  chan Run
}

func newHost(t *testing.T) *host {
	t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	dir := t.TempDir()
	sock := fmt.Sprintf("cq%d", time.Now().UnixNano()%1e9)
	h := &host{t: t, tmux: filepath.Join(dir, "tmux"), calls: filepath.Join(dir, "calls"), dir: filepath.Join(dir, "out"),
		project: t.TempDir(), state: filepath.Join(dir, "runs.json"), events: make(chan Run, 20)}
	if h.project, err = filepath.EvalSymlinks(h.project); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" >> " + h.calls + "\nexec " + real + " -L " + sock + " -f /dev/null \"$@\"\n"
	if err := os.WriteFile(h.tmux, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command(h.tmux, "kill-server").Run()
		tmp := os.Getenv("TMUX_TMPDIR")
		if tmp == "" {
			tmp = "/tmp"
		}
		_ = os.Remove(filepath.Join(tmp, fmt.Sprintf("tmux-%d", os.Getuid()), sock))
	})
	// The owner's shell, without their rc files (a login /bin/sh prints "logout").
	h.shell = filepath.Join(dir, "zsh")
	if err := os.WriteFile(h.shell, []byte("#!/bin/sh\nexec /bin/zsh -f \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.store = config.Open(filepath.Join(dir, "config.json"))
	return h
}

func (h *host) service(mod ...func(*Options)) *Service {
	o := Options{Programs: hostprog.Programs{hostprog.Tmux: h.tmux}, Store: h.store, Shell: h.shell, Dir: h.dir, State: h.state,
		Poll: 30 * time.Millisecond, OnEvent: func(r Run) { h.events <- r }}
	for _, m := range mod {
		m(&o)
	}
	s := New(o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	h.t.Cleanup(func() { cancel(); <-done })
	return s
}

// idle is a Service that does not follow tmux: the Console before it was restarted or turned off.
func (h *host) idle() *Service {
	return New(Options{Programs: hostprog.Programs{hostprog.Tmux: h.tmux}, Store: h.store, Shell: h.shell, Dir: h.dir, State: h.state})
}

func (h *host) command(name, command string, confirm bool) Command {
	h.t.Helper()
	l, err := Commands{h.store}.Save(h.project, Command{Name: name, Command: command, Confirm: confirm})
	if err != nil {
		h.t.Fatal(err)
	}
	return l[len(l)-1]
}

func (h *host) tmuxCalls() []string {
	b, _ := os.ReadFile(h.calls)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func waitState(t *testing.T, s *Service, id string, want State) Run {
	t.Helper()
	var r Run
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if r, _ = s.Get(id); r.State == want {
			return r
		}
	}
	t.Fatalf("run %s is %q, want %q", id, r.State, want)
	return r
}

// output reads everything a run printed.
func output(t *testing.T, s *Service, id string) string {
	t.Helper()
	var text strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Follow(ctx, id, 0, func(c Chunk) error { text.WriteString(c.Text); return nil }, nil); err != nil {
		t.Fatal(err)
	}
	return text.String()
}

func TestARunThatSucceedsIsDoneAndKeepsItsOutput(t *testing.T) {
	h := newHost(t)
	s := h.service()
	c := h.command("Hello", "echo hello; pwd; printf 'a\\rb\\n'", false)
	r, err := s.Start(context.Background(), h.project, c.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != Running || r.Outcome != "Running" || r.Command != "echo hello; pwd; printf 'a\\rb\\n'" {
		t.Errorf("started: %+v", r)
	}
	done := waitState(t, s, r.ID, Done)
	if done.Outcome != "Done" || done.Exit != 0 || done.Ended.IsZero() {
		t.Errorf("ended: %+v", done)
	}
	want := "hello\n" + h.project + "\na\rb\n"
	if got := output(t, s, r.ID); got != want {
		t.Errorf("output %q, want %q", got, want)
	}
	if e := <-h.events; e.ID != r.ID || e.State != Done {
		t.Errorf("event %+v", e)
	}
	if out, _ := exec.Command(h.tmux, "list-sessions").CombinedOutput(); strings.Contains(string(out), Prefix) {
		t.Errorf("the window of a finished run is still there: %s", out)
	}
}

func TestTheExitCodeDecidesTheOutcome(t *testing.T) {
	h := newHost(t)
	s := h.service()
	c := h.command("Fail", "echo about to fail; echo oops >&2; exit 3", false)
	r, _ := s.Start(context.Background(), h.project, c.ID, false)
	f := waitState(t, s, r.ID, Failed)
	if f.Outcome != "Failed · exit 3" || f.Exit != 3 {
		t.Errorf("%+v", f)
	}
	if got := output(t, s, r.ID); got != "about to fail\noops\n" {
		t.Errorf("output %q (a command's errors are part of its output)", got)
	}
	k := h.command("Killed", "kill -9 $$", false)
	r, _ = s.Start(context.Background(), h.project, k.ID, false)
	if f := waitState(t, s, r.ID, Failed); f.Outcome != "Failed · kill" {
		t.Errorf("%+v", f)
	}
}

func TestACommandThatAsksFirstRunsOnlyWhenConfirmed(t *testing.T) {
	h := newHost(t)
	s := h.service()
	c := h.command("Deploy", "echo deployed", true)
	if _, err := s.Start(context.Background(), h.project, c.ID, false); err != ErrNeedsConfirm {
		t.Fatalf("unconfirmed: %v", err)
	}
	if calls := h.tmuxCalls(); strings.Contains(strings.Join(calls, "\n"), "respawn-pane") || strings.Contains(strings.Join(calls, "\n"), "new-session") {
		t.Errorf("tmux was asked to start something: %v", calls)
	}
	if got := s.List(""); len(got) != 0 {
		t.Errorf("a run was recorded: %+v", got)
	}
	r, err := s.Start(context.Background(), h.project, c.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, s, r.ID, Done)
}

func TestOneRunAtATimePerCommand(t *testing.T) {
	h := newHost(t)
	s := h.service()
	slow := h.command("Slow", "sleep 30", false)
	other := h.command("Other", "echo other", false)
	// Two at the same moment: one starts, the other is told which is running.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	runs := make([]Run, 2)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); runs[i], errs[i] = s.Start(context.Background(), h.project, slow.ID, false) }()
	}
	wg.Wait()
	var started Run
	busy := 0
	for i, err := range errs {
		if b, ok := err.(*BusyError); ok {
			busy++
			if b.RunID == "" {
				t.Error("a busy answer names no run")
			}
		} else if err != nil {
			t.Fatal(err)
		} else {
			started = runs[i]
		}
	}
	if busy != 1 || started.ID == "" {
		t.Fatalf("errors %v, runs %+v", errs, runs)
	}
	if _, err := s.Start(context.Background(), h.project, other.ID, false); err != nil {
		t.Errorf("another command is held up by it: %v", err)
	}
	// Stopped, it can run again.
	if r, err := s.Stop(context.Background(), started.ID); err != nil || r.State != Stopped || r.Outcome != "Stopped" {
		t.Fatalf("stop: %+v, %v", r, err)
	}
	r, err := s.Start(context.Background(), h.project, slow.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stop(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stop(context.Background(), r.ID); err != ErrNotRunning {
		t.Errorf("stopping a stopped run: %v", err)
	}
	// Stopping is the owner's doing: no notice.
	select {
	case e := <-h.events:
		if e.CommandID == slow.ID {
			t.Errorf("a stopped run was announced: %+v", e)
		}
	case <-time.After(300 * time.Millisecond):
	}
}

func TestOutputIsFollowedAsItIsWritten(t *testing.T) {
	h := newHost(t)
	s := h.service()
	c := h.command("Steps", "echo one; sleep 1; echo two; sleep 1; echo three", false)
	r, _ := s.Start(context.Background(), h.project, c.ID, false)
	var got []string
	var last Chunk
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	first := time.Time{}
	err := s.Follow(ctx, r.ID, 0, func(c Chunk) error {
		if first.IsZero() {
			first = time.Now()
		}
		got = append(got, c.Text)
		last = c
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "") != "one\ntwo\nthree\n" || len(got) < 2 {
		t.Errorf("chunks %q: output should arrive in pieces as it is written", got)
	}
	// A reconnect from where the last piece ended gets nothing again, and the run's end.
	var again string
	if err := s.Follow(ctx, r.ID, last.Next, func(c Chunk) error { again += c.Text; return nil }, nil); err != nil || again != "" {
		t.Errorf("again: %q, %v", again, err)
	}
}

func TestOutputPastTheCapIsLeftOutAndTheRunStillEnds(t *testing.T) {
	h := newHost(t)
	s := h.service(func(o *Options) { o.MaxOutput = 2000 })
	c := h.command("Flood", "i=0; while [ $i -lt 2000 ]; do echo line $i; i=$((i+1)); done; exit 4", false)
	r, _ := s.Start(context.Background(), h.project, c.ID, false)
	f := waitState(t, s, r.ID, Failed)
	if f.Exit != 4 {
		t.Errorf("%+v", f)
	}
	if fi, err := os.Stat(filepath.Join(h.dir, r.ID+".log")); err != nil || fi.Size() > 2000 {
		t.Errorf("output file %v, %v", fi, err)
	}
}

// owner makes tmux sessions of the owner's own: one plain, one whose name only looks like a run's.
func (h *host) foreign() {
	h.t.Helper()
	for _, n := range []string{"owners-own", "cq-lookalike"} {
		if out, err := exec.Command(h.tmux, "new-session", "-d", "-s", n, "sleep 300").CombinedOutput(); err != nil {
			h.t.Fatalf("%v: %s", err, out)
		}
	}
}

func (h *host) onlyForeignLeft() {
	h.t.Helper()
	out, _ := exec.Command(h.tmux, "list-sessions", "-F", "#{session_name}").CombinedOutput()
	if names := strings.Fields(string(out)); len(names) != 2 || !strings.Contains(string(out), "owners-own") || !strings.Contains(string(out), "cq-lookalike") {
		h.t.Errorf("sessions after off: %v (the owner's, and one that only looks like a run, stay)", names)
	}
}

func TestTurningOffStopsRunsAndOnlyRuns(t *testing.T) {
	h := newHost(t)
	s := h.service()
	h.foreign()
	a := h.command("A", "sleep 60", false)
	b := h.command("B", "sleep 60", false)
	ra, err := s.Start(context.Background(), h.project, a.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	rb, _ := s.Start(context.Background(), h.project, b.ID, false)
	if s.Running() != 2 {
		t.Fatalf("running %d", s.Running())
	}
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.onlyForeignLeft()
	for _, id := range []string{ra.ID, rb.ID} {
		if r, _ := s.Get(id); r.State != Stopped || r.Outcome != "Stopped" {
			t.Errorf("%s is %+v after off", id, r)
		}
	}
	if s.Running() != 0 {
		t.Errorf("running %d after off", s.Running())
	}
	if _, err := s.Start(context.Background(), h.project, a.ID, false); err != ErrOff {
		t.Errorf("start after off: %v", err)
	}
	select {
	case e := <-h.events:
		t.Errorf("turning off announced %+v", e)
	case <-time.After(200 * time.Millisecond):
	}
}

// `console off` from a terminal, with the Console not running, finds the runs in tmux.
func TestTurningOffFromTheTerminalFindsRunsInTmux(t *testing.T) {
	h := newHost(t)
	h.foreign()
	s := h.idle()
	c := h.command("A", "sleep 60", false)
	r, err := s.Start(context.Background(), h.project, c.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	other := New(Options{Programs: hostprog.Programs{hostprog.Tmux: h.tmux}, Store: h.store, State: h.state, Dir: h.dir})
	if err := other.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.onlyForeignLeft()
	if got, _ := New(Options{Store: h.store, State: h.state, Dir: h.dir, Programs: hostprog.Programs{hostprog.Tmux: h.tmux}}).Get(r.ID); got.State != Stopped {
		t.Errorf("after off, the saved run is %+v", got)
	}
}

func TestARestartedConsoleTakesOverRunsStillGoing(t *testing.T) {
	h := newHost(t)
	first := h.idle()
	c := h.command("Wait", "sleep 1; echo after", false)
	r, _ := first.Start(context.Background(), h.project, c.ID, false)
	second := h.service() // same files, as after a restart
	if got, ok := second.Get(r.ID); !ok || got.State != Running {
		t.Fatalf("after restart: %+v, %v", got, ok)
	}
	if _, err := second.Start(context.Background(), h.project, c.ID, false); err == nil {
		t.Error("the restarted Console let a second one start")
	}
	waitState(t, second, r.ID, Done)
	if got := output(t, second, r.ID); got != "after\n" {
		t.Errorf("output %q", got)
	}
}

func TestARunWhoseWindowIsGoneIsInterrupted(t *testing.T) {
	h := newHost(t)
	s := h.service()
	c := h.command("Wait", "sleep 60", false)
	r, _ := s.Start(context.Background(), h.project, c.ID, false)
	if out, err := exec.Command(h.tmux, "kill-session", "-t", "="+Prefix+r.ID[:8]).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	f := waitState(t, s, r.ID, Interrupted)
	if f.Outcome != "Interrupted" {
		t.Errorf("%+v", f)
	}
	if _, err := s.Start(context.Background(), h.project, c.ID, false); err != nil {
		t.Errorf("a command whose run was lost cannot run again: %v", err)
	}
}

func TestOnlyTheRecentRunsAreKept(t *testing.T) {
	h := newHost(t)
	s := h.service(func(o *Options) { o.Keep = 3 })
	c := h.command("Quick", "echo x", false)
	var ids []string
	for i := 0; i < 5; i++ {
		r, err := s.Start(context.Background(), h.project, c.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		waitState(t, s, r.ID, Done)
		ids = append(ids, r.ID)
	}
	var got []string
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		got = got[:0]
		for _, r := range s.List(h.project) {
			got = append(got, r.ID)
		}
		if len(got) == 3 {
			break
		}
	}
	if len(got) != 3 || got[0] != ids[4] || got[2] != ids[2] {
		t.Errorf("kept %v of %v, newest first", got, ids)
	}
	for _, id := range ids[:2] {
		if _, err := os.Stat(filepath.Join(h.dir, id+".log")); err == nil {
			t.Errorf("the output of dropped run %s is still on disk", id)
		}
	}
}

func TestTheCommandLineIsTheSavedOne(t *testing.T) {
	h := newHost(t)
	s := h.service()
	c := h.command("Quote", `echo "it's $((1+1))" 'a b'`, false)
	r, _ := s.Start(context.Background(), h.project, c.ID, false)
	waitState(t, s, r.ID, Done)
	if got := output(t, s, r.ID); got != "it's 2 a b\n" {
		t.Errorf("output %q", got)
	}
	if _, err := s.Start(context.Background(), h.project, "deadbeef", false); err == nil {
		t.Error("a command that was never saved was started")
	}
	if _, err := s.Start(context.Background(), filepath.Join(h.project, "nowhere"), c.ID, false); err == nil {
		t.Error("a run started in a folder that is not a Project's")
	}
}

// tmux expands # in the command that keeps the output: a folder with one in its name still works.
func TestOutputIsKeptInAFolderWithAHashInItsName(t *testing.T) {
	h := newHost(t)
	h.dir = filepath.Join(filepath.Dir(h.dir), "out #S (v2)")
	s := h.service()
	c := h.command("Hash", "echo kept", false)
	r, _ := s.Start(context.Background(), h.project, c.ID, false)
	waitState(t, s, r.ID, Done)
	if got := output(t, s, r.ID); got != "kept\n" {
		t.Errorf("output %q", got)
	}
}
