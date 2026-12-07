package sessions

// Session status from Claude Code hooks (SPEC: Session status). Every Claude session on the Host
// reports its events through `console hook`; the Supervisor keeps, per session, where it stands, its
// permission mode and one line of what it is doing or last said. Sessions the Console started are
// matched by their id or, after `/clear` gives Claude a new id, by their tmux pane. Other sessions
// (Ghostty, Termius) are listed from their events alone. All of it is kept in memory: a restarted
// Console learns other sessions again from their next event.
//
// Two gaps in the hooks are covered by reading the transcript, never the screen: an interrupt (Esc)
// fires no event but writes "[Request interrupted by user…]" as the transcript's last entry, and a
// killed `claude` fires no SessionEnd, so an untouched transcript ends it after a while.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
)

// Status is where a Claude session stands (GLOSSARY: Session status).
type Status string

const (
	Working  Status = "working"
	NeedsYou Status = "needs_you"
	Done     Status = "done"
	Failed   Status = "failed"
	Ended    Status = "ended"
)

// detailMax bounds the line of text kept per session, in characters.
const detailMax = 200

// maxEnded bounds how many ended sessions are kept for the board.
const maxEnded = 50

// track is what the hooks said about one session.
type track struct {
	status     Status
	mode       string
	detail     string
	changed    time.Time // when status or detail last changed
	lastEvent  time.Time
	pane       string // $TMUX_PANE of its last event; empty outside tmux
	transcript string
	openTools  map[string]bool // PreToolUse without its PostToolUse yet
	seenMod    time.Time       // the transcript's mtime when it was last read
	hookID     string          // Claude's current session id (differs from a Console id after /clear)
}

// other is a session the Console did not start, known from its hooks.
type other struct {
	s     Session
	t     *track
	owned bool // a Console session that ended
}

// HookEvent is the part of a Claude Code hook's input the board uses (field names as claude 2.1.337
// sends them).
type HookEvent struct {
	SessionID            string          `json:"session_id"`
	TranscriptPath       string          `json:"transcript_path"`
	Cwd                  string          `json:"cwd"`
	PermissionMode       string          `json:"permission_mode"`
	Event                string          `json:"hook_event_name"`
	Source               string          `json:"source"`
	Reason               string          `json:"reason"`
	Prompt               string          `json:"prompt"`
	ToolName             string          `json:"tool_name"`
	ToolInput            json.RawMessage `json:"tool_input"`
	ToolUseID            string          `json:"tool_use_id"`
	Message              string          `json:"message"`
	NotificationType     string          `json:"notification_type"`
	LastAssistantMessage string          `json:"last_assistant_message"`
	Error                string          `json:"error"`
}

var hookID = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`)
var paneID = regexp.MustCompile(`^%[0-9]{1,9}$`)

// Hook applies one hook event. pane is the hook's $TMUX_PANE and tmux its $TMUX (both "" outside tmux).
// Pane ids repeat across tmux servers, so a pane counts only on the tmux server the Console uses.
func (s *Supervisor) Hook(pane, tmux string, raw []byte) error {
	var ev HookEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return errors.New("not a hook event: " + err.Error())
	}
	if !hookID.MatchString(ev.SessionID) {
		return errors.New("the hook event has no valid session_id")
	}
	if ev.Event == "" {
		return errors.New("the hook event has no hook_event_name")
	}
	if !paneID.MatchString(pane) {
		pane = ""
	}
	server, _, _ := strings.Cut(tmux, ",")
	now := s.o.Now()
	s.mu.Lock()
	if server == "" || s.socket == "" || filepath.Clean(server) != filepath.Clean(s.socket) {
		pane = ""
	}
	t, owned := s.trackFor(ev, pane, now)
	if t == nil {
		s.mu.Unlock()
		return nil
	}
	before := *t
	apply(t, ev, owned, now)
	t.lastEvent = now
	if pane != "" {
		t.pane = pane
	}
	if ev.TranscriptPath != "" {
		t.transcript = ev.TranscriptPath
	}
	t.hookID = ev.SessionID
	if t.status != before.status || t.detail != before.detail {
		t.changed = now
	}
	changed := t.status != before.status || t.detail != before.detail || t.mode != before.mode
	s.mu.Unlock()
	if changed {
		s.notify()
	}
	return nil
}

// trackFor finds or makes the track an event belongs to. Called with s.mu held.
func (s *Supervisor) trackFor(ev HookEvent, pane string, now time.Time) (*track, bool) {
	if _, ok := s.sessions[ev.SessionID]; ok || s.starting[ev.SessionID] {
		return s.ownedTrack(ev.SessionID), true
	}
	if pane != "" {
		for id, p := range s.panes {
			if p == pane {
				if _, ok := s.sessions[id]; ok {
					return s.ownedTrack(id), true
				}
			}
		}
	}
	if o, ok := s.others[ev.SessionID]; ok {
		if o.owned {
			return nil, false // a Console session that ended: Resume (issue 22) starts it again
		}
		return o.t, false
	}
	if ev.Event == "SessionEnd" {
		return nil, false // nothing to end
	}
	project := ev.Cwd
	if s.o.ProjectOf != nil && ev.Cwd != "" {
		project = s.o.ProjectOf(ev.Cwd)
	}
	o := &other{s: Session{ID: ev.SessionID, Project: project, Started: now.UTC().Truncate(time.Second)}, t: &track{status: Done, changed: now}}
	s.others[ev.SessionID] = o
	return o.t, false
}

func (s *Supervisor) ownedTrack(id string) *track {
	t, ok := s.tracks[id]
	if !ok {
		t = &track{status: Done, changed: s.o.Now()}
		s.tracks[id] = t
	}
	return t
}

// apply maps one event to a status (SPEC: Mapping to Session status).
func apply(t *track, ev HookEvent, owned bool, now time.Time) {
	if ev.PermissionMode != "" {
		t.mode = ev.PermissionMode
	}
	if t.openTools == nil {
		t.openTools = map[string]bool{}
	}
	switch ev.Event {
	case "SessionStart":
		if ev.Source == "compact" {
			t.status = Working
		} else {
			t.status, t.detail = Done, ""
		}
		clear(t.openTools)
	case "UserPromptSubmit":
		t.status, t.detail = Working, oneLine(ev.Prompt)
		clear(t.openTools)
	case "PreToolUse":
		t.status, t.detail = Working, toolLine(ev.ToolName, ev.ToolInput)
		if ev.ToolUseID != "" {
			t.openTools[ev.ToolUseID] = true
		}
	case "PostToolUse", "PostToolUseFailure":
		t.status = Working
		delete(t.openTools, ev.ToolUseID)
	case "SubagentStart":
		t.status = Working
	case "PermissionRequest":
		t.status, t.detail = NeedsYou, "Asks to use "+toolLine(ev.ToolName, ev.ToolInput)
	case "Notification":
		switch ev.NotificationType {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
			if t.status != NeedsYou {
				t.status, t.detail = NeedsYou, oneLine(ev.Message)
			}
		}
	case "Stop":
		t.status, t.detail = Done, oneLine(ev.LastAssistantMessage)
		clear(t.openTools)
	case "StopFailure":
		t.status, t.detail = Failed, failureWords(ev.Error)
		clear(t.openTools)
	case "SessionEnd":
		// A session the Console started ends when its tmux pane does: `/clear` sends SessionEnd and
		// then a SessionStart with a new id in the same pane.
		if !owned {
			t.status, t.detail = Ended, ""
			clear(t.openTools)
		}
	}
}

var failures = map[string]string{
	"rate_limit":            "Stopped: rate limited",
	"authentication_failed": "Stopped: signed out of Claude",
	"billing_error":         "Stopped: billing problem",
	"server_error":          "Stopped: Claude's servers failed",
	"max_output_tokens":     "Stopped: reply too long",
	"model_not_found":       "Stopped: model not found",
	"invalid_request":       "Stopped: invalid request",
}

func failureWords(kind string) string {
	if w, ok := failures[kind]; ok {
		return w
	}
	if kind == "" {
		return "Stopped on an error"
	}
	return oneLine("Stopped on an error: " + kind)
}

// toolLine is a tool call in one line: its description or command, else the tool's name.
func toolLine(name string, input json.RawMessage) string {
	var in struct {
		Description string `json:"description"`
		Command     string `json:"command"`
		FilePath    string `json:"file_path"`
		Pattern     string `json:"pattern"`
	}
	_ = json.Unmarshal(input, &in)
	for _, v := range []string{in.Description, in.Command, in.FilePath, in.Pattern} {
		if strings.TrimSpace(v) != "" {
			return oneLine(name + ": " + v)
		}
	}
	return oneLine(name)
}

// oneLine is the first non-empty line of s, cut to detailMax characters.
func oneLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if utf8.RuneCountInString(l) > detailMax {
			r := []rune(l)
			l = string(r[:detailMax-1]) + "…"
		}
		return l
	}
	return ""
}

// ---- fallbacks -----------------------------------------------------------------------------------

// check covers what the hooks miss: an interrupt, a long silence, a session that is gone.
func (s *Supervisor) check(ctx context.Context, panesToo bool) {
	now := s.o.Now()
	type job struct {
		t     *track
		owned bool
		path  string
		pane  string
	}
	var jobs []job
	s.mu.Lock()
	for id, t := range s.tracks {
		if _, ok := s.sessions[id]; ok && t.transcript != "" {
			jobs = append(jobs, job{t: t, owned: true, path: t.transcript})
		}
	}
	for _, o := range s.others {
		if o.t.status != Ended {
			jobs = append(jobs, job{t: o.t, path: o.t.transcript, pane: o.t.pane})
		}
	}
	s.mu.Unlock()

	changed := false
	for _, j := range jobs {
		var mod time.Time
		if fi, err := os.Stat(j.path); err == nil {
			mod = fi.ModTime()
		}
		gone := false
		if !j.owned && j.pane != "" && panesToo {
			gone = s.paneGone(ctx, j.pane)
		}
		interrupted := false
		s.mu.Lock()
		t := j.t
		readTail := (t.status == Working || t.status == NeedsYou) && !mod.IsZero() &&
			mod.After(t.lastEvent) && !mod.Equal(t.seenMod) && now.Sub(t.lastEvent) >= s.o.Quiet
		s.mu.Unlock()
		if readTail {
			interrupted = lastIsInterrupt(j.path)
		}
		s.mu.Lock()
		before := t.status
		if readTail {
			t.seenMod = mod
		}
		last := t.lastEvent
		if mod.After(last) {
			last = mod
		}
		switch {
		case gone:
			t.status, t.detail = Ended, ""
		case interrupted:
			t.status, t.detail = Done, "Interrupted"
			clear(t.openTools)
		case t.status == Working && len(t.openTools) == 0 && now.Sub(last) >= s.o.IdleDone:
			t.status = Done
		// Needs you stays until an event or its pane says otherwise: a prompt left overnight still waits.
		case !j.owned && t.status != Working && t.status != NeedsYou && now.Sub(last) >= s.o.StaleEnded:
			t.status, t.detail = Ended, ""
		}
		if t.status != before {
			t.changed = now
			changed = true
		}
		s.mu.Unlock()
	}
	if changed {
		s.mu.Lock()
		s.trimEnded()
		s.mu.Unlock()
		s.notify()
	}
}

// paneGone reports whether tmux says the pane no longer exists. Any other answer keeps it.
func (s *Supervisor) paneGone(ctx context.Context, pane string) bool {
	res, err := s.o.Programs.Run(ctx, "", hostprog.Tmux, "-u", "display-message", "-p", "-t", pane, "#{pane_id}")
	if err != nil {
		return false
	}
	if res.ExitCode == 0 {
		return false
	}
	msg := string(res.Stderr)
	return strings.Contains(msg, "can't find pane") || strings.Contains(msg, "no server running")
}

// tailBytes is how much of a transcript's end is read to find its last entry.
const tailBytes = 64 << 10

// lastIsInterrupt reports whether the transcript's last message is Claude Code's interrupt marker.
func lastIsInterrupt(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > tailBytes {
		_, _ = f.Seek(fi.Size()-tailBytes, io.SeekStart)
	}
	b, err := io.ReadAll(io.LimitReader(f, tailBytes))
	if err != nil {
		return false
	}
	var lines [][]byte
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), tailBytes)
	for sc.Scan() {
		lines = append(lines, append([]byte(nil), sc.Bytes()...))
	}
	for i := len(lines) - 1; i >= 0; i-- {
		var e struct {
			Type    string `json:"type"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(lines[i], &e) != nil {
			continue
		}
		switch e.Type {
		case "assistant":
			return false
		case "user":
			return strings.HasPrefix(firstText(e.Message.Content), "[Request interrupted by user")
		}
	}
	return false
}

// firstText is a message's text: the string itself, or its first text block.
func firstText(c json.RawMessage) string {
	var s string
	if json.Unmarshal(c, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(c, &blocks) == nil {
		for _, b := range blocks {
			if b.Type == "text" {
				return b.Text
			}
		}
	}
	return ""
}

// ---- the board -----------------------------------------------------------------------------------

// endOwned keeps a Console session that just ended on the board. Called with s.mu held.
func (s *Supervisor) endOwned(x Session) {
	t := s.tracks[x.ID]
	delete(s.tracks, x.ID)
	delete(s.panes, x.ID)
	if t == nil {
		t = &track{}
	}
	t.status, t.detail, t.changed = Ended, "", s.o.Now()
	clear(t.openTools)
	x.Tmux = ""
	s.others[x.ID] = &other{s: x, t: t, owned: true}
	s.trimEnded()
}

// trimEnded drops the oldest ended sessions beyond maxEnded. Called with s.mu held.
func (s *Supervisor) trimEnded() {
	var ended []*other
	for _, o := range s.others {
		if o.t.status == Ended {
			ended = append(ended, o)
		}
	}
	if len(ended) <= maxEnded {
		return
	}
	for range len(ended) - maxEnded {
		oldest := ended[0]
		for _, o := range ended[1:] {
			if o.t.changed.Before(oldest.t.changed) {
				oldest = o
			}
		}
		delete(s.others, oldest.s.ID)
		for i, o := range ended {
			if o == oldest {
				ended = append(ended[:i], ended[i+1:]...)
				break
			}
		}
	}
}

func withTrack(x Session, t *track, owned bool) Session {
	x.Owned = owned
	if t == nil {
		x.Status, x.Changed = Done, x.Started
		return x
	}
	x.Status, x.Mode, x.Detail, x.Changed = t.status, t.mode, t.detail, t.changed.UTC().Truncate(time.Second)
	return x
}
