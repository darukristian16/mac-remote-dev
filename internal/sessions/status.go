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
	"slices"
	"strings"
	"time"
	"unicode/utf8"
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
	server     string // the tmux server of that pane, kept only for a session the Console does not own
	transcript string
	openTools  map[string]bool // PreToolUse without its PostToolUse yet
	bash       []bashCall      // the Bash ones of openTools with their commands, oldest first
	asks       []*waiting      // permission prompts held open, oldest first
	seenMod    time.Time       // the transcript's mtime when it was last read
	hookID     string          // Claude's current session id (differs from a Console id after /clear)
	refusal    string          // why an outside session cannot open, once checked; empty if it can
	checked    bool            // whether refusal has been worked out for the current pane
	unread     bool            // tmux could not be read for the current pane: try again only in the full check
	viewHeld   time.Time       // until then, Open refuses with whyViewMade and runs no tmux (holdView)
	next       string          // the outside row /clear started in this one's pane
	// The halves of a /clear heard from this outside row and not yet paired: when its SessionEnd said
	// reason "clear", and when its SessionStart said source "clear".
	clearEnd, clearStart time.Time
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
	AgentID              string          `json:"agent_id"`           // set on a subagent's events
	Unattended           bool            `json:"console_unattended"` // set by `console hook`: nobody is at the session
}

var hookID = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`)
var paneID = regexp.MustCompile(`^%[0-9]{1,9}$`)

// Hook applies one hook event. pane is the hook's $TMUX_PANE and tmux its $TMUX (both "" outside tmux).
// Pane ids repeat across tmux servers, so a pane counts only on the tmux server the Console uses.
func (s *Supervisor) Hook(pane, tmux string, raw []byte) error {
	ev, err := parseHook(raw)
	if err != nil {
		return err
	}
	s.applyHook(ev, pane, tmux, nil)
	return nil
}

func parseHook(raw []byte) (HookEvent, error) {
	var ev HookEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return ev, errors.New("not a hook event: " + err.Error())
	}
	if !hookID.MatchString(ev.SessionID) {
		return ev, errors.New("the hook event has no valid session_id")
	}
	if ev.Event == "" {
		return ev, errors.New("the hook event has no hook_event_name")
	}
	return ev, nil
}

// applyHook applies ev to its session and returns that session's track, or nil if it has none. A
// prompt w is added in the same step, so that no later event can slip between the two and miss it.
func (s *Supervisor) applyHook(ev HookEvent, pane, tmux string, w *waiting) *track {
	if !paneID.MatchString(pane) {
		pane = ""
	}
	server, _, _ := strings.Cut(tmux, ",")
	defer s.claudeExited(ev, server, pane) // after the lock is let go, also for an end of no known row
	now := s.o.Now()
	s.mu.Lock()
	// Only a pane on the Console's own tmux server can match a session the Console started.
	ownPane := pane
	if server == "" || !s.isOwnServerLocked(server) {
		ownPane = ""
	}
	t, owned := s.trackFor(ev, ownPane, now)
	if t == nil {
		s.mu.Unlock()
		return nil
	}
	before, shown := *t, oldest(t)
	apply(t, ev, owned, now)
	if w != nil {
		addPrompt(t, w)
		showOldest(t)
	}
	t.lastEvent = now
	moved, linked := false, false
	if owned {
		if ownPane != "" {
			t.pane = ownPane
		}
	} else {
		located := pane != "" && filepath.IsAbs(server) && !strings.ContainsRune(server, 0)
		// An outside session: remember where it runs, on whichever tmux server. One that starts
		// outside tmux (resumed there) has left the pane it was in.
		var at, on string
		if located {
			at, on = pane, filepath.Clean(server)
		}
		if (located || ev.Event == "SessionStart") && (t.pane != at || t.server != on) {
			t.checked, t.refusal, t.unread, t.viewHeld = false, "", false, time.Time{}
			t.pane, t.server = at, on
			moved = true // what the row says about opening no longer holds: the page is told
		}
		linked = s.heardClear(ev, t, located, now)
	}
	if ev.TranscriptPath != "" {
		t.transcript = ev.TranscriptPath
	}
	t.hookID = ev.SessionID
	if t.status != before.status || t.detail != before.detail {
		t.changed = now
	}
	changed := moved || linked || t.status != before.status || t.detail != before.detail || t.mode != before.mode || oldest(t) != shown
	e, tell := s.eventLocked(ev, t, owned, before.status)
	s.mu.Unlock()
	if tell && s.o.OnEvent != nil {
		s.o.OnEvent(e)
	}
	if changed {
		s.notify()
	}
	return t
}

// Event is one thing a session did that the owner should hear about.
type Event struct {
	ID, Project, Detail string
	Status              Status // NeedsYou, Done or Failed
}

// eventLocked says whether ev, just applied to t, is news: the session now needs the owner, Claude
// finished a turn (Stop only: a start, /clear, Esc or silence also read as Done), or it failed.
// Called with s.mu held.
func (s *Supervisor) eventLocked(ev HookEvent, t *track, owned bool, before Status) (Event, bool) {
	switch {
	case ev.Unattended:
		return Event{}, false
	case t.status == NeedsYou && before != NeedsYou:
	case ev.Event == "Stop" || ev.Event == "StopFailure":
	default:
		return Event{}, false
	}
	// A session the Console started is found by its own id, which Claude's differs from after /clear.
	id, x := ev.SessionID, (*Session)(nil)
	if owned {
		for i, tr := range s.tracks {
			if tr == t {
				id, x = i, s.sessions[i]
			}
		}
	} else if o := s.others[id]; o != nil {
		x = &o.s
	}
	if x == nil {
		return Event{}, false // still starting
	}
	return Event{ID: id, Project: x.Project, Detail: t.detail, Status: t.status}, true
}

// clearGap is the longest between the two hooks /clear sends, one session's end and the next one's
// start. Each gives up after a second.
const clearGap = 10 * time.Second

// heardClear records what ev says about a /clear of the outside session ev names, whose track is t,
// and reports whether the board changed. /clear ends one session with reason "clear" and starts the
// next with source "clear" (claude 2.1.346); neither names the other, and the hooks are async. So
// the two are paired when they come from one pane of one tmux server within clearGap of each other,
// in either order; each half is used once. A start takes the latest end waiting for it. An end takes
// a start only while one alone waits: with two, a second /clear is under way and whose is whose
// shows once its end arrives. A session whose end never said "clear" is never linked. located says
// ev came from a pane. Called with s.mu held.
func (s *Supervisor) heardClear(ev HookEvent, t *track, located bool, now time.Time) (changed bool) {
	// Started again other than by /clear (resumed): it follows nothing.
	if ev.Event == "SessionStart" && ev.Source != "clear" && ev.Source != "compact" {
		changed = t.next != "" || !t.clearEnd.IsZero()
		t.next, t.clearEnd, t.clearStart = "", time.Time{}, time.Time{}
	}
	ended := ev.Event == "SessionEnd" && ev.Reason == "clear" && t.next == ""
	started := ev.Event == "SessionStart" && ev.Source == "clear"
	if !located || !ended && !started {
		return changed
	}
	if ended {
		t.clearEnd = now
	} else {
		t.clearStart = now
	}
	if started {
		me := s.others[ev.SessionID]
		if from := latestEnd(s.waitingHalves(t, now, true), me); from != nil {
			s.link(from, me)
		}
	}
	// Ends that now have one start to take, until none is left.
	for {
		ends, starts := s.waitingHalves(t, now, true), s.waitingHalves(t, now, false)
		ends = slices.DeleteFunc(ends, func(o *other) bool { return len(without(starts, o)) != 1 })
		from := latestEnd(ends, nil)
		if from == nil {
			return true // a half is kept in the board file too
		}
		s.link(from, without(starts, from)[0])
	}
}

// waitingHalves is the outside rows of t's pane with a half of a /clear still to pair, heard within
// clearGap: their ends, or their starts. Called with s.mu held.
func (s *Supervisor) waitingHalves(t *track, now time.Time, ends bool) []*other {
	var out []*other
	for _, o := range s.others {
		half := o.t.clearStart
		if ends {
			half = o.t.clearEnd
		}
		if !o.owned && o.t.pane == t.pane && o.t.server == t.server && !half.IsZero() && now.Sub(half) <= clearGap {
			out = append(out, o)
		}
	}
	return out
}

// latestEnd is the row of l, other than not, whose end came last; nil if there is none.
func latestEnd(l []*other, not *other) (latest *other) {
	for _, o := range without(l, not) {
		if latest == nil || o.t.clearEnd.After(latest.t.clearEnd) {
			latest = o
		}
	}
	return latest
}

// without is l without the row not.
func without(l []*other, not *other) []*other {
	return slices.DeleteFunc(slices.Clone(l), func(o *other) bool { return o == not })
}

// link records that /clear ended from and started to, using up both halves. Every row of a chain
// names its newest, so one step follows it. Called with s.mu held.
func (s *Supervisor) link(from, to *other) {
	from.t.clearEnd, to.t.clearStart = time.Time{}, time.Time{}
	newest := to.s.ID
	if to.t.next != "" {
		newest = to.t.next
	}
	if newest == from.s.ID {
		return
	}
	for _, o := range s.others {
		if o.t.next == from.s.ID && o.s.ID != newest {
			o.t.next = newest
		}
	}
	from.t.next = newest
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
		releaseAll(t)
		clearTools(t)
	case "UserPromptSubmit":
		t.status, t.detail = Working, oneLine(ev.Prompt)
		releaseAll(t)
		clearTools(t)
	case "PreToolUse":
		t.status, t.detail = Working, toolLine(ev.ToolName, ev.ToolInput)
		if ev.ToolUseID != "" {
			t.openTools[ev.ToolUseID] = true
		}
		callStarted(t, ev)
	case "PostToolUse", "PostToolUseFailure":
		t.status = Working
		delete(t.openTools, ev.ToolUseID)
		callFinished(t, ev.ToolUseID)
	case "SubagentStart":
		t.status = Working
	case "PermissionRequest":
		t.status, t.detail = NeedsYou, askLine(ev)
	case "Notification":
		switch ev.NotificationType {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
			if t.status != NeedsYou {
				t.status, t.detail = NeedsYou, oneLine(ev.Message)
			}
		}
	case "Stop":
		t.status, t.detail = Done, oneLine(ev.LastAssistantMessage)
		releaseAll(t)
		clearTools(t)
	case "StopFailure":
		t.status, t.detail = Failed, failureWords(ev.Error)
		releaseAll(t)
		clearTools(t)
	case "SessionEnd":
		releaseAll(t)
		// A session the Console started ends when its tmux pane does: `/clear` sends SessionEnd and
		// then a SessionStart with a new id in the same pane.
		if !owned {
			t.status, t.detail = Ended, ""
			clearTools(t)
		}
	}
	showOldest(t)
}

// clearTools forgets the tool calls under way.
func clearTools(t *track) {
	clear(t.openTools)
	t.bash = nil
}

// oldest is the prompt the board shows for t, or nil.
func oldest(t *track) *waiting {
	if len(t.asks) == 0 {
		return nil
	}
	return t.asks[0]
}

// askLine is the line of a session that asks for permission.
func askLine(ev HookEvent) string {
	return "Asks to use " + toolLine(ev.ToolName, ev.ToolInput)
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
		serv  string
		probe bool // inspect the pane this round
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
			jobs = append(jobs, job{t: o.t, path: o.t.transcript, pane: o.t.pane, serv: o.t.server,
				probe: o.t.pane != "" && (panesToo || !o.t.checked && !o.t.unread)})
		}
	}
	s.mu.Unlock()

	changed := false
	for _, j := range jobs {
		var mod time.Time
		if fi, err := os.Stat(j.path); err == nil {
			mod = fi.ModTime()
		}
		gone, probed, why := false, false, ""
		if j.probe {
			gone, why, probed = s.probePane(ctx, j.t, j.serv, j.pane)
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
		if j.probe && t.pane == j.pane && t.server == j.serv {
			if probed {
				if t.opening(why) {
					changed = true // the row shows it, so the board is read again
				}
			}
			t.unread = !probed
		}
		last := t.lastEvent
		if mod.After(last) {
			last = mod
		}
		switch {
		case gone:
			t.status, t.detail = Ended, ""
			releaseAll(t)
		case interrupted:
			t.status, t.detail = Done, "Interrupted"
			releaseAll(t)
			clearTools(t)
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

// opening records what tmux said about opening t's pane, and reports whether that is news. Called
// with s.mu held.
func (t *track) opening(why string) (news bool) {
	news = !t.checked || t.refusal != why
	t.refusal, t.checked = why, true
	return news
}

// probePane looks at t's pane: whether Claude left it, and why it cannot open if so. probed is false
// when nothing could be learned; what we know stays.
func (s *Supervisor) probePane(ctx context.Context, t *track, server, pane string) (gone bool, why string, probed bool) {
	switch s.serverRefusal(server) {
	case whyLeft:
		return true, whyLeft, true // its socket is gone: the server stopped, the pane with it
	case whyForeignTmux:
		return false, whyForeignTmux, true // not the owner's tmux: do not run it at all
	}
	f, ok := s.inspect(ctx, server, pane)
	if !ok {
		return false, "", false
	}
	if f.left() {
		return true, whyLeft, true
	}
	why = s.refusal(server, f)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case why == whyConsoleView && s.inItsView(t, server, pane, f):
		why = "" // the owner ended their session: Claude runs on in t's own open view
	case why == "" && s.o.Now().Before(t.viewHeld):
		why = whyViewMade
	}
	return false, why, true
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
	releaseAll(t)
	clearTools(t)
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
	x.Owned, x.Ask, x.Next = owned, nil, ""
	if t == nil {
		x.Status, x.Changed = Done, x.Started
		return x
	}
	x.Status, x.Mode, x.Detail, x.Changed = t.status, t.mode, t.detail, t.changed.UTC().Truncate(time.Second)
	if w := oldest(t); w != nil {
		a := w.ask
		x.Ask = &a
	}
	x.Openable, x.Why, x.Next = false, "", t.next
	if !owned && t.status != Ended {
		switch {
		case t.pane == "":
			x.Why = whyNoTmux
		case t.refusal != "":
			x.Why = t.refusal
		case t.checked:
			x.Openable = true
		}
	}
	return x
}
