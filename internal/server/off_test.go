package server_test

// Console off and on (ADR 0005): the request on the Host-only socket that ends what the Console
// started, and the launchd steps around it. tmux is real, on the test's own socket; launchctl is a
// fake that answers as the real one does on macOS.

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/local"
	"github.com/darukristian16/mac-remote-dev/internal/power"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

const testLabel = "test.console"

// fakeLaunchd answers as launchctl does: print exits 113 for an agent that is not loaded, bootstrap
// exits 5 for one that is disabled or already loaded, bootout exits 3 for one not loaded, and
// disabling a loaded agent leaves it running.
func fakeLaunchd(f *testkit.Fakes) {
	f.Script("launchctl",
		testkit.Rule{Args: []string{"print"}, Requires: "loaded", Stdout: "\tstate = running\n"},
		testkit.Rule{Args: []string{"print"}, Exit: 113, Stderr: "Bad request.\nCould not find service\n"},
		testkit.Rule{Args: []string{"disable"}, Creates: "disabled"},
		testkit.Rule{Args: []string{"enable"}, Removes: "disabled"},
		testkit.Rule{Args: []string{"bootstrap"}, Requires: "disabled", Exit: 5, Stderr: "Bootstrap failed: 5: Input/output error\n"},
		testkit.Rule{Args: []string{"bootstrap"}, Requires: "loaded", Exit: 5, Stderr: "Bootstrap failed: 5: Input/output error\n"},
		testkit.Rule{Args: []string{"bootstrap"}, Creates: "loaded"},
		testkit.Rule{Args: []string{"bootout"}, Requires: "loaded", Removes: "loaded"},
		testkit.Rule{Args: []string{"bootout"}, Exit: 3, Stderr: "Boot-out failed: 3: No such process\n"},
	)
}

// launchctlSteps is the verbs of the calls that change something, in order.
func launchctlSteps(f *testkit.Fakes) string {
	var out []string
	for _, c := range f.Calls("launchctl") {
		if len(c.Args) > 0 && c.Args[0] != "print" {
			out = append(out, c.Args[0])
		}
	}
	return strings.Join(out, " ")
}

func agent(t *testing.T, c *testkit.Console) *power.Agent {
	t.Helper()
	plist := filepath.Join(t.TempDir(), testLabel+".plist")
	must(t, os.WriteFile(plist, []byte("<plist/>"), 0o644))
	return &power.Agent{Programs: c.Fakes.Programs(), UID: 501, Label: testLabel, Plist: plist,
		Socket: c.HookSocket, Wait: 2 * time.Second,
		Leftovers: func(context.Context) error { t.Error("Leftovers ran with the Console answering"); return nil }}
}

// offHost is a Console with two sessions of its own, on a Host that also has a tmux session of the
// owner's and one named like the Console's but not started by it.
func offHost(t *testing.T) (realHost, *testkit.Console, []sessionView) {
	t.Helper()
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	app := canon(t, filepath.Join(home, "dev/projects/app"))
	var own []sessionView
	for range 2 {
		code, s, msg := startSession(t, c, app, false)
		if code != 200 {
			t.Fatalf("start: %d %s", code, msg)
		}
		own = append(own, s)
	}
	for _, name := range []string{"main", "cs-mine"} {
		must(t, exec.Command(h.tmux, "new-session", "-d", "-s", name, "sleep 600").Run())
	}
	return h, c, own
}

func tmuxNames(t *testing.T, h realHost) string {
	t.Helper()
	l := h.tmuxSessions(t)
	slices.Sort(l)
	return strings.Join(l, " ")
}

func TestOffEndsTheConsolesSessionsAndNoOthers(t *testing.T) {
	h, c, _ := offHost(t)

	must(t, local.Off(context.Background(), c.HookSocket))

	if got := tmuxNames(t, h); got != "cs-mine main" {
		t.Fatalf("tmux sessions left %q, want the owner's two", got)
	}
	l := sessionList(t, c)
	if len(l) != 2 {
		t.Fatalf("board %+v", l)
	}
	for _, s := range l {
		if s.Status != "ended" || !s.Owned {
			t.Errorf("session %s: %+v, want ended and owned (so it offers Resume)", s.ID, s)
		}
	}
}

func TestOffRefusesNewSessions(t *testing.T) {
	_, c, own := offHost(t)
	must(t, local.Off(context.Background(), c.HookSocket))
	code, _, msg := startSession(t, c, own[0].Project, false)
	if code == 200 || !strings.Contains(msg, "turning off") {
		t.Fatalf("start while turning off: %d %q", code, msg)
	}
}

func TestSessionsEndedByOffAreEndedAfterTheConsoleStartsAgain(t *testing.T) {
	h, c, _ := offHost(t)
	must(t, local.Off(context.Background(), c.HookSocket))
	again := testkit.Start(t, testkit.Options{Home: c.Home, Config: c.Config, Shell: "/bin/sh", Programs: h.programs()})
	l := sessionList(t, again)
	if len(l) != 2 || l[0].Status != "ended" || l[1].Status != "ended" || !l[0].Owned || !l[1].Owned {
		t.Fatalf("board after Turn on: %+v", l)
	}
}

func TestStatusNamesWhatTheConsoleIsRunning(t *testing.T) {
	_, c, own := offHost(t)
	st, err := local.GetStatus(context.Background(), c.HookSocket)
	must(t, err)
	if len(st.Sessions) != 2 || st.DevServers != 0 || st.Previews != 0 {
		t.Fatalf("status %+v", st)
	}
	for _, s := range st.Sessions {
		if s.Project != own[0].Project || (s.ID != own[0].ID && s.ID != own[1].ID) {
			t.Errorf("status session %+v", s)
		}
	}
}

func TestStatusAddsUpTheMemoryOfTheConsoleAndItsSessions(t *testing.T) {
	c := testkit.Start(t, testkit.Options{BeforeStart: func(f *testkit.Fakes) {
		f.Script("tmux", testkit.Rule{Args: []string{"-u", "list-panes"}, Stdout: "cs-aaaaaaaa\t200\nmain\t900\n"},
			testkit.Rule{Args: []string{"-u", "list-sessions"}, Stdout: "cs-aaaaaaaa\taaaaaaaa-0000-4000-8000-000000000000\t/p\t\t1\t0\t%1\t/s\n"})
		// pid ppid rss (KiB): the Console, a session's claude and its child, and the owner's shell.
		f.Script("ps", testkit.Rule{Stdout: strconv.Itoa(os.Getpid()) + " 1 1000\n200 1 300\n201 200 20\n900 1 50000\n"})
	}})
	waitFor(t, func() bool { return len(sessionList(t, c)) == 1 })
	st, err := local.GetStatus(context.Background(), c.HookSocket)
	must(t, err)
	if want := int64(1320 * 1024); st.Memory != want {
		t.Fatalf("memory %d, want %d", st.Memory, want)
	}
}

func TestOffAndStatusAreNotServedOnTheTailnet(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	for _, p := range []string{"/off", "/status"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			res := c.Request(t, testkit.Phone, method, p, nil)
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			must(t, err)
			body := string(b)
			if strings.Contains(body, `"devServers"`) || res.StatusCode == http.StatusNoContent {
				t.Errorf("%s %s on the tailnet: %d %s", method, p, res.StatusCode, body)
			}
		}
	}
}

func TestTurnOffDisablesTheAgentThenEndsSessionsThenUnloadsIt(t *testing.T) {
	h, c, _ := offHost(t)
	fakeLaunchd(c.Fakes)
	c.Fakes.Flag("loaded")
	a := agent(t, c)

	must(t, a.Off(context.Background()))

	if got := launchctlSteps(c.Fakes); got != "disable bootout" {
		t.Fatalf("launchctl %q", got)
	}
	for _, call := range c.Fakes.Calls("launchctl") {
		if !strings.Contains(strings.Join(call.Args, " "), "gui/501/"+testLabel) {
			t.Errorf("launchctl %v names another agent or domain", call.Args)
		}
	}
	if got := tmuxNames(t, h); got != "cs-mine main" {
		t.Fatalf("tmux sessions left %q", got)
	}
	if on, err := a.Loaded(context.Background()); err != nil || on {
		t.Fatalf("loaded after off: %v %v", on, err)
	}
}

func TestTurnOnEnablesThenLoadsTheAgent(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	fakeLaunchd(c.Fakes)
	c.Fakes.Flag("disabled") // as Off left it, also after a reboot
	a := agent(t, c)
	if on, err := a.Loaded(context.Background()); err != nil || on {
		t.Fatalf("on before Turn on: %v %v", on, err)
	}

	must(t, a.On(context.Background()))

	if got := launchctlSteps(c.Fakes); got != "enable bootstrap" {
		t.Fatalf("launchctl %q", got)
	}
	bs := c.Fakes.Calls("launchctl")
	var found bool
	for _, call := range bs {
		if len(call.Args) == 3 && call.Args[0] == "bootstrap" && call.Args[1] == "gui/501" && call.Args[2] == a.Plist {
			found = true
		}
	}
	if !found {
		t.Fatalf("bootstrap calls %v", bs)
	}
	if on, err := a.Loaded(context.Background()); err != nil || !on {
		t.Fatalf("on after Turn on: %v %v", on, err)
	}
}

func TestTurnOnWhenAlreadyOnLoadsNothing(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	fakeLaunchd(c.Fakes)
	c.Fakes.Flag("loaded")
	must(t, agent(t, c).On(context.Background()))
	if got := launchctlSteps(c.Fakes); got != "enable" {
		t.Fatalf("launchctl %q", got)
	}
}

func TestTurnOnWithoutAnInstalledAgentSaysHowToInstallIt(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	fakeLaunchd(c.Fakes)
	a := agent(t, c)
	a.Plist += ".missing"
	err := a.On(context.Background())
	if err == nil || !strings.Contains(err.Error(), "setup-host.sh") {
		t.Fatalf("error %v", err)
	}
	if got := launchctlSteps(c.Fakes); got != "" {
		t.Fatalf("launchctl %q", got)
	}
}

// A Console that crashed or hangs at start cannot end its own sessions: Off still does.
func TestTurnOffWithTheConsoleNotAnsweringEndsTheSessionsItself(t *testing.T) {
	h, c, _ := offHost(t)
	fakeLaunchd(c.Fakes)
	a := agent(t, c)
	a.Socket = filepath.Join(t.TempDir(), "no.sock")
	left := sessions.New(sessions.Options{Programs: hostprog.Programs{hostprog.Tmux: h.tmux}, EndWait: time.Second})
	a.Leftovers = left.Shutdown

	must(t, a.Off(context.Background()))

	if got := tmuxNames(t, h); got != "cs-mine main" {
		t.Fatalf("tmux sessions left %q", got)
	}
	if got := launchctlSteps(c.Fakes); got != "disable" {
		t.Fatalf("launchctl %q (it was not loaded, so there is nothing to unload)", got)
	}
}

// If the Console cannot end its sessions it must stay on, and say so, not half turn off.
func TestTurnOffThatCannotEndSessionsLeavesTheConsoleOn(t *testing.T) {
	c := testkit.Start(t, testkit.Options{BeforeStart: func(f *testkit.Fakes) {
		f.Script("tmux", testkit.Rule{Args: []string{"-u", "list-sessions"}, Exit: 1, Stderr: "something else broke\n"})
	}})
	fakeLaunchd(c.Fakes)
	c.Fakes.Flag("loaded")
	err := agent(t, c).Off(context.Background())
	if err == nil || !strings.Contains(err.Error(), "tmux") {
		t.Fatalf("error %v", err)
	}
	if got := launchctlSteps(c.Fakes); got != "disable enable" {
		t.Fatalf("launchctl %q", got)
	}
}

func TestStatusGivesTheConsolesAddress(t *testing.T) {
	s := sessions.New(sessions.Options{Programs: testkit.NewFakes(t).Programs()})
	if u := s.Usage(context.Background()); u.URL != "" {
		t.Fatalf("before joining the tailnet: %q", u.URL)
	}
	s.SetURL("https://console.tail1234.ts.net")
	if u := s.Usage(context.Background()); u.URL != "https://console.tail1234.ts.net" {
		t.Fatalf("%q", u.URL)
	}
}
