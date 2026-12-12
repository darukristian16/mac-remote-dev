package main

// `console off|on|status` against a fake launchctl and tmux, and a home folder of the test's own.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

func console(t *testing.T, f *testkit.Fakes, home, verb string) (string, int) {
	t.Helper()
	return consoleIn(t, "", f, home, verb)
}

func consoleIn(t *testing.T, pane string, f *testkit.Fakes, home, verb string) (string, int) {
	t.Helper()
	cmd := exec.Command(testkit.ConsoleBinary(t), verb, "--bin-dir", f.Dir, "--home", home)
	// The tests may themselves run in tmux; each one says which pane it is in, if any.
	cmd.Env = append(os.Environ(), "TMUX=", "TMUX_PANE="+pane)
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(out), 0
}

func TestOffAndOnAndStatusFromTheCommandLine(t *testing.T) {
	f := testkit.NewFakes(t)
	f.Script("launchctl",
		testkit.Rule{Args: []string{"print"}, Requires: "loaded", Stdout: "\tstate = running\n"},
		testkit.Rule{Args: []string{"print"}, Exit: 113},
		testkit.Rule{Args: []string{"bootstrap"}, Creates: "loaded"},
		testkit.Rule{Args: []string{"bootout"}, Removes: "loaded"},
	)
	f.Script("tmux", testkit.Rule{Args: []string{"-u", "list-sessions"}, Exit: 1, Stderr: "no server running on /s\n"})
	home := t.TempDir()
	plist := filepath.Join(home, "Library", "LaunchAgents", "io.github.darukristian16.console.plist")
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plist, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	if out, code := console(t, f, home, "status"); code != 0 || !strings.HasPrefix(out, "Off") {
		t.Fatalf("status: %d %q", code, out)
	}
	if out, code := console(t, f, home, "on"); code != 0 || !strings.Contains(out, "The Console is on.") {
		t.Fatalf("on: %d %q", code, out)
	}
	// Loaded, but no Console is listening in this test.
	if out, code := console(t, f, home, "status"); code != 0 || !strings.HasPrefix(out, "On, but not answering") {
		t.Fatalf("status when on: %d %q", code, out)
	}
	if out, code := console(t, f, home, "off"); code != 0 || !strings.Contains(out, "The Console is off") {
		t.Fatalf("off: %d %q", code, out)
	}
	var verbs []string
	for _, c := range f.Calls("launchctl") {
		if c.Args[0] != "print" {
			verbs = append(verbs, c.Args[0])
		}
	}
	if got := strings.Join(verbs, " "); got != "enable bootstrap disable bootout" {
		t.Fatalf("launchctl %q", got)
	}
}

func TestAFailedOnSaysWhyAndExits1(t *testing.T) {
	f := testkit.NewFakes(t)
	out, code := console(t, f, t.TempDir(), "on")
	if code != 1 || !strings.Contains(out, "setup-host.sh") {
		t.Fatalf("%d %q", code, out)
	}
}

// `off` run in a Console session would end the terminal it runs in, half way through.
func TestOffIsRefusedInsideAConsoleSession(t *testing.T) {
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	f := testkit.NewFakes(t)
	f.Script("launchctl", testkit.Rule{Args: []string{"print"}, Exit: 113})
	sock := fmt.Sprintf("cp%d", time.Now().UnixNano()%1e9)
	wrapper := filepath.Join(f.Dir, "tmux")
	if err := os.Remove(wrapper); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexec "+real+" -L "+sock+" -f /dev/null \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	tmux := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(wrapper, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() {
		_ = exec.Command(wrapper, "kill-server").Run()
		removeSocket(sock)
	})
	mine := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "cs-aaaaaaaa", "sleep 600")
	tmux("set-option", "-t", "cs-aaaaaaaa", "@console-session", "aaaaaaaa-0000-4000-8000-000000000000")
	owners := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "main", "sleep 600")
	home := t.TempDir()

	out, code := consoleIn(t, mine, f, home, "off")
	if code != 1 || !strings.Contains(out, "outside the Console") {
		t.Fatalf("off in a Console session: %d %q", code, out)
	}
	if calls := f.Calls("launchctl"); len(calls) != 0 {
		t.Fatalf("it touched launchd: %v", calls)
	}
	tmux("has-session", "-t", "=cs-aaaaaaaa")

	if out, code := consoleIn(t, owners, f, home, "off"); code != 0 {
		t.Fatalf("off in the owner's own tmux session: %d %q", code, out)
	}
}

// removeSocket removes the socket file of the tmux server named -L name, which tmux can leave behind
// after kill-server. It does not ask tmux where it is: the server has often exited by now.
func removeSocket(name string) {
	dir := os.Getenv("TMUX_TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}
	_ = os.Remove(filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()), name))
}
