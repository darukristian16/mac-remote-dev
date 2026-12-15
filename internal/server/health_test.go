package server_test

// Host health through the real seam: fake `df`, `top`, `sysctl` and `tailscale` answer, and what the
// owner reads over the API, the live stream and the push service is checked.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
	"github.com/darukristian16/mac-remote-dev/internal/testkit/pushfake"
)

// df is what `df -k ~` prints for a disk of 1,000,000 blocks of 1 KiB with this many in use.
func df(usedPct int) string {
	return fmt.Sprintf("Filesystem 1024-blocks Used Available Capacity iused ifree %%iused Mounted on\n/dev/disk9s1 1000000 %d %d %d%% 1 1 0%% /System/Volumes/Data\n",
		usedPct*10000, (100-usedPct)*10000, usedPct)
}

const topOut = `Processes: 500 total, 2 running
CPU usage: 50.00% user, 30.00% sys, 20.00% idle
PhysMem: 9G used (2G wired, 3G compressor), 100M unused.
Processes: 501 total, 2 running
CPU usage: 10.10% user, 4.90% sys, 85.00% idle
PhysMem: 12G used (2G wired, 3G compressor), 100M unused.
`

func tailscaleState(state string) testkit.Rule {
	return testkit.Rule{Args: []string{"status", "--json"}, Stdout: fmt.Sprintf(`{"Version":"1.0","BackendState":%q,"Self":{"Online":true}}`, state)}
}

// hostFakes plays a Host at 40% disk, 15% CPU, 12 of 16 GiB, Tailscale running. `disk-full` and
// `signed-out` flags, set by a test, make it 91% full and signed out.
func hostFakes(t *testing.T, f *testkit.Fakes) {
	t.Helper()
	f.Script("df", testkit.Rule{Requires: "disk-full", Stdout: df(91)}, testkit.Rule{Requires: "disk-nearly", Stdout: df(83)},
		testkit.Rule{Requires: "disk-low", Stdout: df(70)}, testkit.Rule{Stdout: df(40)})
	f.Script("top", testkit.Rule{Stdout: topOut})
	f.Script("sysctl", testkit.Rule{Args: []string{"-n", "hw.memsize"}, Stdout: "17179869184\n"},
		testkit.Rule{Args: []string{"-n", "kern.boottime"}, Stdout: "{ sec = 1797274879, usec = 316436 } Tue Dec 15 02:01:19 2026\n"})
	f.Script("tailscale", testkit.Rule{Requires: "signed-out", Args: []string{"status", "--json"}, Stdout: `{"BackendState":"NeedsLogin"}`}, tailscaleState("Running"))
}

type hostHealth struct {
	Error string
	Ready bool
	Disk  *struct {
		UsedPct    int   `json:"used_pct"`
		FreeBytes  int64 `json:"free_bytes"`
		TotalBytes int64 `json:"total_bytes"`
	}
	CPU    *int `json:"cpu_pct"`
	Memory *struct {
		Used  int64 `json:"used_bytes"`
		Total int64 `json:"total_bytes"`
	}
	Boot      time.Time
	Tailscale struct {
		State    string
		SignedIn string `json:"signed_in"`
	}
	Warnings []struct{ Kind, Word string }
}

func healthConsole(t *testing.T, o testkit.Options) *testkit.Console {
	t.Helper()
	o.Health = true
	o.BeforeStart = func(f *testkit.Fakes) { hostFakes(t, f) }
	return testkit.Start(t, o)
}

func readHealth(t *testing.T, c *testkit.Console) hostHealth {
	t.Helper()
	var h hostHealth
	testkit.JSON(t, c.Get(t, testkit.Phone, "/api/health"), &h)
	return h
}

// waitHealth reads the Host until ok likes it.
func waitHealth(t *testing.T, c *testkit.Console, what string, ok func(hostHealth) bool) hostHealth {
	t.Helper()
	var h hostHealth
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if h = readHealth(t, c); h.Ready && ok(h) {
			return h
		}
	}
	t.Fatalf("health never showed %s: %+v", what, h)
	return h
}

func setFlag(t *testing.T, c *testkit.Console, name string, on bool) {
	t.Helper()
	if on {
		c.Fakes.Flag(name)
	} else if err := os.Remove(filepath.Join(c.Fakes.Dir, name+".flag")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestHostHealthShowsTheSixValues(t *testing.T) {
	c := healthConsole(t, testkit.Options{})
	h := waitHealth(t, c, "a reading", func(h hostHealth) bool { return h.Disk != nil })
	if h.Disk.UsedPct != 40 || h.Disk.FreeBytes != 600000<<10 || h.Disk.TotalBytes != 1000000<<10 {
		t.Errorf("disk %+v", *h.Disk)
	}
	if h.CPU == nil || *h.CPU != 15 { // the second sample: 100 - 85.00% idle
		t.Errorf("cpu %v, want 15", h.CPU)
	}
	if h.Memory == nil || h.Memory.Used != 12<<30 || h.Memory.Total != 16<<30 {
		t.Errorf("memory %+v, want 12 of 16 GiB", h.Memory)
	}
	if want := time.Unix(1797274879, 0).UTC(); !h.Boot.Equal(want) {
		t.Errorf("boot %v, want %v", h.Boot, want)
	}
	if h.Tailscale.State != "Running" || h.Tailscale.SignedIn != "yes" {
		t.Errorf("tailscale %+v", h.Tailscale)
	}
	if len(h.Warnings) != 0 {
		t.Errorf("warnings %v on a healthy Host", h.Warnings)
	}
	if calls := c.Fakes.Calls("df"); len(calls) == 0 || calls[0].Args[len(calls[0].Args)-1] != c.Home {
		t.Errorf("df was run as %v, want it on the home folder", calls)
	}
}

func TestHostHealthBeforeTheFirstReadingSaysNotReady(t *testing.T) {
	c := testkit.Start(t, testkit.Options{Health: true, BeforeStart: func(f *testkit.Fakes) {
		hostFakes(t, f)
		f.Script("top", testkit.Rule{Stdout: topOut, DelayMS: 600})
	}})
	if h := readHealth(t, c); h.Ready || h.Disk != nil || len(h.Warnings) != 0 {
		t.Errorf("before the first reading: %+v", h)
	}
}

func TestDiskNearlyFullWarns(t *testing.T) {
	c := healthConsole(t, testkit.Options{})
	setFlag(t, c, "disk-full", true)
	h := waitHealth(t, c, "a disk warning", func(h hostHealth) bool { return len(h.Warnings) > 0 })
	if h.Warnings[0].Kind != "disk" || h.Warnings[0].Word != "Disk 91%" {
		t.Errorf("warnings %v", h.Warnings)
	}
}

func TestTailscaleStates(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rule      testkit.Rule
		state, in string
		warning   string
	}{
		{"running", tailscaleState("Running"), "Running", "yes", ""},
		{"signed out", tailscaleState("NeedsLogin"), "NeedsLogin", "no", "Tailscale signed out"},
		{"stopped", tailscaleState("Stopped"), "Stopped", "yes", "Tailscale off"},
		{"failing", testkit.Rule{Exit: 1, Stderr: "daemon not running"}, "unknown", "unknown", ""},
		{"not json", testkit.Rule{Stdout: "hello"}, "unknown", "unknown", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testkit.Start(t, testkit.Options{Health: true, BeforeStart: func(f *testkit.Fakes) {
				hostFakes(t, f)
				f.Script("tailscale", tc.rule)
			}})
			h := waitHealth(t, c, "a reading", func(h hostHealth) bool { return h.Disk != nil })
			if h.Tailscale.State != tc.state || h.Tailscale.SignedIn != tc.in {
				t.Errorf("tailscale %+v, want %s/%s", h.Tailscale, tc.state, tc.in)
			}
			var words []string
			for _, w := range h.Warnings {
				words = append(words, w.Word)
			}
			if (tc.warning == "") != (len(words) == 0) || (tc.warning != "" && words[0] != tc.warning) {
				t.Errorf("warnings %v, want %q", words, tc.warning)
			}
		})
	}
}

// A program that is missing is no reason for the screen to fail: that value is unknown.
func TestAMissingProgramLeavesOnlyItsValueUnknown(t *testing.T) {
	c := testkit.Start(t, testkit.Options{Health: true,
		Programs:    map[string]string{"tailscale": "/nonexistent/tailscale", "top": "/nonexistent/top"},
		BeforeStart: func(f *testkit.Fakes) { hostFakes(t, f) }})
	h := waitHealth(t, c, "a reading", func(h hostHealth) bool { return h.Disk != nil })
	if h.Tailscale.State != "unknown" || h.CPU != nil || h.Memory != nil || h.Boot.IsZero() {
		t.Errorf("%+v", h)
	}
}

func TestHealthStreamTellsWhenSomethingChanges(t *testing.T) {
	c := healthConsole(t, testkit.Options{})
	waitHealth(t, c, "a reading", func(h hostHealth) bool { return h.Disk != nil })
	res := c.Get(t, testkit.Phone, "/api/events")
	defer res.Body.Close()
	go func() { time.Sleep(200 * time.Millisecond); setFlag(t, c, "disk-full", true) }()
	for _, e := range testkit.ReadEvents(t, res, 40, 5*time.Second) {
		if e.Name == "health" {
			return
		}
	}
	t.Fatal("no health event")
}

func TestOnlyTheOwnersDevicesReadHealth(t *testing.T) {
	c := healthConsole(t, testkit.Options{})
	for _, d := range []string{testkit.Stranger, testkit.NoDevice} {
		if res := c.Get(t, d, "/api/health"); res.StatusCode != 403 {
			t.Errorf("%q: %d, want 403", d, res.StatusCode)
		}
	}
}

func hostPushConsole(t *testing.T, before func(*testkit.Fakes)) (*testkit.Console, *pushfake.Browser) {
	t.Helper()
	f := pushfake.New(t)
	c := testkit.Start(t, testkit.Options{Push: f, Health: true, BeforeStart: func(fk *testkit.Fakes) { hostFakes(t, fk); before(fk) }})
	return c, subscribed(t, c, f)
}

func TestDiskPassingNearlyFullIsPushedOncePerCrossing(t *testing.T) {
	c, b := hostPushConsole(t, func(*testkit.Fakes) {})
	waitHealth(t, c, "a reading", func(h hostHealth) bool { return h.Disk != nil })
	b.Nothing(t)
	setFlag(t, c, "disk-full", true)
	want := push.Message{Title: "Disk nearly full", Body: "91% used, 88 MB free", Tag: "host-disk", URL: "/?open=host"}
	if got := b.Received(t).Message; got != want {
		t.Fatalf("pushed %+v, want %+v", got, want)
	}
	b.Nothing(t) // still full: told once

	// Down to 83% is below the warning but not far enough to be told again.
	setFlag(t, c, "disk-full", false)
	setFlag(t, c, "disk-nearly", true)
	waitHealth(t, c, "83%", func(h hostHealth) bool { return h.Disk.UsedPct == 83 })
	setFlag(t, c, "disk-nearly", false)
	setFlag(t, c, "disk-full", true)
	waitHealth(t, c, "91%", func(h hostHealth) bool { return h.Disk.UsedPct == 91 })
	b.Nothing(t)

	// Down to 70% re-arms it.
	setFlag(t, c, "disk-full", false)
	setFlag(t, c, "disk-low", true)
	waitHealth(t, c, "70%", func(h hostHealth) bool { return h.Disk.UsedPct == 70 })
	setFlag(t, c, "disk-low", false)
	setFlag(t, c, "disk-full", true)
	if got := b.Received(t).Message; got != want {
		t.Fatalf("pushed %+v, want %+v", got, want)
	}
}

func TestADiskAlreadyFullAtStartIsNotPushed(t *testing.T) {
	c, b := hostPushConsole(t, func(f *testkit.Fakes) { f.Flag("disk-full") })
	h := waitHealth(t, c, "the warning", func(h hostHealth) bool { return len(h.Warnings) > 0 })
	if h.Warnings[0].Word != "Disk 91%" {
		t.Errorf("warnings %v", h.Warnings)
	}
	b.Nothing(t)
}

func TestTailscaleSigningOutIsPushedOnce(t *testing.T) {
	c, b := hostPushConsole(t, func(*testkit.Fakes) {})
	waitHealth(t, c, "a reading", func(h hostHealth) bool { return h.Tailscale.State == "Running" })
	b.Nothing(t)
	setFlag(t, c, "signed-out", true)
	want := push.Message{Title: "Tailscale signed out", Body: "Sign the Host back in to keep your way in.", Tag: "host-tailscale", URL: "/?open=host"}
	if got := b.Received(t).Message; got != want {
		t.Fatalf("pushed %+v, want %+v", got, want)
	}
	b.Nothing(t)
	// Signed in again, then out again: told again.
	setFlag(t, c, "signed-out", false)
	waitHealth(t, c, "signed in", func(h hostHealth) bool { return h.Tailscale.SignedIn == "yes" })
	setFlag(t, c, "signed-out", true)
	if got := b.Received(t).Message; got != want {
		t.Fatalf("pushed %+v, want %+v", got, want)
	}
}

func TestTailscaleAlreadySignedOutAtStartIsNotPushed(t *testing.T) {
	c, b := hostPushConsole(t, func(f *testkit.Fakes) { f.Flag("signed-out") })
	waitHealth(t, c, "signed out", func(h hostHealth) bool { return h.Tailscale.SignedIn == "no" })
	b.Nothing(t)
}

// Both a nearly full disk and a signed-out Tailscale are told; the pill shows the first, and it is the way in.
func TestSignedOutComesBeforeANearlyFullDisk(t *testing.T) {
	c := healthConsole(t, testkit.Options{})
	setFlag(t, c, "disk-full", true)
	setFlag(t, c, "signed-out", true)
	h := waitHealth(t, c, "both warnings", func(h hostHealth) bool { return len(h.Warnings) == 2 })
	if h.Warnings[0].Kind != "tailscale" || h.Warnings[1].Kind != "disk" {
		t.Errorf("warnings %v", h.Warnings)
	}
}
