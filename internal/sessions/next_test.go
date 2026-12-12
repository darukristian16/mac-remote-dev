package sessions

// /clear in a session the Console did not start ends one row and starts another in the same pane. The
// old row names the new one, so an open Terminal screen can follow. No tmux is needed: the link is
// made from what the hooks say.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	idA = fixtureID
	idB = "66666666-6666-4666-8666-666666666666"
	idC = "77777777-7777-4777-8777-777777777777"
)

// hooks is a Supervisor, its clock, and a send of one recorded event of session id from a pane, as
// `console hook` would. Each event is a second after the one before.
func hooks(t *testing.T, board string) (*Supervisor, *clock, func(id, file, pane, server string, edit ...string)) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	s := New(Options{Now: c.now, Board: board, Boot: func() time.Time { return time.Time{} }})
	return s, c, func(id, file, pane, server string, edit ...string) {
		t.Helper()
		c.t = c.t.Add(time.Second)
		ev := strings.ReplaceAll(string(fixture(t, file, "/Users/owner")), fixtureID, id)
		if len(edit) > 0 {
			ev = strings.NewReplacer(edit...).Replace(ev)
		}
		tmux := ""
		if server != "" {
			tmux = server + ",1,0"
		}
		if err := s.Hook(pane, tmux, []byte(ev)); err != nil {
			t.Fatal(err)
		}
	}
}

const ownerSock = "/tmp/owner/default"

// cleared are the edits that make the recorded SessionStart the one /clear sends.
var cleared = []string{`"source": "startup"`, `"source": "clear"`}

func next(t *testing.T, s *Supervisor, id string) string {
	t.Helper()
	return board(t, s, id).Next
}

func TestAClearLinksTheOldRowToTheNewOne(t *testing.T) {
	s, _, send := hooks(t, "")
	send(idA, "02-prompt.json", "%1", ownerSock)
	send(idA, "09-end.json", "%1", ownerSock, "prompt_input_exit", "clear")
	told := 0
	s.o.OnChange = func() { told++ }
	send(idB, "01-startup.json", "%1", ownerSock, cleared...)
	if got := next(t, s, idA); got != idB {
		t.Fatalf("next = %q, want %q", got, idB)
	}
	if told == 0 {
		t.Fatal("the board was not told")
	}
}

// The two hooks run on their own (they are async), so the new session's can arrive first.
func TestAClearLinksWhenTheStartArrivesBeforeTheEnd(t *testing.T) {
	s, _, send := hooks(t, "")
	send(idA, "02-prompt.json", "%1", ownerSock)
	send(idB, "01-startup.json", "%1", ownerSock, cleared...)
	send(idA, "09-end.json", "%1", ownerSock, "prompt_input_exit", "clear")
	if x := board(t, s, idA); x.Next != idB || x.Status != Ended {
		t.Fatalf("%+v", x)
	}
}

func TestOnlyAClearInTheSamePaneLinks(t *testing.T) {
	for _, c := range []struct {
		name, pane, server string
		edit               []string
	}{
		{"a new Claude started later", "%1", ownerSock, nil},
		{"a clear in another pane", "%2", ownerSock, cleared},
		{"the same pane id on another server", "%1", "/tmp/other/default", cleared},
		{"a clear outside tmux", "", "", cleared},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _, send := hooks(t, "")
			send(idA, "02-prompt.json", "%1", ownerSock)
			send(idA, "09-end.json", "%1", ownerSock)
			send(idB, "01-startup.json", c.pane, c.server, c.edit...)
			if got := next(t, s, idA); got != "" {
				t.Fatalf("next = %q", got)
			}
		})
	}
}

// A Claude that left long ago is not what a later /clear in its pane cleared.
func TestAClearDoesNotLinkARowThatEndedLongBefore(t *testing.T) {
	s, c, send := hooks(t, "")
	send(idA, "02-prompt.json", "%1", ownerSock)
	send(idA, "09-end.json", "%1", ownerSock)
	c.t = c.t.Add(time.Minute)
	send(idB, "01-startup.json", "%1", ownerSock, cleared...)
	if got := next(t, s, idA); got != "" {
		t.Fatalf("next = %q", got)
	}
}

func TestAClearLinksTheLastSessionOfThePaneOnly(t *testing.T) {
	s, _, send := hooks(t, "")
	send(idA, "02-prompt.json", "%1", ownerSock) // left without a SessionEnd
	send(idB, "02-prompt.json", "%1", ownerSock) // another Claude, later, in the same pane
	send(idC, "01-startup.json", "%1", ownerSock, cleared...)
	if a, b := next(t, s, idA), next(t, s, idB); a != "" || b != idC {
		t.Fatalf("next of A = %q, of B = %q", a, b)
	}
}

// Every row of a chain names the newest, so one step follows it, and it outlives a restart.
func TestAChainOfClearsNamesTheNewestRow(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sessions.json")
	s, _, send := hooks(t, file)
	send(idA, "02-prompt.json", "%1", ownerSock)
	send(idA, "09-end.json", "%1", ownerSock)
	send(idB, "01-startup.json", "%1", ownerSock, cleared...)
	send(idB, "09-end.json", "%1", ownerSock)
	send(idC, "01-startup.json", "%1", ownerSock, cleared...)
	restarted, _, _ := hooks(t, file)
	for _, x := range []*Supervisor{s, restarted} {
		if a, b, c := next(t, x, idA), next(t, x, idB), next(t, x, idC); a != idC || b != idC || c != "" {
			t.Fatalf("next of A = %q, B = %q, C = %q", a, b, c)
		}
	}
	// Resumed in Claude, it runs again and follows nothing.
	send(idA, "01-startup.json", "%1", ownerSock, `"source": "startup"`, `"source": "resume"`)
	if got := next(t, s, idA); got != "" {
		t.Fatalf("next of a resumed A = %q", got)
	}
}

// A row whose pane moved says nothing about opening until the new pane is checked: the page is told.
func TestAMovedPaneTellsTheBoard(t *testing.T) {
	s, _, send := hooks(t, "")
	send(idA, "02-prompt.json", "%1", ownerSock)
	s.mu.Lock()
	s.others[idA].t.opening("")
	s.mu.Unlock()
	if !board(t, s, idA).Openable {
		t.Fatal("not openable to begin with")
	}
	told := 0
	s.o.OnChange = func() { told++ }
	send(idA, "02-prompt.json", "%2", ownerSock) // the same prompt: only the pane differs
	if told != 1 || board(t, s, idA).Openable {
		t.Fatalf("told %d times, row %+v", told, board(t, s, idA))
	}
}

// A pane id without its server is no pane: rows of sessions outside tmux are never "the same pane".
func TestAClearWithoutAServerLinksNothing(t *testing.T) {
	s, _, send := hooks(t, "")
	send(idA, "02-prompt.json", "", "")
	send(idB, "01-startup.json", "%1", "", cleared...)
	if got := next(t, s, idA); got != "" {
		t.Fatalf("next = %q", got)
	}
}

// The hooks are async: an earlier prompt of the cleared session can arrive after the new one's start.
func TestALatePromptDoesNotUndoTheLink(t *testing.T) {
	s, _, send := hooks(t, "")
	send(idA, "02-prompt.json", "%1", ownerSock)
	send(idB, "01-startup.json", "%1", ownerSock, cleared...)
	send(idA, "02-prompt.json", "%1", ownerSock)
	send(idA, "09-end.json", "%1", ownerSock)
	if got := next(t, s, idA); got != idB {
		t.Fatalf("next = %q, want %q", got, idB)
	}
}
