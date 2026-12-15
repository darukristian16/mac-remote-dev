package menu_test

// The Menu bar item without the native menu: what it shows, and what each item does, against a fake
// launchctl, osascript and open, and a stand-in Console on a socket of the test's own.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/local"
	"github.com/darukristian16/mac-remote-dev/internal/menu"
	"github.com/darukristian16/mac-remote-dev/internal/power"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

type console struct {
	mu       sync.Mutex
	usage    sessions.Usage
	offErr   error
	shutdown chan struct{}
}

func (c *console) Hook(string, string, []byte) error { return nil }
func (c *console) Hold(context.Context, string, string, []byte) (sessions.Decision, error) {
	return "", nil
}
func (c *console) Usage(context.Context) sessions.Usage {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.usage
}
func (c *console) run(u sessions.Usage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.usage = u
}
func (c *console) Shutdown(context.Context) error {
	c.shutdown <- struct{}{}
	return c.offErr
}

const (
	consoleLabel = "test.console"
	menuLabel    = "test.console.menu"
)

type host struct {
	app     *menu.App
	fakes   *testkit.Fakes
	console *console
}

// newHost is a Host with the Console on (or not) and running what usage says.
func newHost(t *testing.T, on bool, usage sessions.Usage) host {
	t.Helper()
	f := testkit.NewFakes(t)
	f.Script("launchctl",
		testkit.Rule{Args: []string{"print-disabled"}, Requires: "nologin", Stdout: "\t\t\"" + menuLabel + "\" => disabled\n"},
		testkit.Rule{Args: []string{"print-disabled"}, Stdout: "\t\t\"" + menuLabel + "\" => enabled\n\t\t\"other\" => disabled\n"},
		testkit.Rule{Args: []string{"print", "gui/501/" + consoleLabel}, Requires: "loaded", Stdout: "state = running\n"},
		testkit.Rule{Args: []string{"print"}, Exit: 113},
		testkit.Rule{Args: []string{"disable", "gui/501/" + menuLabel}, Creates: "nologin"},
		testkit.Rule{Args: []string{"enable", "gui/501/" + menuLabel}, Removes: "nologin"},
		testkit.Rule{Args: []string{"bootstrap"}, Creates: "loaded"},
		testkit.Rule{Args: []string{"bootout"}, Removes: "loaded"},
	)
	dir, err := os.MkdirTemp("", "cm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	c := &console{usage: usage, shutdown: make(chan struct{}, 4)}
	if on {
		f.Flag("loaded")
		ln, err := local.Listen(sock)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go func() { _ = local.Serve(ctx, ln, local.Handler(c)) }()
	}
	plist := filepath.Join(dir, "p.plist")
	if err := os.WriteFile(plist, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	agent := &power.Agent{Programs: f.Programs(), UID: 501, Label: consoleLabel, Plist: plist, Socket: sock,
		Wait: time.Second, Leftovers: func(context.Context) error { return nil }}
	return host{app: &menu.App{Console: agent, Label: menuLabel, Programs: f.Programs()}, fakes: f, console: c}
}

func (h host) changes() string {
	var out []string
	for _, c := range h.fakes.Calls("launchctl") {
		if !strings.HasPrefix(c.Args[0], "print") {
			out = append(out, c.Args[0]+" "+c.Args[len(c.Args)-1])
		}
	}
	return strings.Join(out, ", ")
}

// dialogs is the text of every dialog shown: osascript's last two arguments are the words.
func (h host) dialogs() []string {
	var out []string
	for _, c := range h.fakes.Calls("osascript") {
		out = append(out, c.Args[len(c.Args)-2]+" | "+c.Args[len(c.Args)-1])
	}
	return out
}

func two() sessions.Usage {
	at := time.Date(2026, 1, 2, 18, 51, 0, 0, time.Local)
	return sessions.Usage{Memory: 524 << 20, URL: "https://console.tail1234.ts.net", Sessions: []sessions.Session{
		{ID: "aaaaaaaa-0000-4000-8000-000000000000", Project: "/Users/x/dev/app", Started: at},
		{ID: "bbbbbbbb-0000-4000-8000-000000000000", Project: `/Users/x/dev/it's "here"`, Worktree: "console-bbbbbbbb", Started: at},
	}}
}

func TestTheMenuWhileOn(t *testing.T) {
	h := newHost(t, true, two())
	got := menu.Render(h.app.Read(context.Background()))
	want := menu.View{On: true, Status: "On", Usage: "524 MB · 2 Claude sessions · 0 dev servers · 0 Quick commands · 0 Previews",
		Toggle: "Turn Console Off", CanToggle: true, CanOpen: true, AtLogin: true}
	if got != want {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestTheMenuWhileOff(t *testing.T) {
	h := newHost(t, false, sessions.Usage{})
	h.fakes.Flag("nologin")
	got := menu.Render(h.app.Read(context.Background()))
	want := menu.View{Status: "Off", Usage: "Nothing running", Toggle: "Turn Console On", CanToggle: true}
	if got != want {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestTheMenuWhenTheConsoleDoesNotAnswer(t *testing.T) {
	got := menu.Render(menu.State{On: true})
	if got.Status != "On, not answering" || got.Usage != "Usage unknown" || got.CanOpen || got.Toggle != "Turn Console Off" {
		t.Fatalf("%+v", got)
	}
}

func TestUsageCountsOneOfSomethingAsOne(t *testing.T) {
	u := sessions.Usage{Memory: 1536 << 20, Sessions: two().Sessions[:1], DevServers: 1, Previews: 1}
	got := menu.Render(menu.State{On: true, Answering: true, Usage: u})
	if want := "1.5 GB · 1 Claude session · 1 dev server · 0 Quick commands · 1 Preview"; got.Usage != want {
		t.Fatalf("%q", got.Usage)
	}
}

func TestTurningOffAsksOnceAndNamesTheSessions(t *testing.T) {
	h := newHost(t, true, two())
	h.app.Toggle(context.Background())
	d := h.dialogs()
	if len(d) != 1 {
		t.Fatalf("dialogs %q", d)
	}
	for _, s := range []string{"Turn Console off?", "Ends 2 Claude sessions:", "• app, started 6:51 PM", `• it's "here" (worktree console-bbbbbbbb), started 6:51 PM`} {
		if !strings.Contains(d[0], s) {
			t.Errorf("dialog lacks %q:\n%s", s, d[0])
		}
	}
	if len(h.console.shutdown) != 1 || h.changes() != "disable gui/501/test.console, bootout gui/501/test.console" {
		t.Fatalf("shutdowns %d, launchctl %q", len(h.console.shutdown), h.changes())
	}
}

func TestTheDialogsWordsAreArgumentsNotPartOfTheScript(t *testing.T) {
	h := newHost(t, true, two())
	h.app.Toggle(context.Background())
	args := h.fakes.Calls("osascript")[0].Args
	for _, a := range args[:len(args)-2] {
		if strings.Contains(a, "here") {
			t.Fatalf("a Project name is inside the script: %q", a)
		}
	}
}

func TestCancelLeavesTheConsoleOn(t *testing.T) {
	h := newHost(t, true, two())
	h.fakes.Script("osascript", testkit.Rule{Exit: 1, Stderr: "execution error: User canceled. (-128)\n"})
	h.app.Toggle(context.Background())
	if len(h.console.shutdown) != 0 || h.changes() != "" {
		t.Fatalf("shutdowns %d, launchctl %q", len(h.console.shutdown), h.changes())
	}
	if n := len(h.dialogs()); n != 1 {
		t.Fatalf("%d dialogs", n)
	}
}

func TestWithNothingRunningItTurnsOffWithoutAsking(t *testing.T) {
	h := newHost(t, true, sessions.Usage{Memory: 1 << 20})
	h.app.Toggle(context.Background())
	if len(h.dialogs()) != 0 || len(h.console.shutdown) != 1 {
		t.Fatalf("dialogs %q, shutdowns %d", h.dialogs(), len(h.console.shutdown))
	}
}

func TestWithTheConsoleNotAnsweringItStillAsks(t *testing.T) {
	h := newHost(t, false, sessions.Usage{})
	h.fakes.Flag("loaded") // loaded, but nothing listens
	h.app.Toggle(context.Background())
	d := h.dialogs()
	if len(d) != 1 || !strings.Contains(d[0], "not answering") {
		t.Fatalf("dialogs %q", d)
	}
}

func TestAFailureToTurnOffIsShown(t *testing.T) {
	h := newHost(t, true, sessions.Usage{})
	h.console.offErr = errors.New("tmux could not be read")
	h.app.Toggle(context.Background())
	d := h.dialogs()
	if len(d) != 1 || !strings.Contains(d[0], "could not be turned off") || !strings.Contains(d[0], "tmux could not be read") {
		t.Fatalf("dialogs %q", d)
	}
}

func TestTurningOn(t *testing.T) {
	h := newHost(t, false, sessions.Usage{})
	h.app.Toggle(context.Background())
	if got := h.changes(); !strings.HasPrefix(got, "enable gui/501/test.console, bootstrap ") {
		t.Fatalf("launchctl %q", got)
	}
	if len(h.dialogs()) != 0 {
		t.Fatalf("dialogs %q", h.dialogs())
	}
}

func TestOpenConsoleOpensTheAddressTheConsoleGave(t *testing.T) {
	h := newHost(t, true, two())
	h.app.Open(context.Background())
	calls := h.fakes.Calls("open")
	if len(calls) != 1 || strings.Join(calls[0].Args, " ") != "https://console.tail1234.ts.net" {
		t.Fatalf("open %v", calls)
	}
}

func TestOpenConsoleOpensOnlyAWebAddress(t *testing.T) {
	h := newHost(t, true, sessions.Usage{URL: "/Applications/Calculator.app"})
	h.app.Open(context.Background())
	if calls := h.fakes.Calls("open"); len(calls) != 0 {
		t.Fatalf("open %v", calls)
	}
}

func TestStartAtLoginSwitchesTheMenuBarAgentOnly(t *testing.T) {
	h := newHost(t, true, two())
	h.app.ToggleLogin(context.Background())
	if menu.Render(h.app.Read(context.Background())).AtLogin {
		t.Fatal("still checked")
	}
	h.app.ToggleLogin(context.Background())
	if !menu.Render(h.app.Read(context.Background())).AtLogin {
		t.Fatal("not checked again")
	}
	if got := h.changes(); got != "disable gui/501/test.console.menu, enable gui/501/test.console.menu" {
		t.Fatalf("launchctl %q", got)
	}
}

func TestItSaysItIsWorkingOnlyAfterTheOwnerSaidYes(t *testing.T) {
	h := newHost(t, true, two())
	var said []string
	h.app.Working = func(s string) { said = append(said, s) }
	h.fakes.Script("osascript", testkit.Rule{Exit: 1})
	h.app.Toggle(context.Background())
	if len(said) != 0 {
		t.Fatalf("after Cancel: %q", said)
	}
	h.fakes.Script("osascript")
	h.app.Toggle(context.Background())
	if strings.Join(said, ",") != "Turning off…" {
		t.Fatalf("said %q", said)
	}
	off := newHost(t, false, sessions.Usage{})
	off.app.Working = func(s string) { said = []string{s} }
	off.app.Toggle(context.Background())
	if said[0] != "Turning on…" {
		t.Fatalf("said %q", said)
	}
}

// A session started from the Phone while the question is on screen is not ended unnamed.
func TestASessionStartedWhileAskingIsAskedAboutAgain(t *testing.T) {
	one := two()
	one.Sessions = one.Sessions[:1]
	h := newHost(t, true, one)
	h.fakes.Script("osascript", testkit.Rule{DelayMS: 600, Times: 1}, testkit.Rule{Exit: 1})
	go func() {
		for len(h.fakes.Calls("osascript")) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		h.console.run(two())
	}()
	h.app.Toggle(context.Background())
	d := h.dialogs()
	if len(d) != 2 || strings.Contains(d[0], "here") || !strings.Contains(d[1], "here") {
		t.Fatalf("dialogs %q", d)
	}
	if len(h.console.shutdown) != 0 || h.changes() != "" {
		t.Fatalf("turned off although the second answer was Cancel: %q", h.changes())
	}
}

// A session that ended while the question was on screen is no reason to ask again.
func TestASessionThatEndedWhileAskingIsNotAskedAboutAgain(t *testing.T) {
	h := newHost(t, true, two())
	h.fakes.Script("osascript", testkit.Rule{DelayMS: 600})
	go func() {
		for len(h.fakes.Calls("osascript")) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		one := two()
		one.Sessions = one.Sessions[:1]
		h.console.run(one)
	}()
	h.app.Toggle(context.Background())
	if len(h.dialogs()) != 1 || len(h.console.shutdown) != 1 {
		t.Fatalf("dialogs %q, shutdowns %d", h.dialogs(), len(h.console.shutdown))
	}
}

// A Quick command that is running is stopped by turning off: the question says so, even with no
// Claude session to name.
func TestTurningOffNamesRunningQuickCommands(t *testing.T) {
	u := sessions.Usage{Memory: 100 << 20, URL: "https://console.tail1234.ts.net", Quick: 2}
	h := newHost(t, true, u)
	if got := menu.Render(h.app.Read(context.Background())).Usage; got != "100 MB · 0 Claude sessions · 0 dev servers · 2 Quick commands · 0 Previews" {
		t.Errorf("usage %q", got)
	}
	h.app.Toggle(context.Background())
	d := h.dialogs()
	if len(d) != 1 || !strings.Contains(d[0], "Stops 2 running Quick commands.") {
		t.Fatalf("dialogs %q", d)
	}
	if len(h.console.shutdown) != 1 {
		t.Errorf("shutdowns %d", len(h.console.shutdown))
	}
}
