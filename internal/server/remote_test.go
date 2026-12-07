package server_test

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

type rcStatus struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
	URL    string `json:"url"`
}

type rcProject struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Git   bool     `json:"git"`
	Spawn string   `json:"spawn"`
	RC    rcStatus `json:"rc"`
}

type rcList struct {
	Projects []rcProject `json:"projects"`
	Error    string      `json:"error"`
}

func (l rcList) find(name string) rcProject {
	for _, p := range l.Projects {
		if p.Name == name {
			return p
		}
	}
	return rcProject{}
}

// rcConsole is a Console with one repo, ~/dev/projects/app, whose first poll of tmux has happened,
// so scripts set afterwards are not taken for windows an earlier Console left.
func rcConsole(t *testing.T) (*testkit.Console, string) {
	t.Helper()
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git", "notes")
	c := testkit.Start(t, testkit.Options{Home: home})
	waitFor(t, "the first poll of tmux", func() bool { return len(tmuxCalls(c, "list-windows")) > 0 })
	id, err := filepath.EvalSymlinks(filepath.Join(home, "dev/projects/app"))
	must(t, err)
	return c, id
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// tmuxCalls returns the tmux calls of one subcommand, without the leading -u every call carries.
func tmuxCalls(c *testkit.Console, sub string) [][]string {
	var out [][]string
	for _, call := range c.Fakes.Calls("tmux") {
		args := call.Args
		if len(args) == 0 || args[0] != "-u" {
			panic(fmt.Sprintf("tmux called without -u: %q", args))
		}
		args = args[1:]
		if len(args) > 0 && args[0] == sub {
			out = append(out, args)
		}
	}
	return out
}

func rcPost(t *testing.T, c *testkit.Console, path string, body any) (rcList, int) {
	t.Helper()
	var l rcList
	res := c.Post(t, testkit.Phone, path, body)
	testkit.JSON(t, res, &l)
	return l, res.StatusCode
}

func rcGet(t *testing.T, c *testkit.Console) rcList {
	t.Helper()
	var l rcList
	testkit.JSON(t, c.Get(t, testkit.Phone, "/api/projects"), &l)
	return l
}

func waitState(t *testing.T, c *testkit.Console, name, state string) rcProject {
	t.Helper()
	var p rcProject
	waitFor(t, name+" "+state, func() bool { p = rcGet(t, c).find(name); return p.RC.State == state })
	return p
}

// start plays a tmux whose window @7 exists from new-window until kill-window, listed with the given
// dead flag and exit status and showing screen, and switches Remote Control on for id.
func start(t *testing.T, c *testkit.Console, id, dead, status, screen string) (rcList, int) {
	t.Helper()
	scriptTmux(c, id, dead, status, screen)
	return rcPost(t, c, "/api/remote-control/start", map[string]string{"path": id})
}

// scriptTmux plays a tmux whose Console session exists and whose window @7 exists from new-window
// until kill-window: listed with the given dead flag and exit status, showing screen.
func scriptTmux(c *testkit.Console, id, dead, status, screen string) {
	c.Fakes.Script("tmux",
		testkit.Rule{Args: []string{"-u", "new-window"}, Stdout: "@7\n", Creates: "w7"},
		testkit.Rule{Args: []string{"-u", "kill-window"}, Removes: "w7"},
		testkit.Rule{Args: []string{"-u", "list-windows"}, Requires: "w7", Stdout: "@7\t" + id + "\t" + dead + "\t" + status + "\n"},
		testkit.Rule{Args: []string{"-u", "capture-pane"}, Stdout: screen},
	)
}

func TestRemoteControlStartsInATmuxWindowWithTheOwnersShell(t *testing.T) {
	c, id := rcConsole(t)
	l, code := start(t, c, id, "0", "", "Remote Control is connecting…\n")
	if code != http.StatusOK || l.find("app").RC.State != "starting" {
		t.Fatalf("start: %d %+v", code, l)
	}
	nw := tmuxCalls(c, "new-window")
	if len(nw) != 1 || !slices.Contains(nw[0], "-c") || nw[0][slices.Index(nw[0], "-c")+1] != id || !slices.Contains(nw[0], "=console:") {
		t.Fatalf("new-window: %q", nw)
	}
	if got := tmuxCalls(c, "set-option"); len(got) != 2 ||
		!slices.Equal(got[0], []string{"set-option", "-w", "-t", "@7", "remain-on-exit", "on"}) ||
		!slices.Equal(got[1], []string{"set-option", "-w", "-t", "@7", "@console-rc", id}) {
		t.Fatalf("set-option: %q", got)
	}
	rp := tmuxCalls(c, "respawn-pane")
	claude := filepath.Join(c.Fakes.Dir, "claude")
	want := []string{"respawn-pane", "-k", "-t", "@7", "-c", id, "/bin/zsh", "-i", "-l", "-c", "exec '" + claude + "' remote-control --spawn same-dir"}
	if len(rp) != 1 || !slices.Equal(rp[0], want) {
		t.Fatalf("respawn-pane:\n got %q\nwant %q", rp, want)
	}

	p := waitState(t, c, "app", "running")
	if p.RC.URL != "https://claude.ai/code" {
		t.Errorf("url %q", p.RC.URL)
	}

	// Starting again while running opens no second window.
	rcPost(t, c, "/api/remote-control/start", map[string]string{"path": id})
	if n := len(tmuxCalls(c, "new-window")); n != 1 {
		t.Errorf("second start opened %d windows", n)
	}
}

func TestRemoteControlUsesTheLinkItPrints(t *testing.T) {
	c, id := rcConsole(t)
	// As Remote Control prints it once connected (the environment id is made up).
	start(t, c, id, "0", "", "\x1b[32m✓\x1b[0m Connected · app · main\r\n    Capacity: 1/32\r\n\r\nContinue coding in the Claude mobile app or \x1b[2mhttps://claude.ai/code?environment=env_01TESTabc\x1b[0m\r\n")
	if p := waitState(t, c, "app", "running"); p.RC.URL != "https://claude.ai/code?environment=env_01TESTabc" {
		t.Errorf("url %q", p.RC.URL)
	}
}

func TestRemoteControlStopClosesItsWindow(t *testing.T) {
	c, id := rcConsole(t)
	start(t, c, id, "0", "", "")
	waitState(t, c, "app", "running")

	l, code := rcPost(t, c, "/api/remote-control/stop", map[string]string{"path": id})
	if code != http.StatusOK || l.find("app").RC.State != "stopped" {
		t.Fatalf("stop: %d %+v", code, l)
	}
	if kw := tmuxCalls(c, "kill-window"); len(kw) != 1 || !slices.Equal(kw[0], []string{"kill-window", "-t", "@7"}) {
		t.Fatalf("kill-window: %q", kw)
	}
}

func TestRemoteControlThatExitsAtOnceShowsWhy(t *testing.T) {
	c, id := rcConsole(t)
	start(t, c, id, "1", "1", "\nError: You must be logged in to use Remote Control.\nRun claude and /login first.\n\nPane is dead (status 1, Mon Dec  7 14:52:02 2026)\n")

	p := waitState(t, c, "app", "failed")
	if p.RC.Reason != "Error: You must be logged in to use Remote Control.\nRun claude and /login first." {
		t.Errorf("reason %q", p.RC.Reason)
	}
	waitFor(t, "the dead window to be closed", func() bool { return len(tmuxCalls(c, "kill-window")) == 1 })

	// Switching it off clears the failure.
	l, _ := rcPost(t, c, "/api/remote-control/stop", map[string]string{"path": id})
	if l.find("app").RC.State != "stopped" {
		t.Errorf("after stop: %+v", l.find("app").RC)
	}
}

func TestRemoteControlWaitingOnAQuestionFails(t *testing.T) {
	for _, tc := range []struct{ screen, want string }{
		{"Quick safety check\nTrust /Users/me/dev/projects/app? [y/N] ", "has not been trusted yet"},
		{"\x1b[1G\x1b[0JEnable Remote Control? (y/n) \x1b[30G", "has not been enabled on the Host yet"},
		{"Spawn mode for this project:\n  [1] same-dir\n  [2] worktree\n\nChoose [1/2] (default: 1): ", "waiting for an answer: “Choose [1/2] (default: 1):”"},
	} {
		c, id := rcConsole(t)
		start(t, c, id, "0", "", tc.screen)
		p := waitState(t, c, "app", "failed")
		if !strings.Contains(p.RC.Reason, tc.want) {
			t.Errorf("%q: reason %q", tc.screen, p.RC.Reason)
		}
		if len(tmuxCalls(c, "kill-window")) != 1 {
			t.Errorf("%q: the waiting window was not closed", tc.screen)
		}
	}
}

func TestSpawnModeIsKeptAndPassedToRemoteControl(t *testing.T) {
	c, id := rcConsole(t)
	l, code := rcPost(t, c, "/api/projects/spawn", map[string]string{"path": id, "mode": "worktree"})
	if code != http.StatusOK || l.find("app").Spawn != "worktree" || !l.find("app").Git {
		t.Fatalf("spawn: %d %+v", code, l)
	}
	start(t, c, id, "0", "", "")
	rp := tmuxCalls(c, "respawn-pane")
	if len(rp) != 1 || !strings.HasSuffix(rp[0][len(rp[0])-1], "remote-control --spawn worktree") {
		t.Fatalf("respawn-pane: %q", rp)
	}

	// It survives a restart.
	c2 := testkit.Start(t, testkit.Options{Home: c.Home, Config: c.Config})
	if p := rcGet(t, c2).find("app"); p.Spawn != "worktree" {
		t.Errorf("after restart: %+v", p)
	}

	// Back to the same folder.
	if l, _ := rcPost(t, c, "/api/projects/spawn", map[string]string{"path": id, "mode": "same-dir"}); l.find("app").Spawn != "same-dir" {
		t.Errorf("same-dir: %+v", l.find("app"))
	}
}

func TestSpawnModeRefusals(t *testing.T) {
	c, _ := rcConsole(t)
	notes, err := filepath.EvalSymlinks(filepath.Join(c.Home, "notes"))
	must(t, err)
	rcPost(t, c, "/api/projects", map[string]string{"path": "~/notes"})
	for _, tc := range []struct {
		body map[string]string
		code int
		want string
	}{
		{map[string]string{"path": notes, "mode": "worktree"}, 400, "is not a git repo"},
		{map[string]string{"path": notes, "mode": "elsewhere"}, 400, "Choose same-dir or worktree."},
		{map[string]string{"path": "/nowhere", "mode": "same-dir"}, 404, "is not a Project"},
	} {
		l, code := rcPost(t, c, "/api/projects/spawn", tc.body)
		if code != tc.code || !strings.Contains(l.Error, tc.want) {
			t.Errorf("%v: %d %q", tc.body, code, l.Error)
		}
	}
	if _, code := rcPost(t, c, "/api/remote-control/start", map[string]string{"path": "/nowhere"}); code != 404 {
		t.Errorf("start of a non-Project: %d", code)
	}
}

func TestRemoteControlStartsTheConsoleSessionWhenMissing(t *testing.T) {
	c, id := rcConsole(t)
	c.Fakes.Script("tmux",
		testkit.Rule{Args: []string{"-u", "has-session"}, Exit: 1, Stderr: "can't find session: console"},
		testkit.Rule{Args: []string{"-u", "new-window"}, Stdout: "@3\n"},
	)
	rcPost(t, c, "/api/remote-control/start", map[string]string{"path": id})
	ns := tmuxCalls(c, "new-session")
	if len(ns) != 1 || !slices.Equal(ns[0], []string{"new-session", "-d", "-s", "console", "-c", c.Home}) {
		// c.Home may be a symlink (macOS /var → /private/var); the session starts in its canonical form.
		home, _ := filepath.EvalSymlinks(c.Home)
		if len(ns) != 1 || !slices.Equal(ns[0], []string{"new-session", "-d", "-s", "console", "-c", home}) {
			t.Fatalf("new-session: %q", ns)
		}
	}
}

func TestRemoteControlFromAnEarlierConsoleIsTakenOver(t *testing.T) {
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	id, err := filepath.EvalSymlinks(filepath.Join(home, "dev/projects/app"))
	must(t, err)
	c := testkit.Start(t, testkit.Options{Home: home, BeforeStart: func(f *testkit.Fakes) {
		// @4 is a dead window for the same folder (a second server that refused to start), kept until
		// it is killed; @5 is the owner's own window (no tag).
		f.Flag("w4")
		f.Script("tmux",
			testkit.Rule{Args: []string{"-u", "kill-window", "-t", "@4"}, Removes: "w4"},
			testkit.Rule{Args: []string{"-u", "list-windows"}, Requires: "w4", Stdout: "@2\t" + id + "\t0\t\n@4\t" + id + "\t1\t69\n@5\t\t0\t\n"},
			testkit.Rule{Args: []string{"-u", "list-windows"}, Stdout: "@2\t" + id + "\t0\t\n@5\t\t0\t\n"},
		)
	}})
	waitState(t, c, "app", "running")
	if n := len(tmuxCalls(c, "new-window")); n != 0 {
		t.Errorf("opened %d windows", n)
	}
	// The dead window left behind is closed; the owner's own window (no tag) is left alone.
	if kw := tmuxCalls(c, "kill-window"); len(kw) != 1 || kw[0][2] != "@4" {
		t.Errorf("kill-window: %q", kw)
	}
}

func TestRemoteControlChangesAreStreamed(t *testing.T) {
	c, id := rcConsole(t)
	res := c.Get(t, testkit.Laptop, "/api/events")
	defer res.Body.Close()
	testkit.ReadEvents(t, res, 1, 2*time.Second) // hello
	start(t, c, id, "0", "", "")
	for _, ev := range testkit.ReadEvents(t, res, 10, 3*time.Second) {
		if ev.Name == "projects" {
			return
		}
	}
	t.Fatal("no projects event among the next 10")
}

func TestAQuestionAfterItCountedAsRunningStillFails(t *testing.T) {
	c, id := rcConsole(t)
	start(t, c, id, "0", "", "")
	waitState(t, c, "app", "running")

	// A slow login shell: the question appears only after ReadyAfter.
	scriptTmux(c, id, "0", "", "Enable Remote Control? (y/n) ")
	p := waitState(t, c, "app", "failed")
	if !strings.Contains(p.RC.Reason, "has not been enabled") {
		t.Errorf("reason %q", p.RC.Reason)
	}
	if len(tmuxCalls(c, "kill-window")) != 1 {
		t.Error("the waiting window was not closed")
	}
}

func TestAnUntrackedWindowIsTakenOverOnALaterPoll(t *testing.T) {
	c, id := rcConsole(t) // the first poll found nothing
	c.Fakes.Script("tmux",
		testkit.Rule{Args: []string{"-u", "list-windows"}, Stdout: "@8\t" + id + "\t0\t\n"},
		testkit.Rule{Args: []string{"-u", "capture-pane"}, Stdout: "https://claude.ai/code/session_late\n"},
	)
	if p := waitState(t, c, "app", "running"); p.RC.URL != "https://claude.ai/code/session_late" {
		t.Errorf("url %q", p.RC.URL)
	}
	if n := len(tmuxCalls(c, "new-window")); n != 0 {
		t.Errorf("opened %d windows", n)
	}
}

func TestAWindowListInAnotherFormatKeepsWhatIsKnown(t *testing.T) {
	c, id := rcConsole(t)
	start(t, c, id, "0", "", "https://claude.ai/code?environment=env_01TESTabc\n")
	waitState(t, c, "app", "running")

	// tmux without a UTF-8 locale prints the tabs as "_".
	c.Fakes.Script("tmux",
		testkit.Rule{Args: []string{"-u", "list-windows"}, Stdout: "@7_" + id + "_0_\n"},
	)
	time.Sleep(200 * time.Millisecond) // ten polls
	if p := rcGet(t, c).find("app"); p.RC.State != "running" {
		t.Errorf("after an unreadable list: %+v", p.RC)
	}
}
