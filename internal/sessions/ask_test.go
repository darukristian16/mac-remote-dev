package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// bashInput is a Bash tool_input holding only a command.
func bashInput(command string) string {
	b, _ := json.Marshal(map[string]string{"command": command})
	return string(b)
}

func TestShowable(t *testing.T) {
	for _, c := range []struct {
		name  string
		tool  string
		input string
		shown bool
	}{
		{"all the allowed keys", "Bash", `{"command":"ls","description":"x","timeout":5,"run_in_background":true}`, true},
		{"newline and tab", "Bash", bashInput("a\n\tb"), true},
		{"600 multibyte characters", "Bash", bashInput(strings.Repeat("é", 600)), true},
		{"601 characters", "Bash", bashInput(strings.Repeat("a", 601)), false},
		{"12 lines", "Bash", bashInput("a" + strings.Repeat("\na", 11)), true},
		{"13 lines", "Bash", bashInput("a" + strings.Repeat("\na", 12)), false},
		{"another key", "Bash", `{"command":"ls","dangerouslyDisableSandbox":true}`, false},
		{"a key that differs in case", "Bash", `{"command":"ls","Command":"rm -rf x"}`, false},
		{"empty command", "Bash", `{"command":""}`, false},
		{"blank command", "Bash", `{"command":"  "}`, false},
		{"no command", "Bash", `{"description":"x"}`, false},
		{"command not a string", "Bash", `{"command":5}`, false},
		{"command null", "Bash", `{"command":null}`, false},
		{"not an object", "Bash", `["ls"]`, false},
		{"null input", "Bash", `null`, false},
		{"no input", "Bash", ``, false},
		{"carriage return", "Bash", bashInput("a\rb"), false},
		{"escape", "Bash", bashInput("a\u001bb"), false},
		{"right-to-left override", "Bash", bashInput("a‮b"), false},
		{"zero-width space", "Bash", bashInput("a​b"), false},
		{"line separator", "Bash", bashInput("a b"), false},
		{"no-break space", "Bash", bashInput("a b"), false},
		{"Hangul filler", "Bash", bashInput("aㅤb"), false},
		{"variation selector", "Bash", bashInput("a️b"), false},
		{"braille blank", "Bash", bashInput("a\u2800b"), false},
		{"replacement character", "Bash", bashInput("a\ufffdb"), false},
		{"lone surrogate", "Bash", `{"command":"a\ud800b"}`, false},
		{"one combining mark", "Bash", bashInput("cafe\u0301"), true},
		{"two combining marks", "Bash", bashInput("e\u0323\u0302"), true},
		{"combining mark at the start", "Bash", bashInput("\u0301ls"), false},
		{"combining mark after a space", "Bash", bashInput("ls \u0301"), false},
		{"combining mark after a newline", "Bash", bashInput("ls\n\u0301"), false},
		{"enclosing mark after a space", "Bash", bashInput("ls \u20dd"), false},
		{"three combining marks", "Bash", bashInput("e\u0301\u0301\u0301"), false},
		{"another tool", "Edit", `{"file_path":"a"}`, false},
		{"another tool with a command", "Edit", `{"command":"ls"}`, false},
	} {
		got, ok := showable(c.tool, json.RawMessage(c.input))
		if ok != c.shown {
			t.Errorf("%s: shown = %v, want %v", c.name, ok, c.shown)
			continue
		}
		var in struct{ Command string }
		_ = json.Unmarshal([]byte(c.input), &in)
		if ok && got != in.Command || !ok && got != "" {
			t.Errorf("%s: command = %q", c.name, got)
		}
	}
}

const askHome = "/Users/owner"

func newAskSupervisor(t *testing.T, o Options) (*Supervisor, *clock) {
	c := &clock{t: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	o.Now = c.now
	if o.Home == "" {
		o.Home = askHome
	}
	s := New(o)
	s.socket = ourSocket
	return s, c
}

// event is a hook event of the session fixtureID, run in ~/dev/shop; fields replace or add to it.
func event(name string, fields map[string]any) []byte {
	m := map[string]any{"session_id": fixtureID, "cwd": askHome + "/dev/shop", "hook_event_name": name}
	for k, v := range fields {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return b
}

// bash is an event about a Bash call; id is its tool call id, which a PermissionRequest has none of.
func bash(name, command, id string) []byte {
	f := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command, "description": "Do a thing"}}
	if id != "" {
		f["tool_use_id"] = id
	}
	return event(name, f)
}

func send(t *testing.T, s *Supervisor, raw []byte) {
	t.Helper()
	if err := s.Hook("", "", raw); err != nil {
		t.Fatal(err)
	}
}

// hold runs Hold in a goroutine and returns once n prompts are waiting.
func hold(t *testing.T, s *Supervisor, raw []byte, n int) <-chan Decision {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan Decision, 1)
	done := make(chan struct{})
	// Wait for Hold to return: it saves the board on its way out.
	t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		d, err := s.Hold(ctx, "", "", raw)
		if err != nil {
			t.Error(err)
		}
		ch <- d
	}()
	deadline := time.Now().Add(2 * time.Second)
	for waitingCount(s) != n {
		if time.Now().After(deadline) {
			t.Fatalf("%d prompts waiting, want %d", waitingCount(s), n)
		}
		time.Sleep(time.Millisecond)
	}
	return ch
}

func waitingCount(s *Supervisor) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, t := range s.tracks {
		n += len(t.asks)
	}
	for _, o := range s.others {
		n += len(o.t.asks)
	}
	return n
}

// held holds one prompt and returns what the board shows of it.
func held(t *testing.T, s *Supervisor, raw []byte) (Ask, <-chan Decision) {
	t.Helper()
	ch := hold(t, s, raw, 1)
	x := board(t, s, fixtureID)
	if x.Ask == nil {
		t.Fatalf("no prompt on the board: %+v", x)
	}
	return *x.Ask, ch
}

func released(t *testing.T, ch <-chan Decision, want Decision) {
	t.Helper()
	select {
	case d := <-ch:
		if d != want {
			t.Fatalf("decision = %q, want %q", d, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the prompt is still held")
	}
}

func stillHeld(t *testing.T, s *Supervisor, ch <-chan Decision, a Ask) {
	t.Helper()
	select {
	case d := <-ch:
		t.Fatalf("released with %q", d)
	case <-time.After(10 * time.Millisecond):
	}
	if x := board(t, s, fixtureID); x.Status != NeedsYou || x.Ask == nil || x.Ask.ID != a.ID {
		t.Fatalf("got %+v", x)
	}
}

func dropped(t *testing.T, s *Supervisor, ch <-chan Decision, a Ask) {
	t.Helper()
	released(t, ch, "")
	if err := s.Answer(fixtureID, a.ID, Allow); !errors.Is(err, ErrGone) {
		t.Fatalf("Answer after the drop: %v", err)
	}
	if x := board(t, s, fixtureID); x.Ask != nil {
		t.Fatalf("the buttons are still there: %+v", x.Ask)
	}
}

func TestHoldShowsTheCommandAndFolder(t *testing.T) {
	changes := make(chan struct{}, 10)
	s, _ := newAskSupervisor(t, Options{OnChange: func() { changes <- struct{}{} }})
	a, _ := held(t, s, bash("PermissionRequest", "touch x", ""))
	if a.Command != "touch x" || a.Folder != "~/dev/shop" || a.ID == "" {
		t.Fatalf("got %+v", a)
	}
	if x := board(t, s, fixtureID); x.Status != NeedsYou || x.Detail != "Asks to use Bash: Do a thing" {
		t.Fatalf("got %+v", x)
	}
	select {
	case <-changes:
	case <-time.After(time.Second):
		t.Fatal("the page was not told")
	}
}

func TestFolderWritesHomeAsTilde(t *testing.T) {
	for cwd, want := range map[string]string{
		askHome:                   "~",
		askHome + "/dev":          "~/dev",
		askHome + "2/dev":         askHome + "2/dev",
		"/opt/shop":               "/opt/shop",
		"/opt" + askHome + "/dev": "/opt" + askHome + "/dev",
	} {
		s, _ := newAskSupervisor(t, Options{})
		a, _ := held(t, s, event("PermissionRequest", map[string]any{"cwd": cwd, "tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}}))
		if a.Folder != want {
			t.Errorf("%s: folder %q, want %q", cwd, a.Folder, want)
		}
	}
}

func TestAnswerReleasesThatPrompt(t *testing.T) {
	for d, detail := range map[Decision]string{Allow: "Sent Allow from the Console", Deny: "Sent Deny from the Console"} {
		s, _ := newAskSupervisor(t, Options{})
		a, ch := held(t, s, bash("PermissionRequest", "touch x", ""))
		for _, wrong := range [][2]string{{fixtureID, "nope"}, {"nope", a.ID}, {fixtureID, ""}} {
			if err := s.Answer(wrong[0], wrong[1], d); !errors.Is(err, ErrGone) {
				t.Fatalf("Answer%v: %v", wrong, err)
			}
		}
		for _, junk := range []Decision{"", "yes", "Allow"} {
			if err := s.Answer(fixtureID, a.ID, junk); err == nil {
				t.Fatalf("accepted the decision %q", junk)
			}
		}
		stillHeld(t, s, ch, a)
		if err := s.Answer(fixtureID, a.ID, d); err != nil {
			t.Fatal(err)
		}
		released(t, ch, d)
		if x := board(t, s, fixtureID); x.Status != Working || x.Detail != detail || x.Ask != nil {
			t.Fatalf("got %+v", x)
		}
		if err := s.Answer(fixtureID, a.ID, d); !errors.Is(err, ErrGone) {
			t.Fatalf("a second answer: %v", err)
		}
	}
}

// A prompt may wait for minutes: once answered, the silence before the answer does not count.
func TestAnAnsweredSessionIsNotIdle(t *testing.T) {
	s, c := newAskSupervisor(t, Options{})
	a, ch := held(t, s, bash("PermissionRequest", "touch x", ""))
	c.add(5 * time.Minute)
	if err := s.Answer(fixtureID, a.ID, Allow); err != nil {
		t.Fatal(err)
	}
	released(t, ch, Allow)
	s.check(context.Background(), false)
	if x := board(t, s, fixtureID); x.Status != Working {
		t.Fatalf("got %+v", x)
	}
}

func TestEventsThatDropAPrompt(t *testing.T) {
	for _, name := range []string{"Stop", "StopFailure", "UserPromptSubmit", "SessionStart", "SessionEnd", "PostToolUse", "PostToolUseFailure"} {
		t.Run(name, func(t *testing.T) {
			s, _ := newAskSupervisor(t, Options{})
			send(t, s, bash("PreToolUse", "touch x", "t1"))
			a, ch := held(t, s, bash("PermissionRequest", "touch x", ""))
			send(t, s, bash(name, "touch x", "t1"))
			dropped(t, s, ch, a)
		})
	}
}

// /clear in a Console session sends SessionEnd, which does not end it but does end its prompt.
func TestSessionEndOfAConsoleSessionDropsThePrompt(t *testing.T) {
	s, _ := newAskSupervisor(t, Options{})
	s.sessions[fixtureID] = &Session{ID: fixtureID}
	a, ch := held(t, s, bash("PermissionRequest", "touch x", ""))
	send(t, s, event("SessionEnd", nil))
	dropped(t, s, ch, a)
}

func TestEventsThatDoNotDropAPrompt(t *testing.T) {
	s, _ := newAskSupervisor(t, Options{})
	send(t, s, bash("PreToolUse", "touch x", "t1"))
	a, ch := held(t, s, bash("PermissionRequest", "touch x", ""))
	for _, raw := range [][]byte{
		event("Notification", map[string]any{"notification_type": "permission_prompt", "message": "Claude needs your permission"}),
		bash("PreToolUse", "ls", "t2"),
		bash("PostToolUse", "ls", "t2"),
		bash("PostToolUseFailure", "ls", "t3"),
		bash("PostToolUse", "touch x", ""),
		event("SubagentStart", nil),
		bash("PermissionRequest", "other", ""),
	} {
		send(t, s, raw)
		stillHeld(t, s, ch, a)
		if x := board(t, s, fixtureID); x.Detail != "Asks to use Bash: Do a thing" {
			t.Fatalf("after %s: %+v", raw, x)
		}
	}
}

// PreToolUse is sent without waiting, so it can arrive after the PermissionRequest.
func TestPreToolUseAfterThePrompt(t *testing.T) {
	s, _ := newAskSupervisor(t, Options{})
	a, ch := held(t, s, bash("PermissionRequest", "touch x", ""))
	send(t, s, bash("PreToolUse", "touch x", "t1"))
	stillHeld(t, s, ch, a)
	send(t, s, bash("PostToolUse", "touch x", "t1"))
	dropped(t, s, ch, a)
}

// A call the owner refused gets no PostToolUse; the next prompt for the same command must not take
// its tool call id.
func TestARefusedCallsIDIsNotTakenAgain(t *testing.T) {
	s, _ := newAskSupervisor(t, Options{})
	send(t, s, bash("PreToolUse", "touch x", "t1"))
	a, ch := held(t, s, bash("PermissionRequest", "touch x", ""))
	if err := s.Answer(fixtureID, a.ID, Deny); err != nil {
		t.Fatal(err)
	}
	released(t, ch, Deny)
	a, ch = held(t, s, bash("PermissionRequest", "touch x", ""))
	send(t, s, bash("PreToolUse", "touch x", "t2"))
	send(t, s, bash("PostToolUse", "touch x", "t2"))
	dropped(t, s, ch, a)
}

// Each prompt takes a tool call id of its own: the newest open one with its command.
func TestPromptsTakeTheirOwnToolCall(t *testing.T) {
	s, _ := newAskSupervisor(t, Options{})
	send(t, s, bash("PreToolUse", "make", "t1"))
	send(t, s, bash("PreToolUse", "make", "t2"))
	send(t, s, bash("PreToolUse", "ls", "t3"))
	first := hold(t, s, bash("PermissionRequest", "make", ""), 1)
	second := hold(t, s, bash("PermissionRequest", "make", ""), 2)
	send(t, s, bash("PostToolUse", "make", "t2"))
	released(t, first, "")
	if waitingCount(s) != 1 {
		t.Fatalf("%d waiting", waitingCount(s))
	}
	send(t, s, bash("PostToolUse", "make", "t1"))
	released(t, second, "")
}

func TestTwoPromptsShowTheOldestFirst(t *testing.T) {
	s, _ := newAskSupervisor(t, Options{})
	a, first := held(t, s, bash("PermissionRequest", "one", ""))
	second := hold(t, s, event("PermissionRequest", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "two", "description": "The second"}}), 2)
	stillHeld(t, s, first, a)
	if x := board(t, s, fixtureID); x.Ask.Command != "one" || x.Detail != "Asks to use Bash: Do a thing" {
		t.Fatalf("got %+v", x)
	}
	if err := s.Answer(fixtureID, a.ID, Allow); err != nil {
		t.Fatal(err)
	}
	released(t, first, Allow)
	x := board(t, s, fixtureID)
	if x.Status != NeedsYou || x.Ask == nil || x.Ask.Command != "two" || x.Ask.ID == a.ID || x.Detail != "Asks to use Bash: The second" {
		t.Fatalf("got %+v %+v", x, x.Ask)
	}
	select {
	case d := <-second:
		t.Fatalf("the second prompt got %q", d)
	default:
	}
	if err := s.Answer(fixtureID, x.Ask.ID, Deny); err != nil {
		t.Fatal(err)
	}
	released(t, second, Deny)
}

func TestHoldGivesUp(t *testing.T) {
	check := func(t *testing.T, s *Supervisor, d Decision, err error) {
		t.Helper()
		if d != "" || err != nil {
			t.Fatalf("got %q, %v", d, err)
		}
		if x := board(t, s, fixtureID); x.Ask != nil || x.Status != NeedsYou {
			t.Fatalf("got %+v", x)
		}
	}
	t.Run("time", func(t *testing.T) {
		s, _ := newAskSupervisor(t, Options{AskWait: 50 * time.Millisecond})
		d, err := s.Hold(context.Background(), "", "", bash("PermissionRequest", "ls", ""))
		check(t, s, d, err)
	})
	t.Run("the hook went away", func(t *testing.T) {
		s, _ := newAskSupervisor(t, Options{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		d, err := s.Hold(ctx, "", "", bash("PermissionRequest", "ls", ""))
		check(t, s, d, err)
	})
}

// The row then shows another prompt, so it has changed.
func TestGivingUpOnOnePromptOfTwoChangesTheRow(t *testing.T) {
	s, c := newAskSupervisor(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan Decision, 1)
	go func() {
		d, _ := s.Hold(ctx, "", "", bash("PermissionRequest", "one", ""))
		first <- d
	}()
	for deadline := time.Now().Add(2 * time.Second); waitingCount(s) != 1; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not held")
		}
	}
	hold(t, s, event("PermissionRequest", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "two", "description": "The second"}}), 2)
	c.add(time.Minute)
	cancel()
	released(t, first, "")
	x := board(t, s, fixtureID)
	if x.Detail != "Asks to use Bash: The second" || !x.Changed.Equal(c.now()) {
		t.Fatalf("got %q changed %v, want changed %v", x.Detail, x.Changed, c.now())
	}
}

func TestTheDefaultWaitIsShorterThanTheHooks(t *testing.T) {
	if got := New(Options{}).o.AskWait; got != 590*time.Second {
		t.Fatalf("AskWait = %v", got)
	}
}

func TestInterruptInTheTranscriptDropsThePrompt(t *testing.T) {
	s, c := newAskSupervisor(t, Options{})
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	a, ch := held(t, s, event("PermissionRequest", map[string]any{"transcript_path": tr, "tool_name": "Bash", "tool_input": map[string]any{"command": "find /"}}))
	writeTranscript(t, tr, lineToolUse, lineRejected, lineInterrupt)
	c.add(10 * time.Second)
	future := c.now().Add(time.Second)
	_ = os.Chtimes(tr, future, future)
	s.check(context.Background(), false)
	dropped(t, s, ch, a)
	if x := board(t, s, fixtureID); x.Status != Done {
		t.Fatalf("got %+v", x)
	}
}

func TestAGonePaneDropsThePrompt(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\necho \"can't find pane: %7\" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, _ := newAskSupervisor(t, Options{Programs: hostprog.InDir(bin)})
	a, ch := held(t, s, bash("PermissionRequest", "ls", ""))
	s.mu.Lock()
	s.others[fixtureID].t.pane, s.others[fixtureID].t.server = "%7", ourSocket
	s.mu.Unlock()
	s.check(context.Background(), true)
	dropped(t, s, ch, a)
	if x := board(t, s, fixtureID); x.Status != Ended {
		t.Fatalf("got %+v", x)
	}
}

func TestASessionThatEndsDropsThePrompt(t *testing.T) {
	for name, end := range map[string]func(*Supervisor){
		"ended":         func(s *Supervisor) { s.drop(fixtureID, false) },
		"never started": func(s *Supervisor) { s.drop(fixtureID, true) },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newAskSupervisor(t, Options{})
			s.sessions[fixtureID] = &Session{ID: fixtureID}
			a, ch := held(t, s, bash("PermissionRequest", "ls", ""))
			end(s)
			released(t, ch, "")
			if err := s.Answer(fixtureID, a.ID, Allow); !errors.Is(err, ErrGone) {
				t.Fatalf("Answer: %v", err)
			}
		})
	}
}

// A session first heard of through its hooks, then found in tmux, gets a new row: a prompt on the
// old one could no longer be answered.
func TestAdoptingASessionDropsItsPrompt(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf 'cs-5b0c2a8e\\t" + fixtureID + "\\t/p\\t\\t0\\t0\\t%%7\\t" + ourSocket + "\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	s, _ := newAskSupervisor(t, Options{Programs: hostprog.InDir(bin)})
	a, ch := held(t, s, bash("PermissionRequest", "ls", ""))
	s.Sync(context.Background())
	if x := board(t, s, fixtureID); !x.Owned {
		t.Fatalf("not adopted: %+v", x)
	}
	dropped(t, s, ch, a)
}

func TestHoldDoesNotWaitForASubagentOrAnUnshowableCommand(t *testing.T) {
	ls := map[string]any{"command": "ls"}
	for name, raw := range map[string][]byte{
		"subagent":                    event("PermissionRequest", map[string]any{"agent_id": "a1", "tool_name": "Bash", "tool_input": ls}),
		"unshowable command":          event("PermissionRequest", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "a\rb"}}),
		"another tool":                event("PermissionRequest", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "a"}}),
		"stacked marks in the folder": event("PermissionRequest", map[string]any{"cwd": askHome + "/a/\u0301b", "tool_name": "Bash", "tool_input": ls}),
		"unprintable folder":          event("PermissionRequest", map[string]any{"cwd": askHome + "/a\u202eb", "tool_name": "Bash", "tool_input": ls}),
		"folder with a line":          event("PermissionRequest", map[string]any{"cwd": askHome + "/a\nb", "tool_name": "Bash", "tool_input": ls}),
		"no folder":                   event("PermissionRequest", map[string]any{"cwd": "", "tool_name": "Bash", "tool_input": ls}),
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newAskSupervisor(t, Options{})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			d, err := s.Hold(ctx, "", "", raw)
			if d != "" || err != nil || ctx.Err() != nil {
				t.Fatalf("got %q, %v, %v", d, err, ctx.Err())
			}
			if x := board(t, s, fixtureID); x.Status != NeedsYou || x.Ask != nil {
				t.Fatalf("got %+v", x)
			}
		})
	}
}

func TestHoldDoesNotWaitForOtherEvents(t *testing.T) {
	s, _ := newAskSupervisor(t, Options{})
	d, err := s.Hold(context.Background(), "", "", bash("PreToolUse", "ls", "t1"))
	if d != "" || err != nil || board(t, s, fixtureID).Status != Working {
		t.Fatalf("got %q, %v", d, err)
	}
	// An ended Console session has no track to hold a prompt on.
	s.mu.Lock()
	s.endOwned(Session{ID: fixtureID})
	s.mu.Unlock()
	d, err = s.Hold(context.Background(), "", "", bash("PermissionRequest", "ls", ""))
	if d != "" || err != nil || waitingCount(s) != 0 {
		t.Fatalf("got %q, %v", d, err)
	}
	if _, err := s.Hold(context.Background(), "", "", []byte("nope")); err == nil {
		t.Fatal("accepted junk")
	}
}

func TestPromptsAreNotSaved(t *testing.T) {
	for name, input := range map[string]map[string]any{
		"with a description": {"command": "touch very-secret", "description": "Do a thing"},
		// The session's line then names the command itself.
		"without one": {"command": "touch very-secret"},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "sessions.json")
			saved := make(chan struct{}, 10)
			// OnChange runs after the board file is written.
			s, _ := newAskSupervisor(t, Options{Board: file, OnChange: func() { saved <- struct{}{} }})
			held(t, s, event("PermissionRequest", map[string]any{"tool_name": "Bash", "tool_input": input}))
			select {
			case <-saved:
			case <-time.After(time.Second):
				t.Fatal("not saved")
			}
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), fixtureID) || strings.Contains(string(b), "very-secret") || strings.Contains(string(b), `"ask"`) {
				t.Fatalf("board file: %s", b)
			}
			if !strings.Contains(string(b), `"detail":"Asks to use Bash`) {
				t.Fatalf("board file: %s", b)
			}
			// Only the file is changed, not the board.
			if x := board(t, s, fixtureID); x.Ask == nil || x.Detail == "Asks to use Bash" {
				t.Fatalf("saving changed the board: %+v", x)
			}
		})
	}
}
