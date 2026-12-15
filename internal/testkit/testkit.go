// Package testkit is the API-seam test harness: it runs the Console's handler in process, without
// tsnet, with external programs replaced by fakes that record their arguments and play scripts.
//
//	c := testkit.Start(t, testkit.Options{})
//	c.Fakes.Script("docker", testkit.Rule{Args: []string{"ps"}, Stdout: "..."})
//	res := c.Get(t, testkit.Phone, "/api/host")
//	c.Fakes.Calls("docker") // [][]string of every argument list docker received
package testkit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/caller"
	"github.com/darukristian16/mac-remote-dev/internal/config"
	"github.com/darukristian16/mac-remote-dev/internal/health"
	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/inbox"
	"github.com/darukristian16/mac-remote-dev/internal/local"
	"github.com/darukristian16/mac-remote-dev/internal/projects"
	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/quick"
	"github.com/darukristian16/mac-remote-dev/internal/server"
	"github.com/darukristian16/mac-remote-dev/internal/services"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
	"github.com/darukristian16/mac-remote-dev/internal/testkit/pushfake"
	"github.com/darukristian16/mac-remote-dev/internal/transcripts"
)

// Devices the harness knows. Laptop and Phone are on the allow-list; Stranger is a tailnet device
// that is not. NoDevice is a request the resolver cannot place.
const (
	Laptop   = "laptop"
	Phone    = "phone"
	Stranger = "stranger"
	NoDevice = ""
)

// DeviceHeader carries the calling device from the test client to the injected resolver.
// It exists only in this harness; production resolves the device through tsnet.
const DeviceHeader = "X-Testkit-Device"

// Resolver reads the device from DeviceHeader.
var Resolver = caller.ResolverFunc(func(r *http.Request) (caller.Device, error) {
	n := r.Header.Get(DeviceHeader)
	if n == "" {
		return caller.Device{}, caller.ErrUnknown
	}
	return caller.Device{Name: n}, nil
})

// Options adjusts the Console under test.
type Options struct {
	SPA       fs.FS         // default: a tiny index.html plus one asset
	Heartbeat time.Duration // default: 50ms
	// Home is the owner's home folder (~); default: a new temporary folder. Pass the same Home and
	// Config to a second Start to see what survives a restart.
	Home string
	// Boot is when the Host last started (sessions heard of before it are Ended); default: the Host's.
	Boot func() time.Time
	// Config is the central config file; default: config.json in a temporary folder outside Home.
	Config string
	// Shell is the owner's shell that Claude sessions are run with; default /bin/zsh.
	Shell string
	// BeforeStart scripts the fakes before the Console first looks at the Host.
	BeforeStart func(*Fakes)
	// Programs replaces the fakes for some programs (for example a real tmux on its own socket).
	Programs hostprog.Programs
	// StartCheck is how long a new Claude session must stay up to count as started; default 300ms.
	StartCheck time.Duration
	// Uploads is the folder uploads land in; default: a new temporary folder.
	Uploads string
	// Poll is how often the Console reads the Host's tmux sessions; default 20ms. A long one shows
	// what the Console knows without a poll's help.
	Poll time.Duration
	// Services watches the fake docker's containers.
	Services bool
	// Quick runs Quick commands, on the Programs (use a real tmux on its own socket for them to run).
	Quick bool
	// QuickShell is the shell runs use; default /bin/zsh.
	QuickShell string
	// Inbox keeps Home's items from the Services, Health and Quick commands that are on.
	Inbox bool
	// Health watches the fake df, top, sysctl and tailscale.
	Health bool
	// Push turns notifications on, sent to this stand-in push service.
	Push *pushfake.Service
}

// Console is a running in-process Console.
type Console struct {
	URL    string
	Fakes  *Fakes
	Home   string
	Config string
	// HookSocket is the Console's Host-only socket, which `console hook` sends hook events to.
	HookSocket string
	// Uploads is the folder files sent to sessions land in.
	Uploads string
	// Sessions is the Console's supervisor, to answer a waiting prompt with.
	Sessions *sessions.Supervisor
	// StopSocket stops the Host-only socket, dropping any hook still waiting on it.
	StopSocket func()
	srv        *httptest.Server
}

// Start runs the handler on an httptest server with every external program replaced by a fake.
func Start(t testing.TB, o Options) *Console {
	t.Helper()
	fk := NewFakes(t)
	if o.SPA == nil {
		o.SPA = fstest.MapFS{
			"index.html":    {Data: []byte("<!DOCTYPE html><title>Console</title>")},
			"assets/app.js": {Data: []byte("console.log(1)")},
		}
	}
	if o.Heartbeat == 0 {
		o.Heartbeat = 50 * time.Millisecond
	}
	if o.Home == "" {
		o.Home = t.TempDir()
	}
	if o.Config == "" {
		o.Config = filepath.Join(t.TempDir(), "config.json")
	}
	ps, err := projects.New(o.Home, config.Open(o.Config))
	if err != nil {
		t.Fatal(err)
	}
	if o.BeforeStart != nil {
		o.BeforeStart(fk)
	}
	if o.Shell == "" {
		o.Shell = "/bin/zsh"
	}
	if o.StartCheck == 0 {
		o.StartCheck = 300 * time.Millisecond
	}
	if o.Uploads == "" {
		o.Uploads = t.TempDir()
	}
	if o.Poll == 0 {
		o.Poll = 20 * time.Millisecond
	}
	progs := fk.Programs()
	for k, v := range o.Programs {
		progs[k] = v
	}
	hub := server.NewHub()
	ctx, cancel := context.WithCancel(context.Background())
	var pusher *push.Service
	var onEvent func(sessions.Event)
	var notices *server.Notices
	if o.Push != nil {
		if pusher, err = push.Open(filepath.Join(filepath.Dir(o.Config), "push.json")); err != nil {
			t.Fatal(err)
		}
		pusher.Client, pusher.Allowed = o.Push.Client(), o.Push.Allowed
		notices = server.NewNotices(ctx, pusher, o.Home)
		onEvent = notices.Session
	}
	var ib *inbox.Inbox
	if o.Inbox {
		ib = inbox.Open(filepath.Join(filepath.Dir(o.Config), "inbox.json"), func() { hub.Notify("inbox") })
	}
	var sw *services.Watcher
	if o.Services {
		so := services.Options{Docker: progs[hostprog.Docker], State: filepath.Join(filepath.Dir(o.Config), "services.json"),
			Poll: 100 * time.Millisecond, OnChange: func() {
				hub.Notify("services")
				if ib != nil {
					ib.SyncServices(sw.List())
				}
			}}
		if notices != nil {
			so.OnEvent = notices.Service
		}
		sw = services.New(so)
		swDone := make(chan struct{})
		go func() { sw.Run(ctx); close(swDone) }()
		t.Cleanup(func() { cancel(); <-swDone })
	}
	var hw *health.Watcher
	if o.Health {
		ho := health.Options{Programs: progs, Home: o.Home, Poll: 50 * time.Millisecond, OnChange: func() {
			hub.Notify("health")
			if ib != nil {
				ib.SyncHealth(hw.Snapshot())
			}
		}}
		if notices != nil {
			ho.OnEvent = notices.Host
		}
		hw = health.New(ho)
		hwDone := make(chan struct{})
		go func() { hw.Run(ctx); close(hwDone) }()
		t.Cleanup(func() { cancel(); <-hwDone })
	}
	var qs *quick.Service
	if o.Quick {
		qo := quick.Options{Programs: progs, Store: ps.Store(), Shell: o.QuickShell, Dir: filepath.Join(filepath.Dir(o.Config), "runs"),
			State: filepath.Join(filepath.Dir(o.Config), "runs.json"), Poll: 50 * time.Millisecond, OnChange: func() { hub.Notify("runs") }}
		qo.OnEvent = func(r quick.Run) {
			if ib != nil {
				ib.RunFinished(r, qs.LastLine(r.ID))
			}
			if notices != nil {
				notices.Run(r)
			}
		}
		qs = quick.New(qo)
		qsDone := make(chan struct{})
		go func() { qs.Run(ctx); close(qsDone) }()
		t.Cleanup(func() { cancel(); <-qsDone })
	}
	ss := sessions.New(sessions.Options{OnEvent: onEvent, Programs: progs, Shell: o.Shell, Poll: o.Poll,
		Board: filepath.Join(filepath.Dir(o.Config), "sessions.json"), Boot: o.Boot,
		StartCheck: o.StartCheck, EndWait: time.Second, OnChange: func() { hub.Notify("sessions") },
		ProjectOf: ps.Of, Uploads: o.Uploads, Home: o.Home})
	done := make(chan struct{})
	go func() { ss.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	// A short folder: macOS limits a socket path to 104 bytes.
	sockDir, err := os.MkdirTemp("", "cs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "console.sock")
	ln, err := local.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	sockCtx, stopSocket := context.WithCancel(ctx)
	sockDone := make(chan struct{})
	go func() { _ = local.Serve(sockCtx, ln, local.Handler(local.Combine(ss, qs))); close(sockDone) }()
	h := server.New(server.Config{
		Resolver: Resolver, Allow: []string{Laptop, Phone}, Programs: progs,
		SPA: o.SPA, HostName: "test-host", Version: "test", Heartbeat: o.Heartbeat, Projects: ps, Sessions: ss, Hub: hub, Push: pusher, Services: sw, Health: hw, Quick: qs, Inbox: ib,
		Transcripts: transcripts.New(filepath.Join(o.Home, ".claude", "projects")),
	})
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return &Console{URL: s.URL, Fakes: fk, Home: o.Home, Config: o.Config, HookSocket: sock, Uploads: o.Uploads, Sessions: ss,
		StopSocket: func() { stopSocket(); <-sockDone }, srv: s}
}

// Request sends a request as the given device.
func (c *Console) Request(t testing.TB, device, method, path string, body io.Reader) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, c.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if device != NoDevice {
		req.Header.Set(DeviceHeader, device)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// Post sends a JSON body as the given device.
func (c *Console) Post(t testing.TB, device, path string, body any) *http.Response {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, c.URL+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if device != NoDevice {
		req.Header.Set(DeviceHeader, device)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// Get sends a GET as the given device.
func (c *Console) Get(t testing.TB, device, path string) *http.Response {
	t.Helper()
	return c.Request(t, device, http.MethodGet, path, nil)
}

// JSON decodes a response body into v and closes it.
func JSON(t testing.TB, res *http.Response, v any) {
	t.Helper()
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatalf("decode %s: %v", res.Request.URL.Path, err)
	}
}

// Event is one server-sent event.
type Event struct {
	Name string
	Data string
}

// ReadEvents reads n events from an SSE response, failing after timeout.
func ReadEvents(t testing.TB, res *http.Response, n int, timeout time.Duration) []Event {
	t.Helper()
	out := make(chan []Event, 1)
	go func() {
		var evs []Event
		var cur Event
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if cur.Name != "" || cur.Data != "" {
					evs = append(evs, cur)
					cur = Event{}
					if len(evs) == n {
						out <- evs
						return
					}
				}
			case len(line) > 6 && line[:6] == "event:":
				cur.Name = trim(line[6:])
			case len(line) > 5 && line[:5] == "data:":
				cur.Data = trim(line[5:])
			}
		}
		out <- evs
	}()
	select {
	case evs := <-out:
		if len(evs) < n {
			t.Fatalf("stream ended after %d of %d events", len(evs), n)
		}
		return evs
	case <-time.After(timeout):
		t.Fatalf("no %d events within %s", n, timeout)
		return nil
	}
}

func trim(s string) string {
	if len(s) > 0 && s[0] == ' ' {
		return s[1:]
	}
	return s
}

// ---------------------------------------------------------------------------------------------
// Fakes

// Rule is one scripted result of a fake program; see cmd/fakeprog.
type Rule struct {
	Args     []string `json:"args,omitempty"`
	Stdout   string   `json:"stdout,omitempty"`
	Stderr   string   `json:"stderr,omitempty"`
	Exit     int      `json:"exit,omitempty"`
	DelayMS  int      `json:"delay_ms,omitempty"`
	Times    int      `json:"times,omitempty"`
	Requires string   `json:"requires,omitempty"` // play only while this flag is set
	Creates  string   `json:"creates,omitempty"`  // set this flag when played
	Removes  string   `json:"removes,omitempty"`  // clear this flag when played
	Follow   string   `json:"follow,omitempty"`   // keep printing what is appended to this file in the fakes folder
}

// Fakes is a folder holding one fake per external program.
type Fakes struct {
	Dir string
	t   testing.TB
}

var (
	buildOnce sync.Once
	fakeBin   string
	buildErr  error
)

// FakeprogBinary builds cmd/fakeprog once per test binary and returns its path.
func FakeprogBinary(t testing.TB) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "fakeprog-")
		if err != nil {
			buildErr = err
			return
		}
		fakeBin = filepath.Join(dir, "fakeprog")
		out, err := exec.Command("go", "build", "-o", fakeBin, "github.com/darukristian16/mac-remote-dev/cmd/fakeprog").CombinedOutput()
		if err != nil {
			buildErr = &buildError{err: err, out: string(out)}
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return fakeBin
}

var (
	consoleOnce sync.Once
	consoleBin  string
	consoleErr  error
)

// ConsoleBinary builds cmd/console once per test binary and returns its path.
func ConsoleBinary(t testing.TB) string {
	t.Helper()
	consoleOnce.Do(func() {
		dir, err := os.MkdirTemp("", "console-")
		if err != nil {
			consoleErr = err
			return
		}
		consoleBin = filepath.Join(dir, "console")
		out, err := exec.Command("go", "build", "-o", consoleBin, "github.com/darukristian16/mac-remote-dev/cmd/console").CombinedOutput()
		if err != nil {
			consoleErr = &buildError{err: err, out: string(out)}
		}
	})
	if consoleErr != nil {
		t.Fatal(consoleErr)
	}
	return consoleBin
}

type buildError struct {
	err error
	out string
}

func (e *buildError) Error() string { return "build fakeprog: " + e.err.Error() + "\n" + e.out }

// NewFakes creates a fresh folder with a fake for every program in hostprog.All.
func NewFakes(t testing.TB) *Fakes {
	t.Helper()
	bin := FakeprogBinary(t)
	dir := t.TempDir()
	for _, n := range hostprog.All {
		if err := os.Symlink(bin, filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	return &Fakes{Dir: dir, t: t}
}

// Programs configures every program to its fake.
func (f *Fakes) Programs() hostprog.Programs { return hostprog.InDir(f.Dir) }

// Script sets the rules a fake plays, replacing earlier ones and their use counts.
func (f *Fakes) Script(name string, rules ...Rule) {
	f.t.Helper()
	b, _ := json.Marshal(rules)
	if err := os.WriteFile(filepath.Join(f.Dir, name+".script.json"), b, 0o644); err != nil {
		f.t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(f.Dir, name+".uses.json"))
}

// Flag sets a flag that rules can require (see Rule.Requires), as if a rule had created it.
func (f *Fakes) Flag(name string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.Dir, name+".flag"), nil, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// Call is one recorded run of a fake.
type Call struct {
	Args []string `json:"args"`
	Dir  string   `json:"dir"`
}

// Calls returns every run of a fake, oldest first.
func (f *Fakes) Calls(name string) []Call {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.Dir, name+".calls.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	var calls []Call
	dec := json.NewDecoder(bytes.NewReader(b))
	for dec.More() {
		var c Call
		if err := dec.Decode(&c); err != nil {
			f.t.Fatal(err)
		}
		calls = append(calls, c)
	}
	return calls
}
