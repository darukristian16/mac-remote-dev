package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/local"
	"github.com/darukristian16/mac-remote-dev/internal/power"
	"github.com/darukristian16/mac-remote-dev/internal/quick"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
)

// hostAgent is the installed Console's agent, and the programs to run it with. binDir and home are
// for tests; empty means the Host's own.
func hostAgent(binDir, home string) (hostprog.Programs, *power.Agent, error) {
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, nil, err
		}
		home = h
	}
	progs := hostprog.Defaults()
	if binDir != "" {
		progs = hostprog.InDir(binDir)
	}
	support := filepath.Join(home, "Library", "Application Support", "Console")
	return progs, &power.Agent{
		Programs: progs,
		UID:      os.Getuid(),
		Label:    power.Label,
		Plist:    filepath.Join(home, "Library", "LaunchAgents", power.Label+".plist"),
		Socket:   filepath.Join(support, "console.sock"),
		Leftovers: func(ctx context.Context) error {
			return errors.Join(
				sessions.New(sessions.Options{Programs: progs, Board: filepath.Join(support, "sessions.json")}).Shutdown(ctx),
				quick.New(quick.Options{Programs: progs, State: filepath.Join(support, "runs.json"), Dir: quickDir(home)}).Shutdown(ctx))
		},
	}, nil
}

// runPower is `console off|on|status`, on the Host (ADR 0005): turn the Console off, ending
// everything it started, until it is turned on again; turn it on; or say which it is.
func runPower(verb string, args []string) int {
	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	binDir := fs.String("bin-dir", "", "run external programs from this folder (tests only)")
	home := fs.String("home", "", "the owner's home folder (tests only)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	progs, a, err := hostAgent(*binDir, *home)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	setLocale()
	// Run from a terminal inside a Console session, `off` ends that terminal too: carry on without it.
	signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE)
	ctx := context.Background()
	switch verb {
	case "off":
		// Off ends the Console's sessions: from inside one it would end this command half way through.
		if pane := os.Getenv("TMUX_PANE"); pane != "" && sessions.New(sessions.Options{Programs: progs}).Owns(ctx, pane) {
			fmt.Fprintln(os.Stderr, "This terminal is a Claude session of the Console, which `off` ends. Run it from a terminal outside the Console (Ghostty, or Termius).")
			return 1
		}
		if err = a.Off(ctx); err == nil {
			fmt.Println("The Console is off, and stays off until you run: console on")
		}
	case "on":
		if err = a.On(ctx); err == nil {
			fmt.Println("The Console is on.")
		}
	case "status":
		err = printStatus(ctx, a)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func printStatus(ctx context.Context, a *power.Agent) error {
	loaded, err := a.Loaded(ctx)
	if err != nil {
		return err
	}
	if !loaded {
		fmt.Println("Off")
		return nil
	}
	u, err := local.GetStatus(ctx, a.Socket)
	if err != nil {
		fmt.Println("On, but not answering")
		return nil
	}
	s := "s"
	if len(u.Sessions) == 1 {
		s = ""
	}
	fmt.Printf("On\n%d MB, %d Claude session%s\n", u.Memory/(1<<20), len(u.Sessions), s)
	for _, x := range u.Sessions {
		fmt.Printf("  %s  %s\n", x.ID[:8], x.Project)
	}
	return nil
}
