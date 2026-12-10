// Package power turns the Console off and on through launchd (ADR 0005). Off is more than a stop:
// the Console first ends everything it started, and its agent is disabled, which launchd remembers
// across reboots, until On enables it again.
package power

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/local"
)

// Label is the Console's launchd agent, as scripts/setup-host.sh installs it.
const Label = "io.github.darukristian16.console"

// Agent is the Console's launchd agent.
type Agent struct {
	Programs hostprog.Programs
	UID      int
	Label    string
	// Plist is the agent's file in ~/Library/LaunchAgents.
	Plist string
	// Socket is the Console's Host-only socket.
	Socket string
	// Leftovers ends the Console's sessions when the Console is not there to do it.
	Leftovers func(context.Context) error
	// Wait is how long to wait for launchd to load or unload the agent. Default 10s.
	Wait time.Duration
}

func (a *Agent) domain() string  { return "gui/" + strconv.Itoa(a.UID) }
func (a *Agent) service() string { return a.domain() + "/" + a.Label }

// notFound is launchctl print's exit status for an agent that is not loaded.
const notFound = 113

// print is what launchctl knows about the agent, and whether it is loaded.
func (a *Agent) print(ctx context.Context) (string, bool, error) {
	res, err := a.Programs.Run(ctx, "", hostprog.Launchctl, "print", a.service())
	switch {
	case err != nil:
		return "", false, err
	case res.ExitCode == notFound:
		return "", false, nil
	case res.ExitCode != 0:
		return "", false, fmt.Errorf("launchctl print: %s", strings.TrimSpace(string(res.Stderr)))
	}
	return string(res.Stdout), true, nil
}

// Loaded reports whether launchd has the Console loaded: it is on.
func (a *Agent) Loaded(ctx context.Context) (bool, error) {
	_, loaded, err := a.print(ctx)
	return loaded, err
}

func (a *Agent) launchctl(ctx context.Context, args ...string) error {
	res, err := a.Programs.Run(ctx, "", hostprog.Launchctl, args...)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		msg, _, _ := strings.Cut(strings.TrimSpace(string(res.Stderr)), "\n")
		return fmt.Errorf("launchctl %s: exit %d: %s", args[0], res.ExitCode, msg)
	}
	return nil
}

func (a *Agent) wait() time.Duration {
	if a.Wait > 0 {
		return a.Wait
	}
	return 10 * time.Second
}

// until calls ok every 100ms until it says yes or Wait has passed.
func (a *Agent) until(ctx context.Context, ok func() bool) bool {
	deadline := time.Now().Add(a.wait())
	for {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Disabled reports whether the agent is disabled: launchd will not load it, also after a reboot.
func (a *Agent) Disabled(ctx context.Context) (bool, error) {
	res, err := a.Programs.Run(ctx, "", hostprog.Launchctl, "print-disabled", a.domain())
	if err != nil {
		return false, err
	}
	if res.ExitCode != 0 {
		return false, fmt.Errorf("launchctl print-disabled: %s", strings.TrimSpace(string(res.Stderr)))
	}
	return strings.Contains(string(res.Stdout), `"`+a.Label+`" => disabled`), nil
}

// SetDisabled disables or enables the agent. It does not stop or start it.
func (a *Agent) SetDisabled(ctx context.Context, disabled bool) error {
	verb := "enable"
	if disabled {
		verb = "disable"
	}
	return a.launchctl(ctx, verb, a.service())
}

// Off turns the Console off. It disables the agent first, which leaves a running Console alone and
// keeps launchd from loading it again; then has the Console end what it started; then unloads it.
// If the sessions cannot be ended, the Console is left on.
func (a *Agent) Off(ctx context.Context) error {
	if err := a.launchctl(ctx, "disable", a.service()); err != nil {
		return err
	}
	err := local.Off(ctx, a.Socket)
	answered := !errors.Is(err, local.ErrUnreachable)
	if err != nil && answered {
		return errors.Join(err, a.launchctl(ctx, "enable", a.service()))
	}
	loaded, err := a.Loaded(ctx)
	if err != nil {
		return err
	}
	if loaded {
		bootout := a.launchctl(ctx, "bootout", a.service())
		if !a.until(ctx, func() bool { l, err := a.Loaded(ctx); return err == nil && !l }) {
			return errors.Join(errors.New("the Console is still running"), bootout)
		}
	}
	if !answered {
		// Only now: while the Console is loaded, launchd may start it again.
		return a.Leftovers(ctx)
	}
	return nil
}

// On turns the Console on: enables the agent, loads it if it is not, and waits until it runs.
func (a *Agent) On(ctx context.Context) error {
	if _, err := os.Stat(a.Plist); err != nil {
		return fmt.Errorf("the Console is not installed (%w); run scripts/setup-host.sh", err)
	}
	if err := a.launchctl(ctx, "enable", a.service()); err != nil {
		return err
	}
	loaded, err := a.Loaded(ctx)
	if err != nil || loaded {
		return err
	}
	// Right after an unload, launchd can refuse for a moment.
	var last error
	if !a.until(ctx, func() bool { last = a.launchctl(ctx, "bootstrap", a.domain(), a.Plist); return last == nil }) {
		return last
	}
	if !a.until(ctx, func() bool {
		out, _, err := a.print(ctx)
		return err == nil && strings.Contains(out, "state = running")
	}) {
		return errors.New("the Console was loaded but is not running; see ~/Library/Logs/Console/console.log")
	}
	return nil
}
