// Package hooksetup merges the Console's Claude Code hooks into a settings.json file and takes them
// out again (SPEC: Session status). Only the Console's own entries are touched: every other key and
// hook stays as it was, in its order. A run that would change nothing writes nothing, not even a
// backup; a run that changes the file first copies it next to itself.
package hooksetup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// Events are the hook events the board needs.
var Events = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure", "SubagentStart",
	"PermissionRequest", "Notification", "Stop", "StopFailure", "SessionEnd",
}

// Timeout is the async hooks' timeout in seconds. `console hook` gives up after one second by
// itself; async hooks never hold Claude up.
const Timeout = 5

// WaitTimeout is the PermissionRequest hook's timeout in seconds. That hook runs `console hook
// --wait`, which is not async: Claude Code reads the owner's Allow or Deny from its output.
const WaitTimeout = 600

// waitEvent is the one event whose hook waits for an answer.
const waitEvent = "PermissionRequest"

const waitFlag = " --wait"

// Command is the hook command for the console executable at bin: the path quoted for the shell
// Claude Code runs it with (the installed path contains a space).
func Command(bin string) string {
	return "'" + strings.ReplaceAll(bin, "'", `'\''`) + "' hook"
}

// ours reports whether a hook command is one the Console installed, from this executable or an
// earlier one at another path.
func ours(cmd, want string) bool {
	cmd = strings.TrimSuffix(cmd, waitFlag)
	return cmd == want || strings.HasSuffix(cmd, "/console' hook")
}

// Result says what a run did.
type Result struct {
	Changed bool
	Backup  string // the copy made before the change; empty if none was needed
}

// Install puts one command hook per event running command, and removes older Console hooks. The
// hooks are async, except PermissionRequest's, which runs command with --wait.
func Install(path, command string) (Result, error) {
	return edit(path, command, true)
}

// Uninstall removes every Console hook.
func Uninstall(path, command string) (Result, error) {
	return edit(path, command, false)
}

func edit(path, command string, install bool) (Result, error) {
	orig, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Result{}, err
	}
	if !exists || len(bytes.TrimSpace(orig)) == 0 {
		if !install {
			return Result{}, nil
		}
		orig = []byte("{}")
	}
	top, err := decodeObject(orig)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", path, err)
	}
	var hooks object
	if raw, ok := top.get("hooks"); ok {
		if hooks, err = decodeObject(raw); err != nil {
			return Result{}, fmt.Errorf("%s: hooks: %w", path, err)
		}
	}
	for _, ev := range Events {
		var groups []json.RawMessage
		if raw, ok := hooks.get(ev); ok {
			if err := json.Unmarshal(raw, &groups); err != nil {
				return Result{}, fmt.Errorf("%s: hooks.%s: %w", path, ev, err)
			}
		}
		if install && alreadyRight(groups, ev, command) {
			continue // left byte for byte: Claude Code reorders keys when it saves the file
		}
		kept, err := withoutOurs(groups, command)
		if err != nil {
			return Result{}, fmt.Errorf("%s: hooks.%s: %w", path, ev, err)
		}
		if install {
			g, _ := json.Marshal(wantGroup(ev, command))
			kept = append(kept, g)
		}
		if len(kept) == 0 {
			hooks.del(ev)
		} else {
			b, _ := json.Marshal(kept)
			hooks.set(ev, b)
		}
	}
	if len(hooks) == 0 {
		top.del("hooks")
	} else {
		top.set("hooks", hooks.encode())
	}
	next, err := pretty(top.encode())
	if err != nil {
		return Result{}, err
	}
	before, err := pretty(orig)
	if err != nil {
		return Result{}, err
	}
	if exists && bytes.Equal(before, next) {
		return Result{}, nil
	}
	if !exists && !install {
		return Result{}, nil
	}
	return save(path, orig, next, exists)
}

// save writes next over the file at path: first a backup of orig next to it if it existed, then
// next through a temporary file, so the file is never half written. The file keeps its mode.
func save(path string, orig, next []byte, exists bool) (Result, error) {
	res := Result{Changed: true}
	mode := os.FileMode(0o600)
	if exists {
		if fi, err := os.Stat(path); err == nil {
			mode = fi.Mode().Perm()
		}
		res.Backup = path + ".console-backup-" + time.Now().Format("20060102-150405")
		if err := os.WriteFile(res.Backup, orig, mode); err != nil {
			return Result{}, err
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Result{}, err
	}
	tmp := path + ".console-tmp"
	if err := os.WriteFile(tmp, next, mode); err != nil {
		return Result{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return Result{}, err
	}
	return res, nil
}

// wantGroup is the matcher group Install puts in event.
func wantGroup(event, command string) map[string]any {
	h := map[string]any{"type": "command", "command": command, "async": true, "timeout": float64(Timeout)}
	if event == waitEvent {
		h = map[string]any{"type": "command", "command": command + waitFlag, "timeout": float64(WaitTimeout)}
	}
	return map[string]any{"hooks": []any{h}}
}

// alreadyRight reports whether an event's groups hold exactly one Console handler, alone in a
// group equal to the one wanted for that event in content, whatever its key order or place among
// the groups.
func alreadyRight(groups []json.RawMessage, event, command string) bool {
	found := false
	for _, g := range groups {
		var v struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		}
		if json.Unmarshal(g, &v) != nil {
			return false
		}
		n := 0
		for _, h := range v.Hooks {
			if ours(h.Command, command) {
				n++
			}
		}
		if n == 0 {
			continue
		}
		var got map[string]any
		if found || n != 1 || json.Unmarshal(g, &got) != nil || !reflect.DeepEqual(got, wantGroup(event, command)) {
			return false
		}
		found = true
	}
	return found
}

// withoutOurs drops the Console's handlers from each matcher group, and groups left with none.
func withoutOurs(groups []json.RawMessage, command string) ([]json.RawMessage, error) {
	var out []json.RawMessage
	for _, g := range groups {
		o, err := decodeObject(g)
		if err != nil {
			return nil, err
		}
		raw, ok := o.get("hooks")
		if !ok {
			out = append(out, g)
			continue
		}
		var hs []json.RawMessage
		if err := json.Unmarshal(raw, &hs); err != nil {
			return nil, err
		}
		var keep []json.RawMessage
		for _, h := range hs {
			var c struct {
				Command string `json:"command"`
			}
			_ = json.Unmarshal(h, &c)
			if !ours(c.Command, command) {
				keep = append(keep, h)
			}
		}
		if len(keep) == len(hs) {
			out = append(out, g)
			continue
		}
		if len(keep) == 0 {
			continue
		}
		b, _ := json.Marshal(keep)
		o.set("hooks", b)
		out = append(out, o.encode())
	}
	return out, nil
}

// ---- a JSON object that keeps its keys in order ---------------------------------------------------

type field struct {
	key string
	val json.RawMessage
}

type object []field

func decodeObject(b []byte) (object, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var o object
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		o = append(o, field{k.(string), v})
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err == nil {
		return nil, errors.New("text after the JSON object")
	}
	return o, nil
}

func (o object) get(k string) (json.RawMessage, bool) {
	for _, f := range o {
		if f.key == k {
			return f.val, true
		}
	}
	return nil, false
}

func (o *object) set(k string, v json.RawMessage) {
	for i, f := range *o {
		if f.key == k {
			(*o)[i].val = v
			return
		}
	}
	*o = append(*o, field{k, v})
}

func (o *object) del(k string) {
	for i, f := range *o {
		if f.key == k {
			*o = append((*o)[:i], (*o)[i+1:]...)
			return
		}
	}
}

func (o object) encode() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(f.val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func pretty(b []byte) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, bytes.TrimSpace(b), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}
