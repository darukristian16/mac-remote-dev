package sessions

// The board is kept in a file (Options.Board), so that it outlives the Console: after a restart the
// sessions are as they were (running Console sessions are adopted again from tmux), and after a Host
// reboot every session the Console knew shows as Ended, with Resume. Nothing resumes on its own.

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// bootTime is when the Host last started (macOS kern.boottime); zero if it cannot be read.
func bootTime() time.Time {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return time.Time{}
	}
	return time.Unix(tv.Sec, int64(tv.Usec)*1000)
}

// boardEntry is a session as the board file keeps it: the API's Session plus where an outside session
// runs, which the API does not show.
type boardEntry struct {
	Session
	Pane   string `json:"pane,omitempty"`
	Server string `json:"server,omitempty"`
	// The halves of a /clear not yet paired (track.clearEnd, track.clearStart).
	ClearEnd   time.Time `json:"clear_end,omitzero"`
	ClearStart time.Time `json:"clear_start,omitzero"`
}

// load reads the board file. A Console session comes back Ended until Sync finds it running in tmux;
// any session last heard of before the Host started is Ended. Called from New.
func (s *Supervisor) load() {
	if s.o.Board == "" {
		return
	}
	b, err := os.ReadFile(s.o.Board)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("sessions: board file: %v", err)
		}
		return
	}
	var l []boardEntry
	if err := json.Unmarshal(b, &l); err != nil {
		log.Printf("sessions: board file %s: %v; starting with an empty board", s.o.Board, err)
		return
	}
	boot := s.o.Boot()
	for _, x := range l {
		if x.ID == "" {
			continue
		}
		t := &track{status: x.Status, mode: x.Mode, detail: x.Detail, changed: x.Changed, lastEvent: x.Changed, openTools: map[string]bool{}}
		if !x.Owned {
			t.pane, t.server, t.next = x.Pane, x.Server, x.Next
			t.clearEnd, t.clearStart = x.ClearEnd, x.ClearStart
		}
		if x.Owned || x.Changed.Before(boot) {
			if t.status != Ended {
				t.status, t.detail = Ended, ""
			}
		}
		owned := x.Owned
		x.Tmux, x.Owned, x.Status, x.Mode, x.Detail, x.Changed = "", false, "", "", "", time.Time{}
		s.others[x.ID] = &other{s: x.Session, t: t, owned: owned}
	}
	s.trimEnded()
}

// entries is the board with where each outside session runs.
func (s *Supervisor) entries() []boardEntry {
	l := s.List()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]boardEntry, len(l))
	for i, x := range l {
		out[i].Session = x
		if o, ok := s.others[x.ID]; ok && !o.owned {
			out[i].Pane, out[i].Server = o.t.pane, o.t.server
			out[i].ClearEnd, out[i].ClearStart = o.t.clearEnd, o.t.clearStart
		}
	}
	return out
}

// save writes the board file atomically. Called without s.mu held, after a change.
func (s *Supervisor) save() {
	if s.o.Board == "" {
		return
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	l := s.entries()
	for i := range l {
		// A restarted Console holds no prompt, and the command waiting is not kept on disk: the
		// session's line names it when the call has no description.
		if l[i].Ask != nil {
			l[i].Detail, l[i].Ask = "Asks to use Bash", nil
		}
	}
	b, err := json.Marshal(l)
	if err == nil {
		tmp := s.o.Board + ".tmp"
		if err = os.MkdirAll(filepath.Dir(s.o.Board), 0o700); err == nil {
			if err = os.WriteFile(tmp, b, 0o600); err == nil {
				err = os.Rename(tmp, s.o.Board)
			}
		}
	}
	if err != nil {
		log.Printf("sessions: saving the board: %v", err)
	}
}
