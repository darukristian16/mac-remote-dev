// Package menu is the Menu bar item (ADR 0005, DESIGN.md "Menu bar item") without the native menu:
// what it shows and what each of its items does. cmd/console draws it.
package menu

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/local"
	"github.com/darukristian16/mac-remote-dev/internal/power"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
)

// Label is the Menu bar item's launchd agent, as scripts/setup-host.sh installs it.
const Label = power.Label + ".menu"

// App acts for the Menu bar item.
type App struct {
	// Console is the Console's agent, which the item turns off and on.
	Console *power.Agent
	// Label is the Menu bar item's own agent, which "Start at login" enables and disables.
	Label    string
	Programs hostprog.Programs
	// Working, if set, is told when turning off or on begins: it can take a while.
	Working func(words string)
}

func (a *App) working(words string) {
	if a.Working != nil {
		a.Working(words)
	}
}

// State is what the Menu bar item knows about the Host.
type State struct {
	// On is set while launchd has the Console loaded; Answering while it also answers.
	On, Answering bool
	Usage         sessions.Usage
	// AtLogin is whether the Menu bar item starts at login.
	AtLogin bool
}

// View is the menu's changing words and switches.
type View struct {
	On                          bool // which icon
	Status, Usage, Toggle       string
	CanToggle, CanOpen, AtLogin bool
}

// Read looks at the Host.
func (a *App) Read(ctx context.Context) State {
	var s State
	on, err := a.Console.Loaded(ctx)
	if err != nil {
		log.Printf("menu: %v", err)
	}
	s.On = on
	if on {
		if u, err := local.GetStatus(ctx, a.Console.Socket); err == nil {
			s.Usage, s.Answering = u, true
		}
	}
	disabled, err := a.login().Disabled(ctx)
	if err != nil {
		log.Printf("menu: %v", err)
	}
	s.AtLogin = !disabled
	return s
}

// login is the Menu bar item's own agent.
func (a *App) login() *power.Agent {
	return &power.Agent{Programs: a.Programs, UID: a.Console.UID, Label: a.Label}
}

// Render is the menu for a state.
func Render(s State) View {
	v := View{On: s.On, Status: "Off", Usage: "Nothing running", Toggle: "Turn Console On", CanToggle: true, AtLogin: s.AtLogin}
	if !s.On {
		return v
	}
	v.Toggle = "Turn Console Off"
	if !s.Answering {
		v.Status, v.Usage = "On, not answering", "Usage unknown"
		return v
	}
	u := s.Usage
	v.Status = "On"
	v.Usage = strings.Join([]string{memory(u.Memory), count(len(u.Sessions), "Claude session"),
		count(u.DevServers, "dev server"), count(u.Quick, "Quick command"), count(u.Previews, "Preview")}, " · ")
	v.CanOpen = webAddress(u.URL)
	return v
}

func memory(b int64) string {
	if b >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	}
	return fmt.Sprintf("%d MB", b/(1<<20))
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// Toggle turns the Console off, asking first if something is running, or on. A failure is shown.
func (a *App) Toggle(ctx context.Context) {
	s := a.Read(ctx) // now, not as the menu last showed it
	if !s.On {
		a.working("Turning on…")
		if err := a.Console.On(ctx); err != nil {
			a.alert(ctx, "The Console could not be turned on", err)
		}
		return
	}
	// Asked once, and again only if a session started while the question was on screen: none is ended
	// without having been named.
	named := map[string]bool{}
	for asked := false; !asked || unnamed(s, named); asked = true {
		q := question(s)
		if q == "" {
			break
		}
		if !a.confirm(ctx, "Turn Console off?", q) {
			return
		}
		for _, x := range s.Usage.Sessions {
			named[x.ID] = true
		}
		s = a.Read(ctx)
	}
	a.working("Turning off…")
	if err := a.Console.Off(ctx); err != nil {
		a.alert(ctx, "The Console could not be turned off", err)
	}
}

// unnamed reports whether a session is running that no question has named.
func unnamed(s State, named map[string]bool) bool {
	for _, x := range s.Usage.Sessions {
		if !named[x.ID] {
			return true
		}
	}
	return false
}

// question says what turning off will stop; empty if nothing is running.
func question(s State) string {
	if !s.Answering {
		return "The Console is not answering. Turning it off ends any Claude sessions it started."
	}
	u := s.Usage
	var parts []string
	if len(u.Sessions) > 0 {
		t := "Ends " + count(len(u.Sessions), "Claude session") + ":"
		for _, x := range u.Sessions {
			t += "\n• " + filepath.Base(x.Project)
			if x.Worktree != "" {
				t += " (worktree " + x.Worktree + ")"
			}
			t += ", started " + x.Started.Local().Format("3:04 PM")
		}
		parts = append(parts, t)
	}
	if u.DevServers > 0 {
		parts = append(parts, "Stops "+count(u.DevServers, "dev server")+".")
	}
	if u.Quick > 0 {
		parts = append(parts, "Stops "+count(u.Quick, "running Quick command")+".")
	}
	if u.Previews > 0 {
		parts = append(parts, "Closes "+count(u.Previews, "Preview")+".")
	}
	return strings.Join(parts, "\n\n")
}

// The dialogs are macOS's own, through osascript. The words are passed as arguments, never put into
// the script: a Project's name may hold quotes. `activate` brings the dialog to the front.
func (a *App) dialog(ctx context.Context, show, title, text string) (bool, error) {
	res, err := a.Programs.Run(ctx, "", hostprog.Osascript,
		"-e", "on run argv", "-e", "activate", "-e", show, "-e", "end run", title, text)
	return err == nil && res.ExitCode == 0, err
}

// confirm asks; anything but a click on "Turn Off" (Cancel, Escape, no dialog at all) is no.
func (a *App) confirm(ctx context.Context, title, text string) bool {
	yes, err := a.dialog(ctx, `display dialog (item 2 of argv) with title (item 1 of argv) buttons {"Cancel", "Turn Off"} default button "Cancel" cancel button "Cancel" with icon caution`, title, text)
	if err != nil {
		log.Printf("menu: dialog: %v", err)
	}
	return yes
}

func (a *App) alert(ctx context.Context, title string, cause error) {
	log.Printf("menu: %s: %v", title, cause)
	if _, err := a.dialog(ctx, `display alert (item 1 of argv) message (item 2 of argv) as warning`, title, cause.Error()); err != nil {
		log.Printf("menu: dialog: %v", err)
	}
}

func webAddress(u string) bool { return strings.HasPrefix(u, "https://") }

// Open opens the Console's page in the Host's browser.
func (a *App) Open(ctx context.Context) {
	s := a.Read(ctx)
	if !webAddress(s.Usage.URL) {
		return
	}
	if res, err := a.Programs.Run(ctx, "", hostprog.Open, s.Usage.URL); err != nil || res.ExitCode != 0 {
		a.alert(ctx, "The Console could not be opened", fmt.Errorf("open %s: %v %s", s.Usage.URL, err, res.Stderr))
	}
}

// ToggleLogin switches whether the Menu bar item starts at login. The one running stays.
func (a *App) ToggleLogin(ctx context.Context) {
	l := a.login()
	disabled, err := l.Disabled(ctx)
	if err == nil {
		err = l.SetDisabled(ctx, !disabled)
	}
	if err != nil {
		a.alert(ctx, "Start at login could not be changed", err)
	}
}
