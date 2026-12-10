package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/systray"

	"github.com/darukristian16/mac-remote-dev/docs/design/assets"
	"github.com/darukristian16/mac-remote-dev/internal/menu"
)

// menuRefresh is how often the menu looks at the Host again.
const menuRefresh = 3 * time.Second

// runMenubar is `console menubar`: the Menu bar item (ADR 0005), a process of its own under its own
// launchd agent, so that it is there to turn the Console back on. It draws the menu; what the menu
// says and does is package menu.
func runMenubar(args []string) int {
	fs := flag.NewFlagSet("menubar", flag.ContinueOnError)
	binDir := fs.String("bin-dir", "", "run external programs from this folder (tests only)")
	home := fs.String("home", "", "the owner's home folder (tests only)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	progs, agent, err := hostAgent(*binDir, *home)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	log.SetPrefix("console menubar: ")
	setLocale()
	app := &menu.App{Console: agent, Label: menu.Label, Programs: progs}
	systray.Run(func() { drawMenu(app) }, nil)
	return 0
}

// drawMenu builds the menu of DESIGN.md "Menu bar item" and keeps it true.
func drawMenu(app *menu.App) {
	ctx := context.Background()
	systray.SetTooltip("Console")
	systray.AddMenuItem("Console", "").Disable()
	status := systray.AddMenuItem("", "")
	status.Disable()
	usage := systray.AddMenuItem("", "")
	usage.Disable()
	systray.AddSeparator()
	toggle := systray.AddMenuItem("", "")
	open := systray.AddMenuItem("Open Console", "")
	systray.AddSeparator()
	atLogin := systray.AddMenuItemCheckbox("Start at login", "", false)
	quit := systray.AddMenuItem("Quit menu bar item", "The Console stays as it is")

	// One drawing at a time, looking included: a slow look must not overwrite a newer one.
	var drawing sync.Mutex
	var busy atomic.Value // the words shown while the Console is being turned off or on
	busy.Store("")
	var iconOn *bool
	draw := func() {
		drawing.Lock()
		defer drawing.Unlock()
		v := menu.Render(app.Read(ctx))
		if iconOn == nil || *iconOn != v.On {
			icon := assets.MenuBarOff
			if v.On {
				icon = assets.MenuBarOn
			}
			systray.SetTemplateIcon(icon, icon)
			iconOn = &v.On
		}
		words := busy.Load().(string)
		if words != "" {
			v.Status, v.CanToggle, v.CanOpen = words, false, false
		}
		status.SetTitle(v.Status)
		usage.SetTitle(v.Usage)
		toggle.SetTitle(v.Toggle)
		enable(toggle, v.CanToggle)
		enable(open, v.CanOpen)
		// Quitting half way through would leave the Console half off.
		enable(quit, words == "")
		if v.AtLogin {
			atLogin.Check()
		} else {
			atLogin.Uncheck()
		}
	}
	app.Working = func(words string) {
		busy.Store(words)
		draw()
	}
	go func() {
		for {
			draw()
			time.Sleep(menuRefresh)
		}
	}()

	// Nothing that can take a while runs in this loop: a click made while nobody is receiving is
	// lost. Turning off waits on a dialog, and a Console that hangs makes every look slow.
	var toggling, switching sync.Mutex
	for {
		select {
		case <-toggle.ClickedCh:
			if toggling.TryLock() {
				go func() {
					defer toggling.Unlock()
					app.Toggle(ctx)
					busy.Store("")
					draw()
				}()
			}
		case <-open.ClickedCh:
			go app.Open(ctx)
		case <-atLogin.ClickedCh:
			if switching.TryLock() {
				go func() {
					defer switching.Unlock()
					app.ToggleLogin(ctx)
					draw()
				}()
			}
		case <-quit.ClickedCh:
			systray.Quit()
			return
		}
	}
}

func enable(item *systray.MenuItem, yes bool) {
	if yes {
		item.Enable()
	} else {
		item.Disable()
	}
}
