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

// cleared and clearEnd are the edits that make the recorded SessionStart and SessionEnd the ones
// /clear sends (claude 2.1.346: reason "clear" on the old id, source "clear" on the new one; neither
// names the other). A plain exit's reason is the recorded "prompt_input_exit".
var (
	cleared  = []string{`"source": "startup"`, `"source": "clear"`}
	clearEnd = []string{"prompt_input_exit", "clear"}
)

type sender = func(id, file, pane, server string, edit ...string)

// The two hooks of a /clear, and a session at work, all in the owner's pane %1.
func ends(send sender, id string)   { send(id, "09-end.json", "%1", ownerSock, clearEnd...) }
func starts(send sender, id string) { send(id, "01-startup.json", "%1", ownerSock, cleared...) }
func works(send sender, id string)  { send(id, "02-prompt.json", "%1", ownerSock) }

// wantNext checks the next of rows A, B and C; a row not heard of has none.
func wantNext(t *testing.T, s *Supervisor, a, b, c string) {
	t.Helper()
	got := map[string]string{}
	for _, x := range s.List() {
		got[x.ID] = x.Next
	}
	if got[idA] != a || got[idB] != b || got[idC] != c {
		t.Errorf("next of A = %q, B = %q, C = %q; want %q, %q, %q", got[idA], got[idB], got[idC], a, b, c)
	}
}

func next(t *testing.T, s *Supervisor, id string) string {
	t.Helper()
	return board(t, s, id).Next
}

// The two hooks run on their own (they are async), so either can arrive first.
func TestAClearLinksTheOldRowToTheNewOneInEitherOrder(t *testing.T) {
	for name, clear := range map[string]func(sender){
		"end first":   func(send sender) { ends(send, idA); starts(send, idB) },
		"start first": func(send sender) { starts(send, idB); ends(send, idA) },
	} {
		t.Run(name, func(t *testing.T) {
			s, _, send := hooks(t, "")
			works(send, idA)
			told := 0
			s.o.OnChange = func() { told++ }
			clear(send)
			wantNext(t, s, idB, "", "")
			if told == 0 || board(t, s, idA).Status != Ended {
				t.Fatalf("told %d times, row %+v", told, board(t, s, idA))
			}
		})
	}
}

// Nothing but the two halves of a /clear, from one pane of one server, makes a link.
func TestOnlyAClearInTheSamePaneLinks(t *testing.T) {
	for _, c := range []struct {
		name         string
		end          []string // edits of A's SessionEnd; nil: it never arrives
		start        []string // edits of B's SessionStart
		pane, server string   // B's
	}{
		{"a new Claude started later", clearEnd, []string{`"source": "startup"`, `"source": "startup"`}, "%1", ownerSock},
		{"a plain exit before a clear", []string{"prompt_input_exit", "prompt_input_exit"}, cleared, "%1", ownerSock},
		{"the old one's end was lost", nil, cleared, "%1", ownerSock},
		{"a clear in another pane", clearEnd, cleared, "%2", ownerSock},
		{"the same pane id on another server", clearEnd, cleared, "%1", "/tmp/other/default"},
		{"a clear outside tmux", clearEnd, cleared, "", ""},
		{"a pane id without its server", clearEnd, cleared, "%1", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _, send := hooks(t, "")
			works(send, idA)
			if c.end != nil {
				send(idA, "09-end.json", "%1", ownerSock, c.end...)
			}
			send(idB, "01-startup.json", c.pane, c.server, c.start...)
			wantNext(t, s, "", "", "")
		})
	}
}

// A Claude whose end was lost (the Console was off) still shows as running; a later /clear in its
// pane is another's.
func TestARowWhoseEndWasLostIsNeverLinked(t *testing.T) {
	s, c, send := hooks(t, "")
	works(send, idA)
	c.t = c.t.Add(90 * time.Minute)
	starts(send, idC)
	ends(send, idB) // unknown: its start was lost too
	wantNext(t, s, "", "", "")
}

// Half of a /clear whose other half never came is not matched later, whichever half it is.
func TestHalfAClearExpires(t *testing.T) {
	for name, halves := range map[string][2]func(sender){
		"an end":  {func(send sender) { ends(send, idA) }, func(send sender) { starts(send, idB) }},
		"a start": {func(send sender) { starts(send, idB) }, func(send sender) { ends(send, idA) }},
	} {
		t.Run(name, func(t *testing.T) {
			s, c, send := hooks(t, "")
			works(send, idA)
			halves[0](send)
			c.t = c.t.Add(clearGap)
			halves[1](send)
			wantNext(t, s, "", "", "")
		})
	}
}

func TestEachHalfOfAClearIsUsedOnce(t *testing.T) {
	t.Run("an end", func(t *testing.T) {
		s, _, send := hooks(t, "")
		works(send, idA)
		ends(send, idA)
		starts(send, idB)
		starts(send, idC)
		wantNext(t, s, idB, "", "")
	})
	t.Run("a start", func(t *testing.T) {
		s, _, send := hooks(t, "")
		works(send, idA)
		works(send, idC)
		ends(send, idA)
		starts(send, idB)
		ends(send, idC)
		wantNext(t, s, idB, "", "")
	})
}

// Two quick /clears, each pair of hooks in either order: every row of the chain names the newest.
func TestTwoQuickClearsNameTheNewestRow(t *testing.T) {
	end := func(id string) func(sender) { return func(send sender) { ends(send, id) } }
	start := func(id string) func(sender) { return func(send sender) { starts(send, id) } }
	for name, order := range map[string][]func(sender){
		"end, start, end, start": {end(idA), start(idB), end(idB), start(idC)},
		"start, end, end, start": {start(idB), end(idA), end(idB), start(idC)},
		"end, start, start, end": {end(idA), start(idB), start(idC), end(idB)},
		"start, end, start, end": {start(idB), end(idA), start(idC), end(idB)},
		// The first clear's hooks arriving after the second's.
		"the second clear first":    {start(idC), start(idB), end(idB), end(idA)},
		"starts before ends":        {start(idC), start(idB), end(idA), end(idB)},
		"natural starts, late ends": {start(idB), start(idC), end(idA), end(idB)},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, send := hooks(t, "")
			works(send, idA)
			for _, f := range order {
				f(send)
			}
			wantNext(t, s, idC, idC, "")
		})
	}
}

// An end from a session not heard of yet makes no row, so a middle row whose hooks all arrive after
// the next clear is left out of the chain; the row an open screen is on still reaches the newest.
func TestAMiddleRowNotHeardOfIsSkipped(t *testing.T) {
	s, _, send := hooks(t, "")
	works(send, idA)
	ends(send, idA)
	ends(send, idB)
	starts(send, idC)
	wantNext(t, s, idC, "", "")
}

// A middle row's late start never turns a link round: links run from the cleared row to the new one.
func TestALateStartNeverLinksBackwards(t *testing.T) {
	s, _, send := hooks(t, "")
	works(send, idA)
	starts(send, idC)
	starts(send, idB)
	wantNext(t, s, "", "", "")
}

// Both halves, and the links made, are kept in the board file, so a restart between them loses none.
func TestAClearOutlivesARestart(t *testing.T) {
	for name, halves := range map[string][2]func(sender){
		"end first":   {func(send sender) { ends(send, idA) }, func(send sender) { starts(send, idB) }},
		"start first": {func(send sender) { starts(send, idB) }, func(send sender) { ends(send, idA) }},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "sessions.json")
			_, c, send := hooks(t, file)
			works(send, idA)
			halves[0](send)
			restarted, rc, rsend := hooks(t, file)
			rc.t = c.t
			halves[1](rsend)
			wantNext(t, restarted, idB, "", "")
			// The next clear, after another restart, carries the chain on.
			again, ac, asend := hooks(t, file)
			ac.t = rc.t.Add(time.Minute)
			starts(asend, idC)
			ends(asend, idB)
			wantNext(t, again, idC, idC, "")
		})
	}
}

// The board keeps whole seconds of when a row was last heard of, so A's end and B's start can tie
// after a restart; the link must not hang on which row the map yields first.
func TestARestartBetweenTiedEventsKeepsTheChain(t *testing.T) {
	for range 20 {
		file := filepath.Join(t.TempDir(), "sessions.json")
		_, c, send := hooks(t, file)
		works(send, idA)
		starts(send, idB)
		c.t = c.t.Add(-time.Second) // the next event shares B's second
		ends(send, idA)
		restarted, rc, rsend := hooks(t, file)
		rc.t = c.t.Add(time.Minute)
		ends(rsend, idB)
		starts(rsend, idC)
		wantNext(t, restarted, idC, idC, "")
		if t.Failed() {
			return
		}
	}
}

// A session resumed outside tmux is in no pane, so nothing cleared in its old one is its business.
func TestARowResumedOutsideTmuxLeavesItsPane(t *testing.T) {
	resume := func(send sender) {
		send(idA, "01-startup.json", "", "", `"source": "startup"`, `"source": "resume"`)
	}
	t.Run("then cleared there", func(t *testing.T) {
		s, _, send := hooks(t, "")
		works(send, idA)
		resume(send)
		send(idA, "09-end.json", "", "", clearEnd...)
		starts(send, idB)
		wantNext(t, s, "", "", "")
		if x := board(t, s, idA); x.Why != "" { // Ended rows show no reason
			t.Fatalf("%+v", x)
		}
		resume(send)
		if x := board(t, s, idA); x.Why != whyNoTmux {
			t.Fatalf("%+v", x)
		}
	})
	t.Run("with a clear end pending", func(t *testing.T) {
		s, _, send := hooks(t, "")
		works(send, idA)
		ends(send, idA)
		resume(send)
		starts(send, idB)
		wantNext(t, s, "", "", "")
	})
}

// Resumed in Claude, a cleared session runs again and follows nothing.
func TestAResumedRowDropsItsNext(t *testing.T) {
	s, _, send := hooks(t, "")
	works(send, idA)
	ends(send, idA)
	starts(send, idB)
	send(idA, "01-startup.json", "%1", ownerSock, `"source": "startup"`, `"source": "resume"`)
	wantNext(t, s, "", "", "")
}

// The hooks are async: an earlier prompt of the cleared session can arrive after the new one's start.
func TestALatePromptDoesNotUndoTheLink(t *testing.T) {
	s, _, send := hooks(t, "")
	works(send, idA)
	starts(send, idB)
	works(send, idA)
	ends(send, idA)
	wantNext(t, s, idB, "", "")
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
