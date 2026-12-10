package sessions

// Allow or Deny from the board. A `console hook --wait` that reports a permission prompt is held
// open (Hold) while the session shows the command; the owner's answer (Answer) is returned to that
// one hook. Whatever else releases it releases it with no decision, and the terminal goes on asking.
// Waiting prompts are kept in memory only.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Decision is the owner's answer to a permission prompt; "" is no answer.
type Decision string

const (
	Allow Decision = "allow"
	Deny  Decision = "deny"
)

// Ask is a permission prompt the owner can answer from the board.
type Ask struct {
	// ID is new for every prompt, so an answer reaches only the prompt the owner saw.
	ID      string `json:"id"`
	Command string `json:"command"`
	// Folder is where the command would run, with the home folder written "~".
	Folder string `json:"folder"`
}

// ErrGone is returned by Answer for a prompt that is no longer waiting.
var ErrGone = errors.New("That prompt was already answered or timed out.")

// waiting is a prompt held open. Guarded by Supervisor.mu.
type waiting struct {
	ask    Ask
	detail string // the session's line while this prompt is the one shown
	// toolID is the tool call the prompt is about, taken from its PreToolUse (the prompt itself has
	// none); "" until that arrives.
	toolID   string
	decision chan Decision // gets exactly one value, when release takes the prompt off its track
}

// bashCall is a Bash call that has started and not finished.
type bashCall struct{ id, command string }

// Hold applies the event as Hook does, then blocks until the owner answers, the prompt is dropped,
// AskWait passes or ctx ends. "" means no decision. It returns at once for anything but a prompt of
// the main session whose command and folder the board can show in full.
func (s *Supervisor) Hold(ctx context.Context, pane, tmux string, raw []byte) (Decision, error) {
	ev, err := parseHook(raw)
	if err != nil {
		return "", err
	}
	w, err := s.prompt(ev)
	t := s.applyHook(ev, pane, tmux, w) // the board hears of the event even if nothing is held
	if w == nil || t == nil {
		return "", err
	}
	timeout := time.NewTimer(s.o.AskWait)
	defer timeout.Stop()
	select {
	case d := <-w.decision:
		return d, nil
	case <-ctx.Done():
	case <-timeout.C:
	}
	now := s.o.Now()
	s.mu.Lock()
	shown := oldest(t)
	gaveUp := release(t, w, "")
	if gaveUp {
		showOldest(t)
		if next := oldest(t); next != nil && next != shown {
			t.changed = now // the row shows another prompt
		}
	}
	s.mu.Unlock()
	if gaveUp {
		s.notify()
	}
	// If an answer or a drop came first, its value is here instead.
	return <-w.decision, nil
}

// Answer releases the waiting prompt askID of session id with d, or returns ErrGone.
func (s *Supervisor) Answer(id, askID string, d Decision) error {
	var sent string
	switch d {
	case Allow:
		sent = "Sent Allow from the Console"
	case Deny:
		sent = "Sent Deny from the Console"
	default:
		return errors.New("the decision must be allow or deny")
	}
	now := s.o.Now()
	s.mu.Lock()
	t := s.tracks[id]
	if o := s.others[id]; t == nil && o != nil {
		t = o.t
	}
	i := -1
	if t != nil {
		i = slices.IndexFunc(t.asks, func(w *waiting) bool { return w.ask.ID == askID })
	}
	if i < 0 {
		s.mu.Unlock()
		return ErrGone
	}
	release(t, t.asks[i], d)
	t.status, t.detail = Working, sent
	showOldest(t)
	// The answer is news from the session: the silence while it waited does not make it Done.
	t.changed, t.lastEvent = now, now
	s.mu.Unlock()
	s.notify()
	return nil
}

// prompt is what to hold for ev, or nil if the owner cannot answer it from the board.
func (s *Supervisor) prompt(ev HookEvent) (*waiting, error) {
	// A subagent's prompt is answered in the terminal.
	if ev.Event != "PermissionRequest" || ev.AgentID != "" {
		return nil, nil
	}
	command, ok := showable(ev.ToolName, ev.ToolInput)
	if !ok {
		return nil, nil
	}
	folder, ok := s.folder(ev.Cwd)
	if !ok {
		return nil, nil
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	return &waiting{ask: Ask{ID: id, Command: command, Folder: folder}, detail: askLine(ev), decision: make(chan Decision, 1)}, nil
}

// folder is cwd as the board shows it, or false if it could not be shown as it is.
func (s *Supervisor) folder(cwd string) (string, bool) {
	if cwd == "" || strings.ContainsFunc(cwd, func(r rune) bool { return !visible(r) }) || stackedMarks(cwd) {
		return "", false
	}
	if home := strings.TrimSuffix(s.o.Home, "/"); home != "" {
		if cwd == home {
			return "~", true
		}
		if rest, ok := strings.CutPrefix(cwd, home+"/"); ok {
			return "~/" + rest, true
		}
	}
	return cwd, true
}

// ---- a track's prompts. All called with Supervisor.mu held. --------------------------------------

// addPrompt puts w behind the prompts already waiting and gives it the newest open call of its
// command that no other prompt has.
func addPrompt(t *track, w *waiting) {
	for _, c := range slices.Backward(t.bash) {
		if c.command == w.ask.Command && !slices.ContainsFunc(t.asks, func(o *waiting) bool { return o.toolID == c.id }) {
			w.toolID = c.id
			break
		}
	}
	t.asks = append(t.asks, w)
}

// release takes w off the board and sends its hook d. It reports false, and does nothing, if w was
// released before: a prompt gets one decision.
func release(t *track, w *waiting, d Decision) bool {
	i := slices.Index(t.asks, w)
	if i < 0 {
		return false
	}
	t.asks = slices.Delete(t.asks, i, i+1)
	forgetCall(t, w.toolID) // a refused call never finishes; a later prompt must not take it
	w.decision <- d         // never blocks: buffered, and sent to only here
	return true
}

// releaseAll drops every waiting prompt, with no decision.
func releaseAll(t *track) {
	for len(t.asks) > 0 {
		release(t, t.asks[0], "")
	}
}

// showOldest keeps a session with a prompt waiting under Needs you, whatever else it reported.
func showOldest(t *track) {
	if len(t.asks) > 0 {
		t.status, t.detail = NeedsYou, t.asks[0].detail
	}
}

// callStarted records a PreToolUse of Bash, and gives its id to the oldest prompt still without one.
func callStarted(t *track, ev HookEvent) {
	if ev.ToolName != "Bash" || ev.ToolUseID == "" || ev.AgentID != "" {
		return
	}
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(ev.ToolInput, &in) != nil || in.Command == "" {
		return
	}
	t.bash = append(t.bash, bashCall{ev.ToolUseID, in.Command})
	for _, w := range t.asks {
		if w.toolID == "" && w.ask.Command == in.Command {
			w.toolID = ev.ToolUseID
			break
		}
	}
}

// callFinished drops the prompt about the tool call id, which has run or failed.
func callFinished(t *track, id string) {
	if id == "" {
		return
	}
	if i := slices.IndexFunc(t.asks, func(w *waiting) bool { return w.toolID == id }); i >= 0 {
		release(t, t.asks[i], "")
	}
	forgetCall(t, id)
}

func forgetCall(t *track, id string) {
	t.bash = slices.DeleteFunc(t.bash, func(c bashCall) bool { return c.id == id })
}

// ---- what can be shown ---------------------------------------------------------------------------

// The largest command the board shows. A longer one is answered in the terminal.
const (
	askMaxChars = 600
	askMaxLines = 12
)

// showable returns the command to put on the board, or false if the owner could not see all of it:
// only a Bash call with nothing in its input that changes what the command may do, short enough to
// show whole, and without characters that hide, reorder or paint over text.
func showable(tool string, input json.RawMessage) (string, bool) {
	if tool != "Bash" {
		return "", false
	}
	// A map, not a struct: struct fields match keys in any case.
	var in map[string]json.RawMessage
	if json.Unmarshal(input, &in) != nil {
		return "", false
	}
	for key := range in {
		switch key {
		case "command", "description", "timeout", "run_in_background":
		default:
			return "", false
		}
	}
	var command string
	if json.Unmarshal(in["command"], &command) != nil || strings.TrimSpace(command) == "" {
		return "", false
	}
	if utf8.RuneCountInString(command) > askMaxChars || strings.Count(command, "\n") >= askMaxLines {
		return "", false
	}
	for _, r := range command {
		if r != '\n' && r != '\t' && !visible(r) {
			return "", false
		}
	}
	if stackedMarks(command) {
		return "", false
	}
	return command, true
}

// stackedMarks reports whether s has combining marks that could paint over the text around them:
// one that is not on a letter, or more than two in a row.
func stackedMarks(s string) bool {
	marks, onLetter := 0, false
	for _, r := range s {
		if !unicode.In(r, unicode.Mn, unicode.Me) {
			marks, onLetter = 0, unicode.IsLetter(r)
			continue
		}
		if marks++; !onLetter || marks > 2 {
			return true
		}
	}
	return false
}

// visible reports whether r shows on screen as itself. Not U+2800, the Braille pattern with no dots,
// which looks like a space; nor U+FFFD, which stands in for bytes that could not be read.
func visible(r rune) bool {
	return r != '\u2800' && r != utf8.RuneError && unicode.IsPrint(r) &&
		!unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}
