// Package services watches the Host's Docker containers: what each is doing, why it stopped, and the
// owner's Start, Stop and Restart. It reaches Docker only through the `docker` program.
package services

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Status is what a container is doing, as the page shows it.
type Status string

const (
	Running   Status = "running"
	Unhealthy Status = "unhealthy"
	// Crashed: it died without anyone asking it to stop, or it keeps restarting.
	Crashed Status = "crashed"
	// Exited: it ended with a failing code while the Console was not watching, so why is not known.
	Exited  Status = "exited"
	Stopped Status = "stopped"
)

// Service is one container.
type Service struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Group    string `json:"group"`
	Status   Status `json:"status"`
	ExitCode int    `json:"exit_code,omitempty"`
	// Up is set while Docker runs or restarts it: it can be stopped.
	Up bool `json:"up,omitempty"`
	// Since is when it started, or when it ended.
	Since time.Time `json:"since,omitzero"`
	// Port is its first published TCP port on the Host.
	Port int `json:"port,omitempty"`
	// Paused is set while its processes are frozen (`docker pause`).
	Paused bool `json:"paused,omitempty"`
}

// Group is the containers of one Compose project; those of none are in Other.
type Group struct {
	Name     string    `json:"name"`
	Services []Service `json:"services"`
}

// Other is the group of containers in no Compose project.
const Other = "Other"

// Snapshot is the list, or why there is none.
type Snapshot struct {
	Groups []Group `json:"groups"`
	Error  string  `json:"error,omitempty"`
}

// Event is a container that has just become Crashed or Unhealthy.
type Event struct {
	Service
}

// Options configures a Watcher.
type Options struct {
	Docker string
	// State is the file that keeps why each container ended, so a restarted Console knows. Empty: memory.
	State    string
	OnChange func()
	OnEvent  func(Event)
	// Poll is how often the list is read without an event's prompting. Default 15s.
	Poll time.Duration
	// Settle is how long a container must stay well before it can be reported Crashed or Unhealthy
	// again, so a restart loop or a flapping health check is told once. Default 1m.
	Settle time.Duration
	Now    func() time.Time
}

// cause is why one container ended, as seen from Docker's events. It holds for the run that ended at
// Finished.
type cause struct {
	Finished string `json:"finished"`
	Crashed  bool   `json:"crashed"`
}

// Watcher keeps the list current.
type Watcher struct {
	o Options

	mu     sync.Mutex
	snap   Snapshot
	read   bool // the first list has been read: only changes after it are news
	causes map[string]cause
	asked  map[string]bool // told to stop since its last start
	died   map[string]bool // a die was seen since its last start
	signal map[string]string
	fell   map[string]time.Time // when it last died without being asked to, with a failing code
	told   map[string]Status    // the bad status already reported
	bad    map[string]time.Time // when it was last Crashed or Unhealthy
	poke   chan struct{}

	readMu sync.Mutex // one read of the list at a time
}

// New returns a Watcher. Call Run to watch.
func New(o Options) *Watcher {
	if o.Poll <= 0 {
		o.Poll = 15 * time.Second
	}
	if o.Settle <= 0 {
		o.Settle = time.Minute
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	w := &Watcher{o: o, causes: map[string]cause{}, asked: map[string]bool{}, died: map[string]bool{},
		signal: map[string]string{}, fell: map[string]time.Time{}, told: map[string]Status{}, bad: map[string]time.Time{}, poke: make(chan struct{}, 1),
		snap: Snapshot{Groups: []Group{}}}
	if o.State != "" {
		if b, err := os.ReadFile(o.State); err == nil {
			if err := json.Unmarshal(b, &w.causes); err != nil {
				log.Printf("services: %s: %v; starting without it", o.State, err)
				w.causes = map[string]cause{}
			}
		}
	}
	return w
}

// List returns the containers as last read.
func (w *Watcher) List() Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.snap
}

// Run follows Docker's events and reads the list until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	done := make(chan struct{})
	go func() { defer close(done); w.follow(ctx) }()
	t := time.NewTicker(w.o.Poll)
	defer t.Stop()
	for {
		w.refresh(ctx)
		select {
		case <-ctx.Done():
			<-done
			return
		case <-t.C:
		case <-w.poke:
			// A stop is several events: read once they are in.
			select {
			case <-ctx.Done():
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
}

func (w *Watcher) again() {
	select {
	case w.poke <- struct{}{}:
	default:
	}
}

// follow runs `docker events`, starting it again when it ends (Docker not up yet, or restarted).
func (w *Watcher) follow(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		cmd := exec.CommandContext(ctx, w.o.Docker, "events", "--format", "{{json .}}", "--filter", "type=container")
		cmd.WaitDelay = time.Second
		out, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			w.again() // whatever happened while there was no stream
			sc := bufio.NewScanner(out)
			sc.Buffer(make([]byte, 64<<10), 1<<20)
			for sc.Scan() {
				w.heard(sc.Bytes())
			}
			if sc.Err() != nil {
				_ = cmd.Process.Kill() // a line too long to read: start the stream again
			}
			_ = cmd.Wait()
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

// heard takes in one line of `docker events`.
func (w *Watcher) heard(line []byte) {
	var e struct {
		Action string
		Actor  struct {
			ID         string
			Attributes map[string]string
		}
	}
	if json.Unmarshal(line, &e) != nil || e.Actor.ID == "" {
		return
	}
	id := e.Actor.ID
	action, _, _ := strings.Cut(e.Action, ":") // "health_status: unhealthy"
	w.mu.Lock()
	switch action {
	case "start":
		delete(w.asked, id)
		delete(w.died, id)
		delete(w.causes, id)
	case "stop":
		w.asked[id] = true
		delete(w.fell, id)
	case "kill":
		// Only a signal that ends a container is a request to stop: `docker kill -s HUP` reloads it.
		if stops(e.Actor.Attributes["signal"], w.signal[id]) {
			w.asked[id] = true
			delete(w.fell, id)
		}
	case "die":
		w.died[id] = true
		// Kept past the next start: a restart policy has it running again within a tenth of a second.
		if code := e.Actor.Attributes["exitCode"]; !w.asked[id] && code != "" && code != "0" {
			w.fell[id] = w.o.Now()
		}
	case "destroy":
		delete(w.asked, id)
		delete(w.died, id)
		delete(w.causes, id)
		delete(w.told, id)
		delete(w.bad, id)
		delete(w.signal, id)
		delete(w.fell, id)
	case "create", "restart", "health_status", "pause", "unpause", "rename", "update":
	default:
		w.mu.Unlock()
		return // exec_* above all: every health check is several
	}
	w.mu.Unlock()
	w.again()
}

var signals = map[string]string{"SIGHUP": "1", "SIGINT": "2", "SIGQUIT": "3", "SIGKILL": "9", "SIGUSR1": "10", "SIGUSR2": "12", "SIGTERM": "15"}

// stops reports whether signal ends a container whose stop signal is own.
func stops(signal, own string) bool {
	if n, ok := signals[own]; ok {
		own = n
	}
	return signal == "9" || signal == "15" || signal == "2" || (own != "" && signal == own)
}

type inspected struct {
	ID    string `json:"Id"`
	Name  string
	State struct {
		Status     string
		Restarting bool
		ExitCode   int
		StartedAt  time.Time
		FinishedAt string
		Health     *struct{ Status string }
	}
	RestartCount int
	Config       struct {
		Labels     map[string]string
		StopSignal string
	}
	NetworkSettings struct {
		Ports map[string][]struct{ HostPort string }
	}
}

// docker runs one docker command and gives its output; its error is Docker's own first line.
func (w *Watcher) docker(ctx context.Context, timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, w.o.Docker, args...)
	cmd.WaitDelay = time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(errOut.String()), "\n"); line != "" {
			return out.Bytes(), errors.New(strings.TrimPrefix(line, "Error response from daemon: "))
		}
		return out.Bytes(), err
	}
	return out.Bytes(), nil
}

func (w *Watcher) inspect(ctx context.Context) ([]inspected, error) {
	out, err := w.docker(ctx, 20*time.Second, "ps", "-a", "-q", "--no-trunc")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil, nil
	}
	out, err = w.docker(ctx, 20*time.Second, append([]string{"inspect"}, ids...)...)
	// A container removed between the two makes inspect fail, but it still prints the others.
	var l []inspected
	if json.Unmarshal(out, &l) != nil {
		if err == nil {
			err = errors.New("docker inspect gave no list")
		}
		return nil, err
	}
	return l, nil
}

// refresh reads the list, and tells of what changed.
func (w *Watcher) refresh(ctx context.Context) {
	w.readMu.Lock()
	defer w.readMu.Unlock()
	l, err := w.inspect(ctx)
	if ctx.Err() != nil {
		return
	}
	now := w.o.Now()
	w.mu.Lock()
	var news []Event
	next := Snapshot{Groups: []Group{}}
	saved := len(w.causes)
	changedCause := false
	if err != nil {
		next.Error = "Docker is not answering on the Host: " + err.Error()
	} else {
		byGroup := map[string][]Service{}
		// Containers removed while the Console was off leave nothing to remember.
		for id := range w.causes {
			if !slices.ContainsFunc(l, func(c inspected) bool { return c.ID == id }) {
				delete(w.causes, id)
			}
		}
		for _, c := range l {
			x, recorded := w.judge(c, now)
			changedCause = changedCause || recorded
			if x.Status == Crashed || x.Status == Unhealthy {
				w.bad[c.ID] = now
				if w.told[c.ID] != x.Status {
					w.told[c.ID] = x.Status
					if w.read {
						news = append(news, Event{x})
					}
				}
			} else if x.Status == Stopped || now.Sub(w.bad[c.ID]) >= w.o.Settle {
				delete(w.told, c.ID)
			}
			byGroup[x.Group] = append(byGroup[x.Group], x)
		}
		for name, s := range byGroup {
			slices.SortFunc(s, func(a, b Service) int { return strings.Compare(a.Name, b.Name) })
			next.Groups = append(next.Groups, Group{name, s})
		}
		// By name, with the containers of no project last.
		slices.SortFunc(next.Groups, func(a, b Group) int {
			if (a.Name == Other) != (b.Name == Other) {
				if a.Name == Other {
					return 1
				}
				return -1
			}
			return strings.Compare(a.Name, b.Name)
		})
		w.read = true
	}
	before, _ := json.Marshal(w.snap)
	after, _ := json.Marshal(next)
	w.snap = next
	if changedCause || saved != len(w.causes) {
		w.save()
	}
	w.mu.Unlock()
	if !bytes.Equal(before, after) && w.o.OnChange != nil {
		w.o.OnChange()
	}
	if w.o.OnEvent != nil {
		for _, e := range news {
			w.o.OnEvent(e)
		}
	}
}

// restartShows is how long a container that crashed and was restarted at once still shows Crashed.
const restartShows = 10 * time.Second

// judge gives c as the page shows it, and whether why it ended was newly recorded. Called with w.mu held.
func (w *Watcher) judge(c inspected, now time.Time) (x Service, recorded bool) {
	name := strings.TrimPrefix(c.Name, "/")
	x = Service{ID: c.ID, Name: name, Group: Other, Status: Running, Since: c.State.StartedAt}
	if p := c.Config.Labels["com.docker.compose.project"]; p != "" {
		x.Group = p
		if s := c.Config.Labels["com.docker.compose.service"]; s != "" {
			x.Name = s
			if n := c.Config.Labels["com.docker.compose.container-number"]; n != "" && n != "1" {
				x.Name += " " + n
			}
		}
	}
	w.signal[c.ID] = c.Config.StopSignal
	x.Port = port(c)
	x.Up = c.State.Status == "running" || c.State.Status == "restarting" || c.State.Status == "paused"
	switch c.State.Status {
	case "running":
		switch {
		case c.State.Health != nil && c.State.Health.Status == "unhealthy":
			x.Status = Unhealthy
		// It died unasked a moment ago and Docker has already started it again.
		case !w.fell[c.ID].IsZero() && now.Sub(w.fell[c.ID]) < restartShows:
			x.Status = Crashed
		}
	case "restarting":
		x.Status, x.ExitCode = Crashed, c.State.ExitCode
	case "paused", "created", "removing":
		x.Status, x.Paused = Stopped, c.State.Status == "paused"
		if c.State.Status == "created" {
			x.Since = time.Time{}
		}
	default: // exited, dead
		x.ExitCode = c.State.ExitCode
		x.Since, _ = time.Parse(time.RFC3339Nano, c.State.FinishedAt)
		known, ok := w.causes[c.ID]
		if !(ok && known.Finished == c.State.FinishedAt) && w.died[c.ID] {
			known, ok, recorded = cause{c.State.FinishedAt, !w.asked[c.ID] && c.State.ExitCode != 0}, true, true
			w.causes[c.ID] = known
		}
		switch {
		case ok && known.Finished == c.State.FinishedAt && known.Crashed:
			x.Status = Crashed
		case ok && known.Finished == c.State.FinishedAt:
			x.Status = Stopped
		// Not seen ending: 137 and 143 are what a `docker stop` leaves.
		case c.State.ExitCode == 0 || c.State.ExitCode == 137 || c.State.ExitCode == 143:
			x.Status = Stopped
		default:
			x.Status = Exited
		}
	}
	return x, recorded
}

func port(c inspected) int {
	lowest := 0
	for k, binds := range c.NetworkSettings.Ports {
		if !strings.HasSuffix(k, "/tcp") {
			continue
		}
		for _, b := range binds {
			if n, err := strconv.Atoi(b.HostPort); err == nil && (lowest == 0 || n < lowest) {
				lowest = n
			}
		}
	}
	return lowest
}

// save writes why containers ended. Called with w.mu held.
func (w *Watcher) save() {
	if w.o.State == "" {
		return
	}
	b, err := json.Marshal(w.causes)
	if err == nil {
		tmp := w.o.State + ".tmp"
		if err = os.MkdirAll(filepath.Dir(w.o.State), 0o700); err == nil {
			if err = os.WriteFile(tmp, b, 0o600); err == nil {
				err = os.Rename(tmp, w.o.State)
			}
		}
	}
	if err != nil {
		log.Printf("services: %v", err)
	}
}

// Refused is why an action was not done, in words the page can show.
type Refused string

func (r Refused) Error() string { return string(r) }

// ErrUnknown means no container, or group, has that name now.
var ErrUnknown = Refused("That container is no longer there.")

// actionTimeout covers a stop that waits out its grace period, and a group of them.
const actionTimeout = 2 * time.Minute

// Do runs "start", "stop" or "restart" on the container with id. It is finished even if ctx ends: a
// Phone that falls asleep must not leave a restart half done.
func (w *Watcher) Do(ctx context.Context, action, id string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return Refused("That is not something the Console does.")
	}
	if why := w.List().Error; why != "" {
		return Refused(why)
	}
	if !slices.ContainsFunc(w.all(), func(s Service) bool { return s.ID == id }) {
		return ErrUnknown
	}
	return w.act(ctx, action, id)
}

// RestartGroup restarts the group's containers that are up. One that is down is left so: among them
// are one-time jobs, such as a migration, whether they succeeded or failed.
func (w *Watcher) RestartGroup(ctx context.Context, group string) error {
	if why := w.List().Error; why != "" {
		return Refused(why)
	}
	if group == Other {
		return Refused("Containers of no Compose project are restarted one at a time.")
	}
	var ids []string
	for _, s := range w.all() {
		if s.Group == group && s.Up {
			ids = append(ids, s.ID)
		}
	}
	if len(ids) == 0 {
		return Refused("Nothing in that group is running.")
	}
	return w.act(ctx, "restart", ids...)
}

func (w *Watcher) all() []Service {
	var out []Service
	for _, g := range w.List().Groups {
		out = append(out, g.Services...)
	}
	return out
}

func (w *Watcher) act(ctx context.Context, action string, ids ...string) error {
	ctx = context.WithoutCancel(ctx)
	var up []string // running before the action: only these can be taken down by it
	for _, s := range w.all() {
		if s.Up && slices.Contains(ids, s.ID) {
			up = append(up, s.ID)
		}
	}
	if action != "start" {
		w.mu.Lock()
		for _, id := range ids {
			w.asked[id] = true // before Docker's events say so
		}
		w.mu.Unlock()
	}
	_, err := w.docker(ctx, actionTimeout, append([]string{action}, ids...)...)
	w.mu.Lock()
	switch {
	case err == nil:
		for _, id := range ids {
			delete(w.fell, id) // the owner has dealt with a crash still showing
		}
	case action != "start":
		// What it took down it did not mean to leave down: that is no requested stop.
		for _, id := range up {
			delete(w.asked, id)
			delete(w.causes, id)
		}
	}
	w.mu.Unlock()
	w.refresh(ctx)
	if err != nil {
		return Refused(fmt.Sprintf("Docker could not %s it: %v", action, err))
	}
	return nil
}
