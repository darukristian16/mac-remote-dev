package inbox

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/health"
	"github.com/darukristian16/mac-remote-dev/internal/quick"
	"github.com/darukristian16/mac-remote-dev/internal/services"
)

func run(i int) quick.Run {
	return quick.Run{ID: fmt.Sprintf("run%03d", i), Project: "/p/app", Name: "Tests", State: quick.Done, Outcome: "Done"}
}

func TestItemsAreKeptInAFileAndComeBackAsTheyWere(t *testing.T) {
	p := filepath.Join(t.TempDir(), "inbox.json")
	in := Open(p, nil)
	in.RunFinished(run(1), "41 passed")
	in.RunFinished(run(2), "")
	id := in.Items()[1].ID
	in.Dismiss(id)
	got := Open(p, nil).Items()
	if len(got) != 2 || got[0].Ref != "run002" || got[0].Read || got[1].Ref != "run001" || !got[1].Read {
		t.Errorf("after reopening: %+v", got)
	}
	if got[1].Body != "app · Done · 41 passed" || got[0].Body != "app · Done" {
		t.Errorf("bodies %q %q", got[1].Body, got[0].Body)
	}
}

func TestOnlyFiftyAreKeptAndReadOnesGoFirst(t *testing.T) {
	in := Open(filepath.Join(t.TempDir(), "inbox.json"), nil)
	for i := 0; i < 3; i++ {
		in.RunFinished(run(i), "")
	}
	in.Dismiss(in.Items()[2].ID) // run000, the oldest, is read
	in.Dismiss(in.Items()[1].ID) // so is run001
	for i := 3; i < Keep+1; i++ {
		in.RunFinished(run(i), "")
	}
	got := in.Items()
	if len(got) != Keep {
		t.Fatalf("%d items", len(got))
	}
	for _, x := range got {
		if x.Ref == "run000" {
			t.Error("the oldest read item is kept while room was needed")
		}
	}
	// With none read, the oldest unread goes.
	in.Clear()
	for i := 100; i < 130; i++ {
		in.RunFinished(run(i), "")
	}
	if got = in.Items(); len(got) != Keep || got[0].Ref != "run129" {
		t.Errorf("%d items, newest %q", len(got), got[0].Ref)
	}
}

func snap(status services.Status, exit int) services.Snapshot {
	return services.Snapshot{Groups: []services.Group{{Name: "shop", Services: []services.Service{{ID: "c1", Name: "worker", Group: "shop", Status: status, ExitCode: exit}}}}}
}

func TestAConditionHasOneItemWhileItHoldsAndItIsOverWhenItClears(t *testing.T) {
	n := 0
	in := Open(filepath.Join(t.TempDir(), "inbox.json"), func() { n++ })
	in.SyncServices(snap(services.Crashed, 1))
	in.SyncServices(snap(services.Crashed, 1))
	in.SyncServices(snap(services.Unhealthy, 0)) // still down, still one item
	got := in.Items()
	if len(got) != 1 || got[0].Title != "worker crashed" || got[0].Body != "shop · exited with code 1" || got[0].Read || n != 1 {
		t.Fatalf("while down: %+v (%d changes)", got, n)
	}
	in.Dismiss(got[0].ID)
	in.SyncServices(snap(services.Crashed, 1))
	if got = in.Items(); len(got) != 1 {
		t.Fatalf("a dismissed item came back while the condition holds: %+v", got)
	}
	in.SyncServices(snap(services.Running, 0))
	in.SyncServices(snap(services.Crashed, 2)) // down again at once: the same card, unread again
	if got = in.Items(); len(got) != 1 || got[0].Read || got[0].Body != "shop · exited with code 2" {
		t.Fatalf("down again: %+v", got)
	}
	in.SyncServices(services.Snapshot{Error: "Docker is not answering"})
	if got = in.Items(); got[0].Read {
		t.Errorf("an unanswering Docker ended an item: %+v", got)
	}
	in.SyncServices(services.Snapshot{})
	if got = in.Items(); !got[0].Read || got[0].Active {
		t.Errorf("a container that is gone left an item open: %+v", got)
	}
}

func TestHealthItemsFollowTheDiskAndTailscale(t *testing.T) {
	in := Open(filepath.Join(t.TempDir(), "inbox.json"), nil)
	h := health.Snapshot{Ready: true, Disk: &health.Disk{UsedPct: 91, Free: 21 << 30}, Tailscale: health.Tailscale{State: "NeedsLogin", SignedIn: "no"}}
	in.SyncHealth(h)
	got := in.Items()
	if len(got) != 2 || got[0].Kind != Tailscale || got[1].Kind != Disk || got[1].Body != "91% used, 21 GB free" {
		t.Fatalf("%+v", got)
	}
	// A reading that failed does not end them.
	in.SyncHealth(health.Snapshot{Ready: true, Tailscale: health.Tailscale{State: "unknown", SignedIn: "unknown"}})
	if got = in.Items(); got[0].Read || got[1].Read {
		t.Errorf("unreadable readings ended items: %+v", got)
	}
	// Stopped is not signed out; the disk fell.
	in.SyncHealth(health.Snapshot{Ready: true, Disk: &health.Disk{UsedPct: 70}, Tailscale: health.Tailscale{State: "Stopped", SignedIn: "yes"}})
	if got = in.Items(); !got[0].Read || !got[1].Read || len(got) != 2 {
		t.Errorf("after both cleared: %+v", got)
	}
	in.SyncHealth(health.Snapshot{}) // not read yet: nothing
}

func TestADismissedItemOfAConditionThatHoldsIsNeverDropped(t *testing.T) {
	in := Open(filepath.Join(t.TempDir(), "inbox.json"), nil)
	in.SyncHealth(health.Snapshot{Ready: true, Disk: &health.Disk{UsedPct: 91}})
	in.Dismiss(in.Items()[0].ID)
	for i := 0; i < Keep+10; i++ {
		in.RunFinished(run(i), "")
	}
	in.SyncHealth(health.Snapshot{Ready: true, Disk: &health.Disk{UsedPct: 92}})
	n := 0
	for _, x := range in.Items() {
		if x.Kind == Disk {
			n++
			if !x.Read {
				t.Errorf("the dismissed disk item is unread again: %+v", x)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d disk items", n)
	}
}

func TestAContainerThatKeepsCrashingIsOneCardThatComesAndGoes(t *testing.T) {
	in := Open(filepath.Join(t.TempDir(), "inbox.json"), nil)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	in.now = func() time.Time { return at }
	in.SyncServices(snap(services.Crashed, 1))
	for i := 0; i < 5; i++ {
		at = at.Add(time.Minute)
		in.SyncServices(snap(services.Running, 0))
		at = at.Add(time.Minute)
		in.SyncServices(snap(services.Crashed, 1+i))
	}
	got := in.Items()
	if len(got) != 1 || got[0].Read || got[0].Body != "shop · exited with code 5" {
		t.Fatalf("a crash loop: %+v", got)
	}
	// Long after it cleared, it is a new card.
	in.SyncServices(snap(services.Running, 0))
	at = at.Add(time.Hour)
	in.SyncServices(snap(services.Crashed, 1))
	if got = in.Items(); len(got) != 2 || got[0].Read || !got[1].Read {
		t.Errorf("an hour later: %+v", got)
	}
}

func TestACorruptFileIsMovedAsideNotOverwritten(t *testing.T) {
	p := filepath.Join(t.TempDir(), "inbox.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := Open(p, nil)
	in.RunFinished(run(1), "")
	if b, err := os.ReadFile(p + ".bad"); err != nil || string(b) != "{not json" {
		t.Errorf("the corrupt file: %q, %v", b, err)
	}
}
