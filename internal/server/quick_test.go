package server_test

// Quick commands through the real seam: they are saved and listed over the API; a run goes through
// real tmux on the test's own socket, with zsh (no rc files) as the owner's shell; its output is
// read from the event stream and the Console's push says how it ended.

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/local"
	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
	"github.com/darukristian16/mac-remote-dev/internal/testkit/pushfake"
)

type quickCmd struct {
	ID, Name, Command string
	Confirm           bool
}

type runView struct {
	ID        string
	Project   string
	CommandID string `json:"command_id"`
	Name      string
	Command   string
	State     string
	Exit      int
	Outcome   string
	Error     string
	RunID     string `json:"run_id"`
}

// quickHost is a Console with a Project, on real tmux.
type quickHost struct {
	h       realHost
	c       *testkit.Console
	project string
}

func newQuickHost(t *testing.T, push *pushfake.Service) quickHost {
	t.Helper()
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	shell := filepath.Join(t.TempDir(), "zsh")
	must(t, os.WriteFile(shell, []byte("#!/bin/sh\nexec /bin/zsh -f \"$@\"\n"), 0o755))
	c := testkit.Start(t, testkit.Options{Home: home, Shell: "/bin/sh", Programs: h.programs(), Quick: true, QuickShell: shell, Push: push})
	return quickHost{h, c, canon(t, filepath.Join(home, "dev/projects/app"))}
}

func (q quickHost) save(t *testing.T, body map[string]any) (int, []quickCmd, string) {
	t.Helper()
	body["project"] = q.project
	res := q.c.Post(t, testkit.Phone, "/api/quick", body)
	var out struct {
		Commands []quickCmd
		Error    string
	}
	code := res.StatusCode
	testkit.JSON(t, res, &out)
	return code, out.Commands, out.Error
}

func (q quickHost) add(t *testing.T, name, command string, confirm bool) quickCmd {
	t.Helper()
	code, l, msg := q.save(t, map[string]any{"name": name, "command": command, "confirm": confirm})
	if code != 200 {
		t.Fatalf("save %s: %d %s", name, code, msg)
	}
	return l[len(l)-1]
}

func (q quickHost) run(t *testing.T, cmd quickCmd, confirmed bool) (int, runView) {
	t.Helper()
	res := q.c.Post(t, testkit.Phone, "/api/runs", map[string]any{"project": q.project, "command": cmd.ID, "confirmed": confirmed})
	var r runView
	code := res.StatusCode
	testkit.JSON(t, res, &r)
	return code, r
}

func (q quickHost) get(t *testing.T, id string) runView {
	t.Helper()
	var r runView
	testkit.JSON(t, q.c.Get(t, testkit.Phone, "/api/runs/"+id), &r)
	return r
}

func (q quickHost) wait(t *testing.T, id, state string) runView {
	t.Helper()
	var r runView
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		if r = q.get(t, id); r.State == state {
			return r
		}
	}
	t.Fatalf("run %s is %q, want %q", id, r.State, state)
	return r
}

// output reads a run's event stream to its end: the text, and the run as the "end" event says it.
func (q quickHost) output(t *testing.T, id string) (string, runView) {
	t.Helper()
	res := q.c.Get(t, testkit.Phone, "/api/runs/"+id+"/output")
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("output: %d %s", res.StatusCode, ct)
	}
	var text strings.Builder
	var end runView
	sc := bufio.NewScanner(res.Body)
	var name string
	done := make(chan struct{})
	go func() {
		defer close(done)
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data := strings.TrimPrefix(line, "data: ")
				if name == "text" {
					var d struct{ Text string }
					if err := jsonUnmarshal(data, &d); err == nil {
						text.WriteString(d.Text)
					}
				}
				if name == "end" {
					_ = jsonUnmarshal(data, &end)
					return
				}
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the output never ended; read %q", text.String())
	}
	return text.String(), end
}

func TestQuickCommandsAreSavedPerProjectAndComeBackInOrder(t *testing.T) {
	q := newQuickHost(t, nil)
	test := q.add(t, "Run tests", "make test", false)
	deploy := q.add(t, "Deploy", "./deploy prod", true)
	if len(test.ID) != 8 || test.ID == deploy.ID {
		t.Errorf("ids %q %q", test.ID, deploy.ID)
	}
	var l struct{ Commands []quickCmd }
	testkit.JSON(t, q.c.Get(t, testkit.Phone, "/api/quick?project="+q.project), &l)
	if len(l.Commands) != 2 || l.Commands[0] != test || l.Commands[1] != deploy || !l.Commands[1].Confirm {
		t.Errorf("listed %+v", l.Commands)
	}
	// An edit keeps the id; a rename is not a new command.
	code, l2, _ := q.save(t, map[string]any{"id": test.ID, "name": "Tests", "command": "make test-all", "confirm": true})
	if code != 200 || len(l2) != 2 || l2[0].ID != test.ID || l2[0].Name != "Tests" || !l2[0].Confirm {
		t.Errorf("edit: %d %+v", code, l2)
	}
	// Deleting returns what it removed, so the page can put it back with the same id.
	res := q.c.Post(t, testkit.Phone, "/api/quick/delete", map[string]any{"project": q.project, "id": deploy.ID})
	var d struct {
		Commands []quickCmd
		Deleted  quickCmd
	}
	testkit.JSON(t, res, &d)
	if len(d.Commands) != 1 || d.Deleted != deploy {
		t.Fatalf("delete: %+v", d)
	}
	if code, l3, _ := q.save(t, map[string]any{"id": deploy.ID, "name": deploy.Name, "command": deploy.Command, "confirm": true}); code != 200 || len(l3) != 2 || l3[1].ID != deploy.ID {
		t.Errorf("undo: %d %+v", code, l3)
	}
}

func TestQuickCommandsAreCheckedWhenSaved(t *testing.T) {
	q := newQuickHost(t, nil)
	q.add(t, "Tests", "make test", false)
	for name, tc := range map[string]struct {
		body map[string]any
		code int
		want string
	}{
		"no name":      {map[string]any{"name": "  ", "command": "x"}, 422, "name"},
		"no command":   {map[string]any{"name": "A", "command": ""}, 422, "command"},
		"long name":    {map[string]any{"name": strings.Repeat("n", 61), "command": "x"}, 422, "60"},
		"long command": {map[string]any{"name": "A", "command": strings.Repeat("c", 4001)}, 422, "4000"},
		"duplicate":    {map[string]any{"name": "tests", "command": "x"}, 409, "already has"},
		"bad id":       {map[string]any{"id": "../../x", "name": "A", "command": "x"}, 422, "not a Quick command"},
	} {
		code, _, msg := q.save(t, tc.body)
		if code != tc.code || !strings.Contains(msg, tc.want) {
			t.Errorf("%s: %d %q", name, code, msg)
		}
	}
	res := q.c.Post(t, testkit.Phone, "/api/quick", map[string]any{"project": "/not/a/project", "name": "A", "command": "x"})
	if res.StatusCode != 404 {
		t.Errorf("a folder that is not a Project: %d", res.StatusCode)
	}
	for _, d := range []string{testkit.Stranger, testkit.NoDevice} {
		if res := q.c.Get(t, d, "/api/runs"); res.StatusCode != 403 {
			t.Errorf("%q: %d", d, res.StatusCode)
		}
	}
}

func TestARunShowsItsOutputAndHowItEnded(t *testing.T) {
	q := newQuickHost(t, nil)
	ok := q.add(t, "Hello", "echo hello; pwd", false)
	bad := q.add(t, "Fail", "echo nope; exit 3", false)

	code, r := q.run(t, ok, false)
	if code != 200 || r.State != "running" || r.Outcome != "Running" || r.Command != "echo hello; pwd" || r.Project != q.project {
		t.Fatalf("start: %d %+v", code, r)
	}
	done := q.wait(t, r.ID, "done")
	if done.Outcome != "Done" {
		t.Errorf("%+v", done)
	}
	text, end := q.output(t, r.ID)
	if text != "hello\n"+q.project+"\n" || end.Outcome != "Done" {
		t.Errorf("output %q, end %+v", text, end)
	}

	_, r2 := q.run(t, bad, false)
	if f := q.wait(t, r2.ID, "failed"); f.Outcome != "Failed · exit 3" || f.Exit != 3 {
		t.Errorf("%+v", f)
	}

	var l struct{ Runs []runView }
	testkit.JSON(t, q.c.Get(t, testkit.Phone, "/api/runs?project="+q.project), &l)
	if len(l.Runs) != 2 || l.Runs[0].ID != r2.ID || l.Runs[1].ID != r.ID {
		t.Errorf("recent runs, newest first: %+v", l.Runs)
	}
	if res := q.c.Get(t, testkit.Phone, "/api/runs/aaaaaaaaaaaa"); res.StatusCode != 404 {
		t.Errorf("an unknown run: %d", res.StatusCode)
	}
}

func TestTheStreamGoesOnFromWhereItWas(t *testing.T) {
	q := newQuickHost(t, nil)
	_, r := q.run(t, q.add(t, "Steps", "echo one; echo two", false), false)
	q.wait(t, r.ID, "done")
	res := q.c.Get(t, testkit.Phone, "/api/runs/"+r.ID+"/output")
	first := testkit.ReadEvents(t, res, 1, 5*time.Second)[0]
	res.Body.Close()
	if first.Name != "text" || !strings.Contains(first.Data, "one") {
		t.Fatalf("first %+v", first)
	}
	// What tmux wrote is "one\r\ntwo\r\n", 10 bytes: reconnecting from there gives nothing but the end.
	req := q.c.Request(t, testkit.Phone, "GET", "/api/runs/"+r.ID+"/output?from=10", nil)
	defer req.Body.Close()
	if e := testkit.ReadEvents(t, req, 1, 5*time.Second)[0]; e.Name != "end" {
		t.Errorf("from the end: %+v", e)
	}
}

func TestACommandThatAsksFirstIsNotRunUnconfirmed(t *testing.T) {
	q := newQuickHost(t, nil)
	deploy := q.add(t, "Deploy", "echo deployed", true)
	before := len(q.h.tmuxSessions(t))
	code, r := q.run(t, deploy, false)
	if code != 422 || !strings.Contains(r.Error, "confirm") {
		t.Errorf("unconfirmed: %d %+v", code, r)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(q.h.tmuxSessions(t)); n != before {
		t.Errorf("tmux sessions went from %d to %d", before, n)
	}
	var l struct{ Runs []runView }
	testkit.JSON(t, q.c.Get(t, testkit.Phone, "/api/runs"), &l)
	if len(l.Runs) != 0 {
		t.Errorf("a run was recorded: %+v", l.Runs)
	}
	code, r = q.run(t, deploy, true)
	if code != 200 {
		t.Fatalf("confirmed: %d %+v", code, r)
	}
	q.wait(t, r.ID, "done")
}

func TestOnlyOneRunOfACommandAtATime(t *testing.T) {
	q := newQuickHost(t, nil)
	slow := q.add(t, "Slow", "sleep 60", false)
	_, r := q.run(t, slow, false)
	code, busy := q.run(t, slow, false)
	if code != 409 || busy.RunID != r.ID || !strings.Contains(busy.Error, "running already") {
		t.Errorf("second: %d %+v", code, busy)
	}
	res := q.c.Post(t, testkit.Phone, "/api/runs/"+r.ID+"/stop", struct{}{})
	var stopped runView
	testkit.JSON(t, res, &stopped)
	if res.StatusCode != 200 || stopped.State != "stopped" || stopped.Outcome != "Stopped" {
		t.Fatalf("stop: %d %+v", res.StatusCode, stopped)
	}
	if res := q.c.Post(t, testkit.Phone, "/api/runs/"+r.ID+"/stop", struct{}{}); res.StatusCode != 409 {
		t.Errorf("stopping again: %d", res.StatusCode)
	}
	if code, _ := q.run(t, slow, false); code != 200 {
		t.Errorf("after stopping: %d", code)
	}
}

func TestTurningOffStopsRunningQuickCommands(t *testing.T) {
	q := newQuickHost(t, nil)
	must(t, q.h.tmuxNew(t, "main"))
	_, r := q.run(t, q.add(t, "Slow", "sleep 60", false), false)
	must(t, local.Off(context.Background(), q.c.HookSocket))
	if got := q.get(t, r.ID); got.State != "stopped" {
		t.Errorf("after off: %+v", got)
	}
	if got := strings.Join(q.h.tmuxSessions(t), " "); got != "main" {
		t.Errorf("tmux sessions left %q, want the owner's", got)
	}
	if code, _ := q.run(t, q.add(t, "Another", "echo x", false), false); code != 503 {
		t.Errorf("a run after off: %d", code)
	}
	st, err := local.GetStatus(context.Background(), q.c.HookSocket)
	must(t, err)
	if st.Quick != 0 {
		t.Errorf("status after off: %+v", st)
	}
}

func TestTheMenuCountsRunningQuickCommands(t *testing.T) {
	q := newQuickHost(t, nil)
	_, r := q.run(t, q.add(t, "Slow", "sleep 60", false), false)
	st, err := local.GetStatus(context.Background(), q.c.HookSocket)
	must(t, err)
	if st.Quick != 1 {
		t.Errorf("status: %+v", st)
	}
	q.c.Post(t, testkit.Phone, "/api/runs/"+r.ID+"/stop", struct{}{}).Body.Close()
}

func TestAFinishedRunIsPushedAndAStoppedOneIsNot(t *testing.T) {
	f := pushfake.New(t)
	q := newQuickHost(t, f)
	b := subscribed(t, q.c, f)
	ok := q.add(t, "Run tests", "echo fine", false)
	_, r := q.run(t, ok, false)
	got := b.Received(t).Message
	if want := (push.Message{Title: "Run tests · Done", Body: "app", Tag: "run-" + ok.ID, URL: "/?open=run:" + r.ID}); got != want {
		t.Fatalf("pushed %+v, want %+v", got, want)
	}
	bad := q.add(t, "Lint", "exit 2", false)
	_, r2 := q.run(t, bad, false)
	if got := b.Received(t).Message; got.Title != "Lint · Failed · exit 2" || got.URL != "/?open=run:"+r2.ID {
		t.Errorf("pushed %+v", got)
	}
	slow := q.add(t, "Slow", "sleep 60", false)
	_, r3 := q.run(t, slow, false)
	q.c.Post(t, testkit.Phone, "/api/runs/"+r3.ID+"/stop", struct{}{}).Body.Close()
	b.Nothing(t)
}

func TestRunsSurviveARestartOfTheConsole(t *testing.T) {
	q := newQuickHost(t, nil)
	_, r := q.run(t, q.add(t, "Hello", "echo kept", false), false)
	q.wait(t, r.ID, "done")
	// The run is told as done a moment before it is written to its file: a restart reads the file.
	state := filepath.Join(filepath.Dir(q.c.Config), "runs.json")
	waitFor(t, func() bool { b, _ := os.ReadFile(state); return strings.Contains(string(b), `"state": "done"`) })
	q2 := testkit.Start(t, testkit.Options{Home: q.c.Home, Config: q.c.Config, Shell: "/bin/sh", Programs: q.h.programs(), Quick: true})
	got := quickHost{q.h, q2, q.project}.get(t, r.ID)
	if got.State != "done" || got.Name != "Hello" {
		t.Errorf("after restart: %+v", got)
	}
	var l struct{ Commands []quickCmd }
	testkit.JSON(t, q2.Get(t, testkit.Phone, "/api/quick?project="+q.project), &l)
	if len(l.Commands) != 1 || l.Commands[0].Command != "echo kept" {
		t.Errorf("commands after restart: %+v", l.Commands)
	}
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

// tmuxNew starts a tmux session of the owner's own.
func (h realHost) tmuxNew(t *testing.T, name string) error {
	t.Helper()
	return exec.Command(h.tmux, "new-session", "-d", "-s", name, "sleep 600").Run()
}
