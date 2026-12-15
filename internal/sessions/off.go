package sessions

// Console off (ADR 0005): ending everything the Console started, and saying what that is. A plain
// stop of the Console (an install, a restart) ends nothing: the sessions run on and are adopted.

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// ErrOff is returned by Start and Resume once Shutdown has begun.
var ErrOff = errors.New("The Console is turning off.")

// Owns reports whether the tmux pane is in a session the Console started.
func (s *Supervisor) Owns(ctx context.Context, pane string) bool {
	out, err := s.tmux(ctx, "display-message", "-p", "-t", pane, "#{"+tagID+"}")
	return err == nil && strings.TrimSpace(out) != ""
}

// Shutdown ends every session the Console started, all at once, and refuses new ones from then on.
// It removes the views and never ends a session started elsewhere.
// If tmux cannot be read or a session does not end, it says so and new sessions are allowed again:
// the Console is then still on.
func (s *Supervisor) Shutdown(ctx context.Context) (err error) {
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
	// A start under way finishes first; it would otherwise leave a session behind.
	for {
		s.mu.Lock()
		n := len(s.starting)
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
	if _, ok := s.read(ctx); !ok {
		return errors.New("tmux could not be read, so the Claude sessions were not ended")
	}
	s.Sync(ctx)
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, x := range s.owned() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.End(ctx, x.ID); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err // the Console stays on: its views stay too
	}
	// Views go once the Console is off for sure; the sessions they show, started elsewhere, are not
	// the Console's to end. Opens are refused meanwhile (s.off).
	s.SweepViews(ctx)
	return nil
}

// owned is the running sessions the Console started.
func (s *Supervisor) owned() []Session {
	var out []Session
	for _, x := range s.List() {
		if x.Owned && x.Status != Ended {
			out = append(out, x)
		}
	}
	return out
}

// Usage is what the Console is using, for the Menu bar item.
type Usage struct {
	// Memory is the resident memory, in bytes, of the Console and everything running in its sessions;
	// 0 if it could not be read.
	Memory int64 `json:"memory"`
	// Sessions are the running Claude sessions the Console started, oldest first.
	Sessions []Session `json:"sessions"`
	// DevServers and Previews are counted once the Console can start them.
	DevServers int `json:"devServers"`
	// Quick is how many Quick commands are running.
	Quick    int `json:"quick"`
	Previews int `json:"previews"`
	// URL is the Console's address on the tailnet; empty until it has joined it.
	URL string `json:"url,omitempty"`
}

// SetURL records the Console's address on the tailnet, once it has joined.
func (s *Supervisor) SetURL(u string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.url = u
}

// Usage reports what the Console is using now.
func (s *Supervisor) Usage(ctx context.Context) Usage {
	s.mu.Lock()
	u := Usage{URL: s.url}
	s.mu.Unlock()
	u.Sessions = s.owned()
	if u.Sessions == nil {
		u.Sessions = []Session{}
	}
	u.Memory = s.memory(ctx, u.Sessions)
	return u
}

// memory adds up the resident size of this process and of each process tree under a session's pane.
func (s *Supervisor) memory(ctx context.Context, running []Session) int64 {
	res, err := s.o.Programs.Run(ctx, "", hostprog.Ps, "-axo", "pid=,ppid=,rss=")
	if err != nil || res.ExitCode != 0 {
		return 0
	}
	rss := map[int]int64{}
	children := map[int][]int{}
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		pid, e1 := strconv.Atoi(f[0])
		ppid, e2 := strconv.Atoi(f[1])
		kib, e3 := strconv.ParseInt(f[2], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		rss[pid] = kib
		children[ppid] = append(children[ppid], pid)
	}
	roots := []int{os.Getpid()}
	mine := map[string]bool{}
	for _, x := range running {
		mine[x.Tmux] = true
	}
	if out, err := s.tmux(ctx, "list-panes", "-a", "-F", "#{session_name}\t#{pane_pid}"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			name, pid, ok := strings.Cut(line, "\t")
			if n, err := strconv.Atoi(pid); ok && err == nil && mine[name] {
				roots = append(roots, n)
			}
		}
	}
	var total int64
	seen := map[int]bool{}
	for len(roots) > 0 {
		pid := roots[len(roots)-1]
		roots = roots[:len(roots)-1]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		total += rss[pid]
		roots = append(roots, children[pid]...)
	}
	return total * 1024
}
