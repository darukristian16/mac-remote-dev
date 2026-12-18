package server_test

// Home's inbox through the real seam: a fake `docker`, the fake host programs, and a real tmux for the
// Quick commands drive each event; what Home lists is read back over the API and the live stream.

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

type inboxItem struct {
	ID, Kind, Ref, Title, Body string
	Read                       bool
}

type inboxHost struct {
	quickHost
	boxes []box
}

func newInboxHost(t *testing.T, boxes []box, before func(*testkit.Fakes)) inboxHost {
	t.Helper()
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	shell := filepath.Join(t.TempDir(), "zsh")
	must(t, os.WriteFile(shell, []byte("#!/bin/sh\nexec /bin/zsh -f \"$@\"\n"), 0o755))
	c := testkit.Start(t, testkit.Options{Home: home, Shell: "/bin/sh", Programs: h.programs(), Quick: true, QuickShell: shell,
		Services: true, Health: true, Inbox: true,
		BeforeStart: func(f *testkit.Fakes) {
			must(t, os.WriteFile(filepath.Join(f.Dir, "events.stream"), nil, 0o644))
			docker(t, f, boxes)
			hostFakes(t, f)
			if before != nil {
				before(f)
			}
		}})
	return inboxHost{quickHost{h, c, canon(t, filepath.Join(home, "dev/projects/app"))}, boxes}
}

func (h inboxHost) items(t *testing.T) []inboxItem {
	t.Helper()
	var l struct{ Items []inboxItem }
	res := h.c.Get(t, testkit.Phone, "/api/inbox")
	if res.StatusCode != 200 {
		t.Fatalf("GET /api/inbox: %d", res.StatusCode)
	}
	testkit.JSON(t, res, &l)
	return l.Items
}

// waitItems waits for the list to be what ok likes.
func (h inboxHost) waitItems(t *testing.T, what string, ok func([]inboxItem) bool) []inboxItem {
	t.Helper()
	var l []inboxItem
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		if l = h.items(t); ok(l) {
			return l
		}
	}
	t.Fatalf("Home never showed %s: %+v", what, l)
	return l
}

func titles(l []inboxItem, unread bool) []string {
	var out []string
	for _, x := range l {
		if !unread || !x.Read {
			out = append(out, x.Title)
		}
	}
	slices.Sort(out)
	return out
}

func TestEachEventBecomesAHomeItem(t *testing.T) {
	boxes := []box{
		{id: id('a'), name: "api", project: "shop", status: "running", health: "healthy"},
		{id: id('b'), name: "search", project: "shop", status: "running", health: "unhealthy"},
		{id: id('c'), name: "worker", project: "shop", status: "restarting", exit: 1, restarts: 3},
	}
	h := newInboxHost(t, boxes, nil)
	l := h.waitItems(t, "the two containers", func(l []inboxItem) bool { return len(l) == 2 })
	by := map[string]inboxItem{}
	for _, x := range l {
		by[x.Title] = x
	}
	if x := by["search is unhealthy"]; x.Kind != "service" || x.Ref != id('b') || x.Body != "shop" || x.Read {
		t.Errorf("unhealthy: %+v", x)
	}
	if x := by["worker crashed"]; x.Kind != "service" || x.Ref != id('c') || x.Body != "shop · exited with code 1" {
		t.Errorf("crashed: %+v", x)
	}

	setFlag(t, h.c, "disk-full", true)
	setFlag(t, h.c, "signed-out", true)
	l = h.waitItems(t, "the disk and Tailscale", func(l []inboxItem) bool { return len(l) == 4 })
	for _, x := range l {
		if x.Kind == "disk" && (x.Title != "Disk nearly full" || x.Body != "91% used, 88 MB free") {
			t.Errorf("disk: %+v", x)
		}
		if x.Kind == "tailscale" && x.Title != "Tailscale signed out" {
			t.Errorf("tailscale: %+v", x)
		}
	}

	// A Quick command that ends says so, with the last thing it printed.
	_, r := h.run(t, h.add(t, "Tests", "echo 41 passed, 1 failed; exit 1", false), false)
	l = h.waitItems(t, "the run", func(l []inboxItem) bool { return len(l) == 5 })
	if x := l[0]; x.Kind != "run" || x.Ref != r.ID || x.Title != "Tests failed" || x.Body != "app · Failed · exit 1 · 41 passed, 1 failed" {
		t.Errorf("run: %+v", x)
	}
	// One that the owner stopped is not news.
	slow := h.add(t, "Slow", "sleep 60", false)
	_, r2 := h.run(t, slow, false)
	h.c.Post(t, testkit.Phone, "/api/runs/"+r2.ID+"/stop", struct{}{}).Body.Close()
	time.Sleep(300 * time.Millisecond)
	if n := len(h.items(t)); n != 5 {
		t.Errorf("a stopped run made an item: %d items", n)
	}
	for _, d := range []string{testkit.Stranger, testkit.NoDevice} {
		if res := h.c.Get(t, d, "/api/inbox"); res.StatusCode != 403 {
			t.Errorf("%q: %d", d, res.StatusCode)
		}
	}
}

func TestItemsAboutAConditionAreOverWhenItIs(t *testing.T) {
	down := []box{{id: id('a'), name: "api", project: "shop", status: "restarting", exit: 2, restarts: 1}}
	h := newInboxHost(t, down, nil)
	h.waitItems(t, "the crash", func(l []inboxItem) bool { return len(l) == 1 && !l[0].Read })
	setFlag(t, h.c, "disk-full", true)
	h.waitItems(t, "the disk", func(l []inboxItem) bool { return len(l) == 2 })

	docker(t, h.c.Fakes, []box{{id: id('a'), name: "api", project: "shop", status: "running", health: "healthy"}})
	setFlag(t, h.c, "disk-full", false)
	setFlag(t, h.c, "disk-low", true)
	l := h.waitItems(t, "both over", func(l []inboxItem) bool { return len(l) == 2 && l[0].Read && l[1].Read })
	if len(titles(l, true)) != 0 {
		t.Errorf("unread left: %+v", l)
	}
}

func TestDismissAndClearAllWorkForEveryDeviceAndDoNotBringBackWhatStillHolds(t *testing.T) {
	boxes := []box{{id: id('a'), name: "api", project: "shop", status: "restarting", exit: 2, restarts: 1}}
	h := newInboxHost(t, boxes, nil)
	setFlag(t, h.c, "disk-full", true)
	l := h.waitItems(t, "two items", func(l []inboxItem) bool { return len(l) == 2 })
	_, r := h.run(t, h.add(t, "Hello", "echo hi", false), false)
	l = h.waitItems(t, "three items", func(l []inboxItem) bool { return len(l) == 3 })
	_ = r

	res := h.c.Post(t, testkit.Phone, "/api/inbox/dismiss", map[string]string{"id": l[0].ID})
	var out struct{ Items []inboxItem }
	testkit.JSON(t, res, &out)
	if len(titles(out.Items, true)) != 2 {
		t.Fatalf("after dismissing one: %+v", out.Items)
	}
	// Another device sees the same, and a dismissed item that is gone is not an error.
	if res := h.c.Post(t, testkit.Laptop, "/api/inbox/dismiss", map[string]string{"id": "nothing"}); res.StatusCode != 200 {
		t.Errorf("dismissing what is not there: %d", res.StatusCode)
	}
	testkit.JSON(t, h.c.Get(t, testkit.Laptop, "/api/inbox"), &out)
	if len(titles(out.Items, true)) != 2 {
		t.Errorf("the Laptop sees %+v", out.Items)
	}

	testkit.JSON(t, h.c.Post(t, testkit.Laptop, "/api/inbox/clear", struct{}{}), &out)
	if len(out.Items) != 3 || len(titles(out.Items, true)) != 0 {
		t.Fatalf("after Clear all: %+v", out.Items)
	}
	// The crash and the full disk still hold: they are not raised again.
	time.Sleep(500 * time.Millisecond)
	if got := h.items(t); len(got) != 3 || len(titles(got, true)) != 0 {
		t.Errorf("dismissed items came back: %+v", got)
	}
}

func TestHomeItemsSurviveARestartAndAFullDiskAtStartHasAnItem(t *testing.T) {
	h := newInboxHost(t, nil, func(f *testkit.Fakes) { f.Flag("disk-full") })
	l := h.waitItems(t, "the disk", func(l []inboxItem) bool { return len(l) == 1 })
	h.c.Post(t, testkit.Phone, "/api/inbox/dismiss", map[string]string{"id": l[0].ID}).Body.Close()
	_, r := h.run(t, h.add(t, "Hello", "echo again", false), false)
	h.waitItems(t, "the run", func(l []inboxItem) bool { return len(l) == 2 })
	_ = r

	c2 := testkit.Start(t, testkit.Options{Home: h.c.Home, Config: h.c.Config, Shell: "/bin/sh", Programs: h.h.programs(), Inbox: true})
	var out struct{ Items []inboxItem }
	testkit.JSON(t, c2.Get(t, testkit.Phone, "/api/inbox"), &out)
	if len(out.Items) != 2 || out.Items[0].Kind != "run" || out.Items[0].Read || out.Items[1].Kind != "disk" || !out.Items[1].Read {
		t.Errorf("after a restart: %+v", out.Items)
	}
}

func TestTheStreamTellsHomeWhenItsItemsChange(t *testing.T) {
	h := newInboxHost(t, nil, nil)
	waitHealth(t, h.c, "a reading", func(h hostHealth) bool { return h.Disk != nil })
	res := h.c.Get(t, testkit.Phone, "/api/events")
	defer res.Body.Close()
	go func() { time.Sleep(200 * time.Millisecond); setFlag(t, h.c, "signed-out", true) }()
	for _, e := range testkit.ReadEvents(t, res, 60, 6*time.Second) {
		if e.Name == "inbox" {
			return
		}
	}
	t.Fatal("no inbox event")
}
