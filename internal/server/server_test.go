package server_test

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

// Every route the Console serves, page files included.
var routes = []string{"/", "/index.html", "/assets/app.js", "/projects", "/licenses/OFL.txt",
	"/api/host", "/api/events", "/api/projects", "/api/projects/hide", "/api/projects/show", "/api/nope"}

func TestOnlyLaptopAndPhoneGetIn(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	for _, dev := range []string{testkit.Stranger, testkit.NoDevice} {
		for _, p := range routes {
			for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
				res := c.Request(t, dev, m, p, nil)
				body, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode != http.StatusForbidden {
					t.Errorf("%q %s %s: got %d, want 403", dev, m, p, res.StatusCode)
				}
				if !strings.Contains(string(body), "may not use the Console") {
					t.Errorf("%q %s %s: body %q", dev, m, p, body)
				}
			}
		}
	}
	for _, dev := range []string{testkit.Laptop, testkit.Phone, "PHONE"} {
		res := c.Get(t, dev, "/api/host")
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: got %d, want 200", dev, res.StatusCode)
		}
	}
}

func TestHostSaysWhoItIsAndWhoAsked(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	var h struct{ Name, Version, Device string }
	testkit.JSON(t, c.Get(t, testkit.Phone, "/api/host"), &h)
	if h.Name != "test-host" || h.Version != "test" || h.Device != testkit.Phone {
		t.Fatalf("got %+v", h)
	}
}

func TestUnknownAPIIsJSON404(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	res := c.Get(t, testkit.Laptop, "/api/nope")
	var e struct{ Error string }
	testkit.JSON(t, res, &e)
	if res.StatusCode != http.StatusNotFound || e.Error == "" {
		t.Fatalf("got %d %+v", res.StatusCode, e)
	}
}

func TestPageIsServedOnEveryScreenPath(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	for _, p := range []string{"/", "/projects", "/files/deep/path"} {
		res := c.Get(t, testkit.Phone, p)
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || !strings.Contains(string(b), "<title>Console</title>") {
			t.Errorf("%s: %d %q", p, res.StatusCode, b)
		}
	}
	res := c.Get(t, testkit.Phone, "/assets/app.js")
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "console.log(1)" || !strings.Contains(res.Header.Get("Content-Type"), "javascript") {
		t.Errorf("asset: %q %s", b, res.Header.Get("Content-Type"))
	}
}

func TestEventsSayHelloThenPing(t *testing.T) {
	c := testkit.Start(t, testkit.Options{Heartbeat: 20 * time.Millisecond})
	res := c.Get(t, testkit.Phone, "/api/events")
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	evs := testkit.ReadEvents(t, res, 3, 2*time.Second)
	if evs[0].Name != "hello" || evs[0].Data != `{"heartbeat_ms":20}` || evs[1].Name != "ping" || evs[2].Name != "ping" {
		t.Fatalf("got %+v", evs)
	}
}

// The fakes, run through the same seam the Console uses, record arguments and play scripts.
func TestFakeProgramsRecordAndPlay(t *testing.T) {
	fk := testkit.NewFakes(t)
	progs := fk.Programs()
	fk.Script(hostprog.Docker,
		testkit.Rule{Args: []string{"start", "web"}, Stderr: "boom", Exit: 1, Times: 1},
		testkit.Rule{Args: []string{"start"}, Stdout: "web\n"},
	)
	ctx := context.Background()
	dir := t.TempDir()

	r1, err := progs.Run(ctx, dir, hostprog.Docker, "start", "web")
	if err != nil || r1.ExitCode != 1 || string(r1.Stderr) != "boom" {
		t.Fatalf("first: %+v %v", r1, err)
	}
	r2, err := progs.Run(ctx, dir, hostprog.Docker, "start", "web")
	if err != nil || r2.ExitCode != 0 || string(r2.Stdout) != "web\n" {
		t.Fatalf("second: %+v %v", r2, err)
	}
	r3, err := progs.Run(ctx, dir, hostprog.Tmux, "ls")
	if err != nil || r3.ExitCode != 0 || len(r3.Stdout) != 0 {
		t.Fatalf("unscripted: %+v %v", r3, err)
	}
	calls := fk.Calls(hostprog.Docker)
	want := [][]string{{"start", "web"}, {"start", "web"}}
	if len(calls) != 2 || !reflect.DeepEqual([][]string{calls[0].Args, calls[1].Args}, want) {
		t.Fatalf("calls %+v", calls)
	}
	if calls[0].Dir == "" || !strings.HasSuffix(calls[0].Dir, dir[strings.LastIndex(dir, "/"):]) {
		t.Fatalf("dir %q, want %q", calls[0].Dir, dir)
	}
	if got := fk.Calls(hostprog.Git); got != nil {
		t.Fatalf("git never ran, got %+v", got)
	}
}

func TestSlowFakeIsStoppedByContext(t *testing.T) {
	fk := testkit.NewFakes(t)
	fk.Script(hostprog.Claude, testkit.Rule{DelayMS: 5000})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := fk.Programs().Run(ctx, "", hostprog.Claude, "remote-control")
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err %v after %s", err, time.Since(start))
	}
}
