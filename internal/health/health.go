// Package health reads how the Host is doing: disk, CPU, memory, uptime and Tailscale. It reaches
// the Host only through the `df`, `top`, `sysctl` and `tailscale` programs, so tests play them with
// fakes. It tells the owner, once, when the disk passes "nearly full" or Tailscale signs out.
package health

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

const (
	// DiskWarnPct is the share of the disk in use above which the disk is "nearly full".
	DiskWarnPct = 85
	// DiskRearmPct is where it must fall back to (or below) before the owner is told again.
	DiskRearmPct = 80
)

// Disk is the volume the owner's home folder is on.
type Disk struct {
	UsedPct int   `json:"used_pct"`
	Free    int64 `json:"free_bytes"`
	Total   int64 `json:"total_bytes"`
}

// Memory is what Activity Monitor calls Memory Used, out of what is installed.
type Memory struct {
	Used  int64 `json:"used_bytes"`
	Total int64 `json:"total_bytes"`
}

// Tailscale is the Host's own Tailscale (not the Console's node). State is Tailscale's BackendState
// ("Running", "Stopped", "NeedsLogin", ...) or "unknown"; SignedIn is "yes", "no" or "unknown".
type Tailscale struct {
	State    string `json:"state"`
	SignedIn string `json:"signed_in"`
}

// Warning is something the owner should look at; Word is how the Host pill says it.
type Warning struct {
	Kind string `json:"kind"`
	Word string `json:"word"`
}

// Snapshot is the Host as last read. A value that could not be read is nil (Tailscale: "unknown").
type Snapshot struct {
	Ready     bool      `json:"ready"`
	Disk      *Disk     `json:"disk"`
	CPU       *int      `json:"cpu_pct"`
	Memory    *Memory   `json:"memory"`
	Boot      time.Time `json:"boot,omitzero"`
	Tailscale Tailscale `json:"tailscale"`
	Warnings  []Warning `json:"warnings"`
}

// Event is something to tell the owner: the disk passing "nearly full" (Kind "disk") or Tailscale
// signing out (Kind "tailscale").
type Event struct {
	Kind    string
	UsedPct int
	Free    int64
}

// Options configure a Watcher.
type Options struct {
	Programs hostprog.Programs
	// Home is where the disk is measured: the volume ~ is on.
	Home     string
	OnChange func()
	OnEvent  func(Event)
	// Poll is how often the Host is read. Default 10s.
	Poll time.Duration
}

// Watcher keeps the Snapshot current.
type Watcher struct {
	o Options

	mu   sync.Mutex
	snap Snapshot
	key  string

	memTotal int64
	boot     time.Time

	failing      map[string]bool
	diskArmed    bool
	diskSeen     bool
	signedBefore string
}

// New returns a Watcher; Run reads the Host.
func New(o Options) *Watcher {
	if o.Poll <= 0 {
		o.Poll = 10 * time.Second
	}
	return &Watcher{o: o, failing: map[string]bool{}, snap: Snapshot{Warnings: []Warning{}, Tailscale: Tailscale{State: "unknown", SignedIn: "unknown"}}}
}

// Snapshot returns the Host as last read.
func (w *Watcher) Snapshot() Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.snap
}

// Run reads the Host now and then every Poll, until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	w.read(ctx)
	t := time.NewTicker(w.o.Poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.read(ctx)
		}
	}
}

func (w *Watcher) read(ctx context.Context) {
	s := Snapshot{Ready: true, Warnings: []Warning{}}
	if w.memTotal == 0 {
		w.memTotal = w.sysctlInt(ctx, "hw.memsize")
	}
	if w.boot.IsZero() {
		w.boot = w.bootTime(ctx)
	}
	s.Boot = w.boot
	s.Disk = w.disk(ctx)
	s.CPU, s.Memory = w.top(ctx)
	s.Tailscale = w.tailscale(ctx)
	// Signed out first: it is the owner's way in that is at risk, and the pill shows the first.
	if s.Tailscale.State == "NeedsLogin" {
		s.Warnings = append(s.Warnings, Warning{"tailscale", "Tailscale signed out"})
	}
	if s.Disk != nil && s.Disk.UsedPct > DiskWarnPct {
		s.Warnings = append(s.Warnings, Warning{"disk", fmt.Sprintf("Disk %d%%", s.Disk.UsedPct)})
	}
	if s.Tailscale.State == "Stopped" {
		s.Warnings = append(s.Warnings, Warning{"tailscale", "Tailscale off"})
	}
	events := w.events(s)
	key := changeKey(s)
	w.mu.Lock()
	changed := key != w.key
	w.snap, w.key = s, key
	w.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if changed && w.o.OnChange != nil {
		w.o.OnChange()
	}
	if w.o.OnEvent != nil {
		for _, e := range events {
			w.o.OnEvent(e)
		}
	}
}

// events is what the owner is told about s, once per crossing. The disk tells when it passes
// DiskWarnPct and again only after it fell to DiskRearmPct; Tailscale tells when it goes from
// signed in to signed out. A Console that starts already over, or already signed out, tells nothing:
// the Host pill says it.
func (w *Watcher) events(s Snapshot) []Event {
	var out []Event
	if d := s.Disk; d != nil {
		switch {
		case !w.diskSeen:
			w.diskSeen, w.diskArmed = true, d.UsedPct <= DiskWarnPct
		case d.UsedPct <= DiskRearmPct:
			w.diskArmed = true
		case d.UsedPct > DiskWarnPct && w.diskArmed:
			w.diskArmed = false
			out = append(out, Event{Kind: "disk", UsedPct: d.UsedPct, Free: d.Free})
		}
	}
	if now := s.Tailscale.SignedIn; now != "unknown" {
		if now == "no" && w.signedBefore == "yes" {
			out = append(out, Event{Kind: "tailscale"})
		}
		w.signedBefore = now
	}
	return out
}

// changeKey is what the page shows, at the precision it shows it: a reading that only wobbles
// does not wake every open page.
func changeKey(s Snapshot) string {
	var b strings.Builder
	if s.Disk != nil {
		fmt.Fprintf(&b, "d%d/%d ", s.Disk.UsedPct, s.Disk.Free>>30)
	}
	if s.CPU != nil {
		fmt.Fprintf(&b, "c%d ", *s.CPU/5)
	}
	if s.Memory != nil {
		fmt.Fprintf(&b, "m%d ", s.Memory.Used>>29)
	}
	fmt.Fprintf(&b, "t%s/%s", s.Tailscale.State, s.Tailscale.SignedIn)
	for _, w := range s.Warnings {
		b.WriteString(" " + w.Word)
	}
	return b.String()
}

// run runs a program. The Tailscale app's command starts its window instead of answering when
// TERM is not set, as under launchd; "dumb" makes it answer.
func (w *Watcher) run(ctx context.Context, name string, args ...string) (string, bool) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := w.o.Programs.RunEnv(runCtx, "", []string{"TERM=dumb"}, name, args...)
	if err != nil || res.ExitCode != 0 {
		// Said once, not at every reading.
		if ctx.Err() == nil && !w.failing[name] {
			log.Printf("health: %s could not be read; its value shows as unknown until it can", name)
		}
		w.failing[name] = true
		return "", false
	}
	delete(w.failing, name)
	return string(res.Stdout), true
}

// disk reads `df -k <home>`: the last line is "<device> <1K blocks> <used> <available> <capacity> ...".
func (w *Watcher) disk(ctx context.Context) *Disk {
	out, ok := w.run(ctx, hostprog.Df, "-k", w.o.Home)
	if !ok {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	f := strings.Fields(lines[len(lines)-1])
	if len(lines) < 2 || len(f) < 4 {
		return nil
	}
	used, e1 := strconv.ParseInt(f[2], 10, 64)
	free, e2 := strconv.ParseInt(f[3], 10, 64)
	if e1 != nil || e2 != nil || used < 0 || free < 0 || used+free == 0 {
		return nil
	}
	return &Disk{UsedPct: int(math.Round(100 * float64(used) / float64(used+free))), Free: free << 10, Total: (used + free) << 10}
}

var (
	cpuLine = regexp.MustCompile(`CPU usage:.*?([\d.]+)% idle`)
	memLine = regexp.MustCompile(`PhysMem: ([\d.]+)([KMGT]) used`)
)

// top reads `top -l 2`: the first sample counts CPU since boot, so the last is the one that counts.
func (w *Watcher) top(ctx context.Context) (*int, *Memory) {
	out, ok := w.run(ctx, hostprog.Top, "-l", "2", "-n", "0", "-s", "1")
	if !ok {
		return nil, nil
	}
	var cpu *int
	if m := cpuLines(out); m != "" {
		if idle, err := strconv.ParseFloat(m, 64); err == nil {
			p := min(100, max(0, int(math.Round(100-idle))))
			cpu = &p
		}
	}
	var mem *Memory
	if m := memLine.FindAllStringSubmatch(out, -1); len(m) > 0 && w.memTotal > 0 {
		last := m[len(m)-1]
		if n, err := strconv.ParseFloat(last[1], 64); err == nil {
			unit := map[string]float64{"K": 1 << 10, "M": 1 << 20, "G": 1 << 30, "T": 1 << 40}[last[2]]
			mem = &Memory{Used: min(w.memTotal, int64(n*unit)), Total: w.memTotal}
		}
	}
	return cpu, mem
}

// cpuLines returns the idle share of the last "CPU usage" line.
func cpuLines(out string) string {
	m := cpuLine.FindAllStringSubmatch(out, -1)
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1][1]
}

func (w *Watcher) sysctlInt(ctx context.Context, name string) int64 {
	out, ok := w.run(ctx, hostprog.Sysctl, "-n", name)
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

var bootSec = regexp.MustCompile(`sec = (\d+)`)

// bootTime reads `sysctl -n kern.boottime`: "{ sec = 1797274879, usec = 316436 } ...".
func (w *Watcher) bootTime(ctx context.Context) time.Time {
	out, ok := w.run(ctx, hostprog.Sysctl, "-n", "kern.boottime")
	if !ok {
		return time.Time{}
	}
	m := bootSec.FindStringSubmatch(out)
	if m == nil {
		return time.Time{}
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

// tailscale reads `tailscale status --json`. It exits 0 in every state (even stopped), so a failing
// or unreadable answer is "unknown", never a warning: the Console cannot tell.
func (w *Watcher) tailscale(ctx context.Context) Tailscale {
	unknown := Tailscale{State: "unknown", SignedIn: "unknown"}
	out, ok := w.run(ctx, hostprog.Tailscale, "status", "--json")
	if !ok {
		return unknown
	}
	var st struct{ BackendState string }
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.BackendState == "" {
		// An answer with exit 0 that is not status (the app's command says so in words when it
		// cannot start): said once, with the first of it, so the log shows why this is unknown.
		if !w.failing["tailscale-text"] {
			w.failing["tailscale-text"] = true
			log.Printf("health: tailscale status did not answer with status: %q", firstRunes(out, 100))
		}
		return unknown
	}
	delete(w.failing, "tailscale-text")
	t := Tailscale{State: st.BackendState, SignedIn: "unknown"}
	switch st.BackendState {
	case "Running", "Starting", "Stopped", "NeedsMachineAuth":
		t.SignedIn = "yes"
	case "NeedsLogin":
		t.SignedIn = "no"
	}
	return t
}

func firstRunes(s string, n int) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > n {
		return string(r[:n]) + "…"
	} else {
		return string(r)
	}
}
