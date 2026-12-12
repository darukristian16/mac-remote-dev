package sessions

import (
	"testing"
	"time"
)

func TestEventsOfAConsoleSessionCarryItsOwnID(t *testing.T) {
	var got []Event
	s := New(Options{OnEvent: func(e Event) { got = append(got, e) }, Board: ""})
	s.sessions["mine"] = &Session{ID: "mine", Project: "/p/alpha", Started: time.Now()}
	s.panes["mine"] = "%3"
	s.socket = "/s/tmux"
	hook := func(body string) {
		t.Helper()
		if err := s.Hook("%3", "/s/tmux,1,0", []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	hook(`{"session_id":"mine","hook_event_name":"Stop","last_assistant_message":"one"}`)
	// After /clear Claude's id differs from the Console's; the pane says whose it is.
	hook(`{"session_id":"after-clear","hook_event_name":"SessionStart","source":"clear"}`)
	hook(`{"session_id":"after-clear","hook_event_name":"UserPromptSubmit","prompt":"go"}`)
	hook(`{"session_id":"after-clear","hook_event_name":"Stop","last_assistant_message":"two"}`)
	want := []Event{{ID: "mine", Project: "/p/alpha", Detail: "one", Status: Done},
		{ID: "mine", Project: "/p/alpha", Detail: "two", Status: Done}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("events %+v, want %+v", got, want)
	}
}
