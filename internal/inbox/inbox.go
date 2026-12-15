// Package inbox is Home's list of what happened on the Host: a Service that crashed or became
// unhealthy, a Quick command that finished, the disk nearly full, Tailscale signed out. It is kept on
// the Host, so dismissing an item on one device dismisses it on every device. A Claude session that
// needs the owner is not here: the Sessions board already says so, and Home reads it from there.
//
// An item that is about a condition (a container down, a full disk) is Active while the condition
// holds; when it clears, the item is Read, which is how Home moves it to Earlier. Dismissing it does
// not start it again while the condition still holds.
package inbox

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/health"
	"github.com/darukristian16/mac-remote-dev/internal/quick"
	"github.com/darukristian16/mac-remote-dev/internal/services"
)

// Kinds of item.
const (
	Service   = "service"
	Run       = "run"
	Disk      = "disk"
	Tailscale = "tailscale"
)

// Keep is how many items are kept; the oldest go first, read ones before unread.
const Keep = 50

// Item is one thing on Home.
type Item struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Ref is what the item is about: a container's id, or a run's.
	Ref   string    `json:"ref,omitempty"`
	Title string    `json:"title"`
	Body  string    `json:"body,omitempty"`
	At    time.Time `json:"at"`
	// Read is set when the owner dismissed it, or when what it told of is over.
	Read bool `json:"read"`
	// Active is set while the condition an item tells of holds.
	Active bool `json:"active,omitempty"`
	// Settled is when it was dismissed or its condition cleared: Earlier lists the latest first.
	Settled time.Time `json:"settled,omitzero"`
}

// Reopen is how long after its condition cleared an item is opened again, not made anew, when the
// condition returns: a container that keeps crashing is one card that comes and goes.
const Reopen = 10 * time.Minute

// Inbox is the list, written to its file at every change.
type Inbox struct {
	path     string
	onChange func()
	now      func() time.Time

	mu    sync.Mutex
	items []Item // newest first
	seq   int
}

// Open reads the file at path (a missing file is an empty list) and calls onChange after every change.
func Open(path string, onChange func()) *Inbox {
	in := &Inbox{path: path, onChange: onChange, now: time.Now}
	if b, err := os.ReadFile(path); err == nil {
		var f struct{ Items []Item }
		if err := json.Unmarshal(b, &f); err != nil {
			log.Printf("inbox: %s: %v; moved aside, starting without it", path, err)
			_ = os.Rename(path, path+".bad")
		} else {
			in.items = f.Items
		}
	}
	return in
}

// Items is the list, newest first.
func (in *Inbox) Items() []Item {
	in.mu.Lock()
	defer in.mu.Unlock()
	return slices.Clone(in.items)
}

func (in *Inbox) newID() string {
	in.seq++
	return strconv.FormatInt(in.now().UnixNano(), 36) + strconv.Itoa(in.seq)
}

// changed saves and tells; the lock is held, and released by it.
func (in *Inbox) changed() {
	if len(in.items) > Keep {
		in.trim()
	}
	err := in.save()
	in.mu.Unlock()
	if err != nil {
		log.Printf("inbox: %v", err)
	}
	if in.onChange != nil {
		in.onChange()
	}
}

// trim drops the oldest items past Keep: read ones first, then unread ones; never one of a condition
// that still holds.
func (in *Inbox) trim() {
	for len(in.items) > Keep {
		drop, unread := -1, -1
		for i := len(in.items) - 1; i >= 0; i-- {
			switch x := in.items[i]; {
			case x.Active:
				// Never: it would come back as a new card at the next look at the condition.
			case x.Read:
				drop = i
			case unread < 0:
				unread = i
			}
			if drop >= 0 {
				break
			}
		}
		if drop < 0 {
			drop = unread
		}
		if drop < 0 {
			return // every one is of a condition that holds
		}
		in.items = slices.Delete(in.items, drop, drop+1)
	}
}

func (in *Inbox) save() error {
	b, err := json.MarshalIndent(struct {
		Version int    `json:"version"`
		Items   []Item `json:"items"`
	}{1, in.items}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(in.path), 0o700); err != nil {
		return fmt.Errorf("save the inbox: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(in.path), ".inbox-*.tmp")
	if err != nil {
		return fmt.Errorf("save the inbox: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(append(b, '\n'))
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), in.path)
	}
	if err != nil {
		return fmt.Errorf("save the inbox: %w", err)
	}
	return nil
}

// raise adds an item unless an active one about the same thing is there already; false means nothing
// changed. The lock is held throughout.
func (in *Inbox) raise(it Item) bool {
	if it.Active && slices.ContainsFunc(in.items, func(x Item) bool { return x.Active && x.Kind == it.Kind && x.Ref == it.Ref }) {
		return false
	}
	now := in.now().UTC().Truncate(time.Second)
	if it.Active {
		// Back soon after it cleared: the same card again, at the top, unread.
		if i := slices.IndexFunc(in.items, func(x Item) bool {
			return !x.Active && x.Kind == it.Kind && x.Ref == it.Ref && !x.Settled.IsZero() && now.Sub(x.Settled) < Reopen
		}); i >= 0 {
			x := in.items[i]
			x.Title, x.Body, x.At, x.Active, x.Read, x.Settled = it.Title, it.Body, now, true, false, time.Time{}
			in.items = append([]Item{x}, slices.Delete(in.items, i, i+1)...)
			return true
		}
	}
	it.ID, it.At = in.newID(), now
	in.items = append([]Item{it}, in.items...)
	return true
}

// end marks the active items of a kind that are not in still as over: they are Read.
func (in *Inbox) end(kind string, still map[string]bool) bool {
	changed := false
	for i, x := range in.items {
		if x.Kind == kind && x.Active && !still[x.Ref] {
			in.items[i].Active, in.items[i].Read, in.items[i].Settled, changed = false, true, in.now().UTC().Truncate(time.Second), true
		}
	}
	return changed
}

// SyncServices follows the list of containers: one that is Crashed or Unhealthy has an item while it
// is, and the item is over when it is not (or is gone).
func (in *Inbox) SyncServices(snap services.Snapshot) {
	if snap.Error != "" {
		return // Docker did not answer: nothing is known
	}
	in.mu.Lock()
	changed := false
	still := map[string]bool{}
	for _, g := range snap.Groups {
		for _, s := range g.Services {
			if s.Status != services.Crashed && s.Status != services.Unhealthy {
				continue
			}
			still[s.ID] = true
			title := s.Name + " is unhealthy"
			var parts []string
			if g.Name != services.Other {
				parts = append(parts, g.Name)
			}
			if s.Status == services.Crashed {
				title = s.Name + " crashed"
				if s.ExitCode != 0 {
					parts = append(parts, "exited with code "+strconv.Itoa(s.ExitCode))
				}
			}
			if in.raise(Item{Kind: Service, Ref: s.ID, Title: title, Body: strings.Join(parts, " · "), Active: true}) {
				changed = true
			}
		}
	}
	if in.end(Service, still) {
		changed = true
	}
	if !changed {
		in.mu.Unlock()
		return
	}
	in.changed()
}

// SyncHealth follows the Host's health: a nearly full disk and a signed-out Tailscale have an item
// while they hold. (Tailscale stopped has none: that is the pill's to say.)
func (in *Inbox) SyncHealth(h health.Snapshot) {
	if !h.Ready {
		return
	}
	in.mu.Lock()
	changed := false
	disk, signedOut := map[string]bool{}, map[string]bool{}
	if d := h.Disk; d != nil && d.UsedPct > health.DiskWarnPct {
		disk[""] = true
		if in.raise(Item{Kind: Disk, Title: "Disk nearly full", Body: fmt.Sprintf("%d%% used, %s free", d.UsedPct, size(d.Free)), Active: true}) {
			changed = true
		}
	}
	if h.Tailscale.State == "NeedsLogin" {
		signedOut[""] = true
		if in.raise(Item{Kind: Tailscale, Title: "Tailscale signed out", Body: "Sign the Host back in to keep your way in.", Active: true}) {
			changed = true
		}
	}
	// A disk reading that failed says nothing: the item stays until a reading says it is over.
	if h.Disk != nil && in.end(Disk, disk) {
		changed = true
	}
	if h.Tailscale.SignedIn != "unknown" && in.end(Tailscale, signedOut) {
		changed = true
	}
	if !changed {
		in.mu.Unlock()
		return
	}
	in.changed()
}

// RunFinished adds an item for a Quick command that ended on its own. last is the last line it
// printed, which often says how it went.
func (in *Inbox) RunFinished(r quick.Run, last string) {
	title := r.Name + " finished"
	if r.State != quick.Done {
		title = r.Name + " failed"
	}
	body := filepath.Base(r.Project) + " · " + r.Outcome
	if last != "" {
		body += " · " + last
	}
	in.mu.Lock()
	in.raise(Item{Kind: Run, Ref: r.ID, Title: title, Body: body})
	in.changed()
}

// Dismiss marks one item Read.
func (in *Inbox) Dismiss(id string) bool {
	in.mu.Lock()
	i := slices.IndexFunc(in.items, func(x Item) bool { return x.ID == id })
	if i < 0 {
		in.mu.Unlock()
		return false
	}
	if in.items[i].Read {
		in.mu.Unlock()
		return true
	}
	in.items[i].Read, in.items[i].Settled = true, in.now().UTC().Truncate(time.Second)
	in.changed()
	return true
}

// Clear marks every item Read.
func (in *Inbox) Clear() {
	in.mu.Lock()
	changed := false
	for i := range in.items {
		if !in.items[i].Read {
			in.items[i].Read, in.items[i].Settled, changed = true, in.now().UTC().Truncate(time.Second), true
		}
	}
	if !changed {
		in.mu.Unlock()
		return
	}
	in.changed()
}

func size(b int64) string {
	if gb := float64(b) / (1 << 30); gb >= 10 {
		return fmt.Sprintf("%.0f GB", gb)
	} else if gb >= 1 {
		return fmt.Sprintf("%.1f GB", gb)
	}
	return fmt.Sprintf("%d MB", (b+1<<19)>>20)
}
