package server_test

// Services through the real seam: a fake `docker` answers ps and inspect and streams events; the
// Console's list, actions and notifications are read back over the API.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
	"github.com/darukristian16/mac-remote-dev/internal/testkit/pushfake"
)

// box is one container as the fake's inspect describes it.
type box struct {
	id, name, project, status, health string
	exit, restarts                    int
	port                              string
}

func id(c byte) string { return strings.Repeat(string(c), 64) }

func (b box) inspect() map[string]any {
	state := map[string]any{"Status": b.status, "ExitCode": b.exit,
		"StartedAt": "2026-01-02T03:04:05Z", "FinishedAt": "2026-01-02T04:00:00Z"}
	if b.health != "" {
		state["Health"] = map[string]any{"Status": b.health}
	}
	labels := map[string]string{}
	name := b.name
	if b.project != "" {
		labels["com.docker.compose.project"], labels["com.docker.compose.service"] = b.project, b.name
		name = b.project + "-" + b.name + "-1"
	}
	ports := map[string]any{}
	if b.port != "" {
		ports["8000/tcp"] = []map[string]string{{"HostIp": "0.0.0.0", "HostPort": b.port}}
	}
	return map[string]any{"Id": b.id, "Name": "/" + name, "State": state, "RestartCount": b.restarts,
		"Config": map[string]any{"Labels": labels}, "NetworkSettings": map[string]any{"Ports": ports}}
}

// docker scripts the fake with these containers; more rules go first.
func docker(t *testing.T, f *testkit.Fakes, boxes []box, more ...testkit.Rule) {
	t.Helper()
	var ids []string
	var l []any
	for _, b := range boxes {
		ids = append(ids, b.id)
		l = append(l, b.inspect())
	}
	out, _ := json.Marshal(l)
	f.Script("docker", append(more,
		testkit.Rule{Args: []string{"ps"}, Stdout: strings.Join(ids, "\n") + "\n"},
		testkit.Rule{Args: []string{"inspect"}, Stdout: string(out)},
		testkit.Rule{Args: []string{"events"}, Follow: "events.stream"})...)
}

// emit appends one event to the fake's stream.
func emit(t *testing.T, f *testkit.Fakes, action, id string, attrs map[string]string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"Type": "container", "Action": action, "Actor": map[string]any{"ID": id, "Attributes": attrs}})
	s, err := os.OpenFile(filepath.Join(f.Dir, "events.stream"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	must(t, err)
	_, err = s.Write(append(b, '\n'))
	must(t, err)
	must(t, s.Close())
}

var shop = []box{
	{id: id('a'), name: "api", project: "shop", status: "running", health: "healthy", port: "8000"},
	{id: id('b'), name: "search", project: "shop", status: "running", health: "starting"},
	{id: id('c'), name: "migrate", project: "shop", status: "exited"},
	{id: id('d'), name: "loner", status: "created"},
}

func servicesConsole(t *testing.T, boxes []box, o testkit.Options) *testkit.Console {
	t.Helper()
	o.Services = true
	o.BeforeStart = func(f *testkit.Fakes) {
		must(t, os.WriteFile(filepath.Join(f.Dir, "events.stream"), nil, 0o644))
		docker(t, f, boxes)
	}
	return testkit.Start(t, o)
}

type svcList struct {
	Error  string
	Groups []struct {
		Name     string
		Services []struct {
			ID, Name, Status string
			ExitCode         int `json:"exit_code"`
			Port             int
		}
	}
}

// statuses is "group/name=status" of every container, in the order listed.
func statuses(t *testing.T, c *testkit.Console) []string {
	t.Helper()
	var l svcList
	testkit.JSON(t, c.Get(t, testkit.Phone, "/api/services"), &l)
	var out []string
	for _, g := range l.Groups {
		for _, s := range g.Services {
			out = append(out, g.Name+"/"+s.Name+"="+s.Status)
		}
	}
	return out
}

func waitStatuses(t *testing.T, c *testkit.Console, want ...string) {
	t.Helper()
	var got []string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if got = statuses(t, c); slices.Equal(got, want) {
			return
		}
	}
	t.Fatalf("services\n got %v\nwant %v", got, want)
}

func with(boxes []box, name string, change func(*box)) []box {
	out := slices.Clone(boxes)
	for i := range out {
		if out[i].name == name {
			change(&out[i])
		}
	}
	return out
}

func TestContainersAreListedByComposeProject(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	var l svcList
	testkit.JSON(t, c.Get(t, testkit.Phone, "/api/services"), &l)
	if p := l.Groups[0].Services[0].Port; p != 8000 {
		t.Fatalf("port %d", p)
	}
}

// The events of `docker stop`, `docker kill -s HUP` and a crash, as measured on OrbStack 29.8.2
// (internal/services/testdata/events.jsonl).
func TestCrashedOnlyWhenNobodyAskedItToStop(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	stream := c.Get(t, testkit.Phone, "/api/events")
	defer stream.Body.Close()

	// A requested stop: kill, stop, die with 137.
	stopped := with(shop, "api", func(b *box) { b.status, b.health, b.exit = "exited", "", 137 })
	docker(t, c.Fakes, stopped)
	emit(t, c.Fakes, "kill", id('a'), map[string]string{"signal": "15"})
	emit(t, c.Fakes, "kill", id('a'), map[string]string{"signal": "9"})
	emit(t, c.Fakes, "stop", id('a'), nil)
	emit(t, c.Fakes, "die", id('a'), map[string]string{"exitCode": "137"})
	waitStatuses(t, c, "shop/api=stopped", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")

	// A reload signal asks for no stop: the death that follows is a crash.
	emit(t, c.Fakes, "kill", id('b'), map[string]string{"signal": "1"})
	crashed := with(stopped, "search", func(b *box) { b.status, b.health, b.exit = "exited", "", 137 })
	docker(t, c.Fakes, crashed)
	emit(t, c.Fakes, "die", id('b'), map[string]string{"exitCode": "137"})
	waitStatuses(t, c, "shop/api=stopped", "shop/migrate=stopped", "shop/search=crashed", "Other/loner=stopped")

	saw := false
	for _, e := range testkit.ReadEvents(t, stream, 30, 10*time.Second) {
		saw = saw || e.Name == "services"
	}
	if !saw {
		t.Fatal("the live stream did not say the services changed")
	}
}

func TestARestartedConsoleKnowsWhyContainersStopped(t *testing.T) {
	home, conf := t.TempDir(), filepath.Join(t.TempDir(), "config.json")
	down := with(with(shop, "api", func(b *box) { b.status, b.health, b.exit = "exited", "", 137 }),
		"search", func(b *box) { b.status, b.health, b.exit = "exited", "", 137 })
	first := servicesConsole(t, shop, testkit.Options{Home: home, Config: conf})
	waitStatuses(t, first, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	docker(t, first.Fakes, down)
	emit(t, first.Fakes, "stop", id('a'), nil)
	emit(t, first.Fakes, "die", id('a'), map[string]string{"exitCode": "137"})
	emit(t, first.Fakes, "die", id('b'), map[string]string{"exitCode": "137"})
	waitStatuses(t, first, "shop/api=stopped", "shop/migrate=stopped", "shop/search=crashed", "Other/loner=stopped")

	f := pushfake.New(t)
	again := servicesConsole(t, down, testkit.Options{Home: home, Config: conf, Push: f})
	b := subscribed(t, again, f)
	waitStatuses(t, again, "shop/api=stopped", "shop/migrate=stopped", "shop/search=crashed", "Other/loner=stopped")
	b.Nothing(t)
}

func TestAContainerThatDiedUnwatched(t *testing.T) {
	c := servicesConsole(t, []box{
		{id: id('a'), name: "one", status: "exited", exit: 143},
		{id: id('b'), name: "two", status: "exited", exit: 2},
		{id: id('c'), name: "three", status: "restarting", exit: 5, restarts: 4},
	}, testkit.Options{})
	waitStatuses(t, c, "Other/one=stopped", "Other/three=crashed", "Other/two=exited")
}

func TestCrashedAndUnhealthyNotifyOnce(t *testing.T) {
	f := pushfake.New(t)
	c := servicesConsole(t, shop, testkit.Options{Push: f})
	b := subscribed(t, c, f)
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	sick := with(shop, "api", func(b *box) { b.health = "unhealthy" })
	for _, boxes := range [][]box{sick, shop, sick} { // a flapping health check
		docker(t, c.Fakes, boxes)
		emit(t, c.Fakes, "health_status: x", id('a'), nil)
		time.Sleep(500 * time.Millisecond)
	}
	got := b.Received(t).Message
	if got.Title != "api · Unhealthy" || got.Body != "shop" || got.URL != "/?open=service:"+id('a') || got.Tag != "svc-"+id('a')[:12] {
		t.Fatalf("%+v", got)
	}
	b.Nothing(t)
	docker(t, c.Fakes, with(shop, "search", func(b *box) { b.status, b.health, b.exit = "exited", "", 1 }))
	emit(t, c.Fakes, "die", id('b'), map[string]string{"exitCode": "1"})
	if got := b.Received(t).Message; got.Title != "search · Crashed" || got.Body != "shop · exit 1" {
		t.Fatalf("%+v", got)
	}
}

func TestServiceActions(t *testing.T) {
	c := servicesConsole(t, with(shop, "search", func(b *box) { b.status, b.health, b.exit = "exited", "", 1 }), testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=exited", "Other/loner=stopped")
	ran := func(verb string) (out []string) {
		for _, x := range c.Fakes.Calls("docker") {
			if x.Args[0] == verb {
				out = append(out, strings.Join(x.Args, " "))
			}
		}
		return out
	}
	post := func(path string, body any, status int) string {
		t.Helper()
		res := c.Post(t, testkit.Phone, path, body)
		var e struct{ Error string }
		if res.StatusCode != status {
			t.Fatalf("%s: %d, want %d", path, res.StatusCode, status)
		}
		testkit.JSON(t, res, &e)
		return e.Error
	}
	post("/api/services/"+id('a')+"/restart", map[string]any{}, http.StatusOK)
	post("/api/services/"+id('a')+"/stop", map[string]any{}, http.StatusOK)
	post("/api/services/"+id('a')+"/start", map[string]any{}, http.StatusOK)
	// Restart all restarts what is up: neither the stopped job nor the one that is down.
	post("/api/services/group", map[string]string{"group": "shop"}, http.StatusOK)
	want := []string{"restart " + id('a'), "restart " + id('a')}
	if got := ran("restart"); !slices.Equal(got, want) {
		t.Fatalf("restart ran %v, want %v", got, want)
	}
	if got := ran("stop"); !slices.Equal(got, []string{"stop " + id('a')}) {
		t.Fatalf("stop ran %v", got)
	}
	if got := ran("start"); !slices.Equal(got, []string{"start " + id('a')}) {
		t.Fatalf("start ran %v", got)
	}

	// Only what is listed, and only those three.
	post("/api/services/--all/stop", map[string]any{}, http.StatusNotFound)
	post("/api/services/"+id('a')+"/rm", map[string]any{}, http.StatusUnprocessableEntity)
	post("/api/services/group", map[string]string{"group": "nothing"}, http.StatusUnprocessableEntity)
	res := c.Post(t, testkit.Stranger, "/api/services/"+id('a')+"/stop", map[string]any{})
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("stranger: %d", res.StatusCode)
	}

	// Docker's reason reaches the page.
	docker(t, c.Fakes, shop, testkit.Rule{Args: []string{"start"}, Stderr: "Error response from daemon: port is already allocated\n", Exit: 1})
	if why := post("/api/services/"+id('a')+"/start", map[string]any{}, http.StatusUnprocessableEntity); !strings.Contains(why, "port is already allocated") {
		t.Fatalf("reason %q", why)
	}
}

func TestDockerNotRunningSaysSo(t *testing.T) {
	c := testkit.Start(t, testkit.Options{Services: true, BeforeStart: func(f *testkit.Fakes) {
		f.Script("docker", testkit.Rule{Stderr: "Cannot connect to the Docker daemon\n", Exit: 1})
	}})
	var l svcList
	for end := time.Now().Add(5 * time.Second); l.Error == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		testkit.JSON(t, c.Get(t, testkit.Phone, "/api/services"), &l)
	}
	if !strings.Contains(l.Error, "Cannot connect") || len(l.Groups) != 0 {
		t.Fatalf("%+v", l)
	}
}

// Docker restarts a crashed container within a tenth of a second, so it is often running again by the
// time the list is read.
func TestACrashThatDockerRestartsAtOnceIsStillACrash(t *testing.T) {
	f := pushfake.New(t)
	c := servicesConsole(t, shop, testkit.Options{Push: f})
	b := subscribed(t, c, f)
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	emit(t, c.Fakes, "die", id('a'), map[string]string{"exitCode": "7"})
	emit(t, c.Fakes, "start", id('a'), nil)
	waitStatuses(t, c, "shop/api=crashed", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	if got := b.Received(t).Message; got.Title != "api · Crashed" {
		t.Fatalf("%+v", got)
	}
	// A restart that was asked for is not one.
	emit(t, c.Fakes, "kill", id('b'), map[string]string{"signal": "15"})
	emit(t, c.Fakes, "die", id('b'), map[string]string{"exitCode": "143"})
	emit(t, c.Fakes, "start", id('b'), nil)
	b.Nothing(t)
}

func TestRestartAllLeavesEverythingThatIsDown(t *testing.T) {
	down := with(shop, "migrate", func(b *box) { b.exit = 1 }) // a one-time job that failed
	down = with(down, "loner", func(b *box) { b.project, b.status = "shop", "exited" })
	c := servicesConsole(t, down, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/loner=stopped", "shop/migrate=exited", "shop/search=running")
	res := c.Post(t, testkit.Phone, "/api/services/group", map[string]string{"group": "shop"})
	res.Body.Close()
	var got []string
	for _, x := range c.Fakes.Calls("docker") {
		if x.Args[0] == "restart" {
			got = x.Args
		}
	}
	if want := []string{"restart", id('a'), id('b')}; !slices.Equal(got, want) {
		t.Fatalf("restart ran %v, want %v", got, want)
	}
}

func TestContainersOfNoProjectHaveNoRestartAll(t *testing.T) {
	c := servicesConsole(t, []box{{id: id('a'), name: "one", status: "running"}, {id: id('b'), name: "two", status: "running"}}, testkit.Options{})
	waitStatuses(t, c, "Other/one=running", "Other/two=running")
	res := c.Post(t, testkit.Phone, "/api/services/group", map[string]string{"group": "Other"})
	res.Body.Close()
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("%d", res.StatusCode)
	}
}

// A restart that kills the container and cannot start it again leaves it crashed, not "stopped on request".
func TestAFailedRestartIsNotARequestedStop(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	down := with(shop, "api", func(b *box) { b.status, b.health, b.exit = "exited", "", 137 })
	docker(t, c.Fakes, down, testkit.Rule{Args: []string{"restart"}, Stderr: "Error response from daemon: port is already allocated\n", Exit: 1, DelayMS: 600})
	done := make(chan struct{})
	go func() {
		defer close(done)
		res := c.Post(t, testkit.Phone, "/api/services/"+id('a')+"/restart", map[string]any{})
		res.Body.Close()
	}()
	time.Sleep(200 * time.Millisecond) // while docker is at it
	emit(t, c.Fakes, "kill", id('a'), map[string]string{"signal": "15"})
	emit(t, c.Fakes, "die", id('a'), map[string]string{"exitCode": "137"})
	<-done
	waitStatuses(t, c, "shop/api=crashed", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
}

// A container that was down before a restart that fails is as it was: nothing took it down.
func TestAFailedRestartOfAStoppedContainerLeavesItStopped(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	down := with(shop, "api", func(b *box) { b.status, b.health, b.exit = "exited", "", 137 })
	docker(t, c.Fakes, down, testkit.Rule{Args: []string{"restart"}, Stderr: "Error response from daemon: port is already allocated\n", Exit: 1})
	emit(t, c.Fakes, "stop", id('a'), nil)
	emit(t, c.Fakes, "die", id('a'), map[string]string{"exitCode": "137"})
	waitStatuses(t, c, "shop/api=stopped", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	res := c.Post(t, testkit.Phone, "/api/services/"+id('a')+"/restart", map[string]any{})
	res.Body.Close()
	waitStatuses(t, c, "shop/api=stopped", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
}

// Restarting one that has just crashed ends the crash: it does not go on showing for its ten seconds.
func TestARestartEndsACrashStillShowing(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	emit(t, c.Fakes, "die", id('a'), map[string]string{"exitCode": "7"})
	emit(t, c.Fakes, "start", id('a'), nil)
	waitStatuses(t, c, "shop/api=crashed", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	res := c.Post(t, testkit.Phone, "/api/services/"+id('a')+"/restart", map[string]any{})
	res.Body.Close()
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
}

func TestAnActionWhileDockerIsDownSaysSo(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	c.Fakes.Script("docker", testkit.Rule{Stderr: "Cannot connect to the Docker daemon\n", Exit: 1})
	waitStatuses(t, c)
	res := c.Post(t, testkit.Phone, "/api/services/"+id('a')+"/stop", map[string]any{})
	var e struct{ Error string }
	testkit.JSON(t, res, &e)
	if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(e.Error, "Cannot connect") {
		t.Fatalf("%d %q", res.StatusCode, e.Error)
	}
}

// logStream opens the log of a container and reads its events as they come.
func logStream(t *testing.T, c *testkit.Console, path string, header ...string) (next func() (string, string), close func()) {
	t.Helper()
	req, err := http.NewRequest("GET", c.URL+path, nil)
	must(t, err)
	req.Header.Set(testkit.DeviceHeader, testkit.Phone)
	if len(header) == 2 {
		req.Header.Set(header[0], header[1])
	}
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d", path, res.StatusCode)
	}
	t.Cleanup(func() { res.Body.Close() })
	events := make(chan [2]string, 100)
	go func() {
		var name string
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				name = v
			} else if v, ok := strings.CutPrefix(sc.Text(), "data: "); ok && name != "ping" {
				events <- [2]string{name, v}
			}
		}
		events <- [2]string{"closed", ""}
	}()
	return func() (string, string) {
		t.Helper()
		select {
		case e := <-events:
			return e[0], e[1]
		case <-time.After(5 * time.Second):
			t.Fatal("no log event")
			return "", ""
		}
	}, func() { res.Body.Close() }
}

func stamp(n int, text string) string {
	return fmt.Sprintf("2026-01-02T03:04:%02d.000000000Z %s\n", n, text)
}

func TestContainerLogsStream(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	follow := filepath.Join(c.Fakes.Dir, "logs.stream")
	must(t, os.WriteFile(follow, []byte(stamp(1, "\x1b[32mready\x1b[0m")+stamp(2, "<b>not markup</b>")), 0o644))
	docker(t, c.Fakes, shop, testkit.Rule{Args: []string{"logs"}, Follow: "logs.stream"})
	next, _ := logStream(t, c, "/api/services/"+id('a')+"/logs")
	var got []struct{ T, S string }
	read := func() []string {
		t.Helper()
		name, data := next()
		if name != "lines" {
			t.Fatalf("event %s %s", name, data)
		}
		must(t, json.Unmarshal([]byte(data), &got))
		var out []string
		for _, l := range got {
			out = append(out, l.S)
		}
		return out
	}
	if l := read(); !slices.Equal(l, []string{"ready", "<b>not markup</b>"}) {
		t.Fatalf("%q", l)
	}
	s, err := os.OpenFile(follow, os.O_APPEND|os.O_WRONLY, 0o644)
	must(t, err)
	_, _ = s.WriteString(stamp(3, "later"))
	must(t, s.Close())
	if l := read(); !slices.Equal(l, []string{"later"}) {
		t.Fatalf("%q", l)
	}
	want := []string{"logs", "--follow", "--timestamps", "--tail", "500", id('a')}
	calls := c.Fakes.Calls("docker")
	if !slices.ContainsFunc(calls, func(x testkit.Call) bool { return slices.Equal(x.Args, want) }) {
		t.Fatal("docker logs was not run as expected")
	}
	must(t, os.Remove(follow)) // the container stops: docker logs ends
	if name, data := next(); name != "end" {
		t.Fatalf("%s %s", name, data)
	}
}

func TestContainerLogsGoOnFromWhereTheyWere(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	docker(t, c.Fakes, shop, testkit.Rule{Args: []string{"logs"}, Stdout: stamp(1, "one") + stamp(2, "two") + stamp(3, "three")})
	at := "2026-01-02T03:04:02.000000000Z"
	for _, tc := range []struct{ path, header string }{
		{"/api/services/" + id('a') + "/logs?since=" + at, ""},
		{"/api/services/" + id('a') + "/logs", at}, // the browser's own reconnect
	} {
		var header []string
		if tc.header != "" {
			header = []string{"Last-Event-ID", tc.header}
		}
		next, _ := logStream(t, c, tc.path, header...)
		if name, data := next(); name != "lines" || !strings.Contains(data, "three") || strings.Contains(data, "two") {
			t.Fatalf("%s %s", name, data)
		}
	}
	calls := c.Fakes.Calls("docker")
	if !slices.ContainsFunc(calls, func(x testkit.Call) bool {
		// As many as the page keeps: fewer would leave a hole after a long sleep.
		return slices.Contains(x.Args, "--since") && slices.Contains(x.Args, "2026-01-02T03:04:02Z") && slices.Contains(x.Args, "1500")
	}) {
		t.Fatal("docker logs was not asked for what came since")
	}
}

func TestContainerLogsThatCannotBeRead(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	docker(t, c.Fakes, shop, testkit.Rule{Args: []string{"logs"}, Stderr: "Error response from daemon: configured logging driver does not support reading\n", Exit: 1})
	next, _ := logStream(t, c, "/api/services/"+id('a')+"/logs")
	if name, data := next(); name != "fail" || !strings.Contains(data, "does not support reading") {
		t.Fatalf("%s %s", name, data)
	}
	// Only a container that is listed, and only from the Console's own page.
	for path, origin := range map[string]string{"/api/services/--since/logs": "", "/api/services/" + id('f') + "/logs": "",
		"/api/services/" + id('a') + "/logs": "https://elsewhere.example"} {
		req, err := http.NewRequest("GET", c.URL+path, nil)
		must(t, err)
		req.Header.Set(testkit.DeviceHeader, testkit.Phone)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound && res.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s: %d", path, origin, res.StatusCode)
		}
	}
}

func TestLeavingTheLogStopsDockerLogs(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	must(t, os.WriteFile(filepath.Join(c.Fakes.Dir, "logs.stream"), []byte(stamp(1, "one")), 0o644))
	docker(t, c.Fakes, shop, testkit.Rule{Args: []string{"logs"}, Follow: "logs.stream"})
	running := func() bool {
		return exec.Command("pgrep", "-f", c.Fakes.Dir+"/docker logs").Run() == nil
	}
	next, leave := logStream(t, c, "/api/services/"+id('a')+"/logs")
	next()
	if !running() {
		t.Fatal("no docker logs while the page reads it")
	}
	leave()
	for end := time.Now().Add(5 * time.Second); running(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("docker logs outlived its reader")
		}
	}
}

// A container that floods its log sends the page at most ten batches a second, the newest lines, and
// says how many it left out.
func TestAFloodedLogIsBatchedAndSaysWhatItSkipped(t *testing.T) {
	c := servicesConsole(t, shop, testkit.Options{})
	waitStatuses(t, c, "shop/api=running", "shop/migrate=stopped", "shop/search=running", "Other/loner=stopped")
	var flood strings.Builder
	for i := range 6000 {
		fmt.Fprintf(&flood, "2026-01-02T03:04:05.%09dZ line %d\n", i, i)
	}
	docker(t, c.Fakes, shop, testkit.Rule{Args: []string{"logs"}, Stdout: flood.String()})
	next, _ := logStream(t, c, "/api/services/"+id('a')+"/logs")
	var batches, lines, skipped int
	var last string
	for {
		name, data := next()
		if name == "end" {
			break
		}
		var got []struct{ T, S string }
		must(t, json.Unmarshal([]byte(data), &got))
		batches++
		for _, l := range got {
			var n int
			if _, err := fmt.Sscanf(l.S, "… %d lines skipped", &n); err == nil {
				skipped += n
				continue
			}
			lines++
			last = l.S
		}
		// With its "skipped" line a batch must fit what the page keeps, or the page drops that line first.
		if len(got) > 1500 {
			t.Fatalf("a batch of %d lines", len(got))
		}
	}
	if batches > 20 || lines+skipped != 6000 || last != "line 5999" {
		t.Fatalf("%d batches, %d lines, %d skipped, last %q", batches, lines, skipped, last)
	}
}
