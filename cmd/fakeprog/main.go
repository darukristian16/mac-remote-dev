// Command fakeprog stands in for an external program (docker, tmux, claude, launchctl, tailscale, git, ps, osascript, open, df, top, sysctl)
// in tests. It is one binary reached through symlinks named after the program it plays.
//
// Each call appends one JSON line {"args":[...],"dir":"..."} to <dir>/<name>.calls.jsonl, then plays
// the first rule in <dir>/<name>.script.json whose args are a prefix of the call's args
// (a rule without args matches anything). <dir> is the folder holding the symlink. With no script
// or no matching rule it prints nothing and exits 0.
//
// A rule: {"args":["ps"], "stdout":"...", "stderr":"...", "exit":1, "delay_ms":500, "times":1}
// "times" limits how often a rule is used (0 = always); the use count is kept in <name>.uses.json,
// so a script can say "fail once, then succeed".
// "requires" makes a rule match only while the flag file <dir>/<requires>.flag exists; "creates" and
// "removes" make or delete such a flag when the rule plays. Flags give a fake a little state, such as
// a tmux window that exists from new-window until kill-window.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"
)

type rule struct {
	Args     []string `json:"args"`
	Stdout   string   `json:"stdout"`
	Stderr   string   `json:"stderr"`
	Exit     int      `json:"exit"`
	DelayMS  int      `json:"delay_ms"`
	Times    int      `json:"times"`
	Requires string   `json:"requires"`
	Creates  string   `json:"creates"`
	Removes  string   `json:"removes"`
	// Follow keeps the fake running, printing what is appended to <dir>/<follow> from the start,
	// until that file is removed: a stand-in for a stream such as `docker events`.
	Follow string `json:"follow"`
}

func main() {
	self, err := filepath.Abs(os.Args[0])
	if err != nil {
		fail(err)
	}
	dir, name := filepath.Dir(self), filepath.Base(self)
	args := os.Args[1:]
	if args == nil {
		args = []string{}
	}
	wd, _ := os.Getwd()

	// The lock serialises concurrent calls of the same fake so the logs stay whole lines.
	lock, err := os.OpenFile(filepath.Join(dir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		fail(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		fail(err)
	}
	line, _ := json.Marshal(map[string]any{"args": args, "dir": wd})
	f, err := os.OpenFile(filepath.Join(dir, name+".calls.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fail(err)
	}
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()

	r, ok := pick(dir, name, args)
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if !ok {
		return
	}
	if r.DelayMS > 0 {
		time.Sleep(time.Duration(r.DelayMS) * time.Millisecond)
	}
	_, _ = os.Stdout.WriteString(r.Stdout)
	_, _ = os.Stderr.WriteString(r.Stderr)
	if r.Follow != "" {
		follow(filepath.Join(dir, r.Follow))
	}
	os.Exit(r.Exit)
}

// follow prints path as it grows. It returns when the file is gone (the test's folder was removed).
func follow(path string) {
	var at int64
	for {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		if _, err := f.Seek(at, io.SeekStart); err == nil {
			n, _ := io.Copy(os.Stdout, f)
			at += n
		}
		_ = f.Close()
		time.Sleep(10 * time.Millisecond)
	}
}

func pick(dir, name string, args []string) (rule, bool) {
	b, err := os.ReadFile(filepath.Join(dir, name+".script.json"))
	if err != nil {
		return rule{}, false
	}
	var rules []rule
	if err := json.Unmarshal(b, &rules); err != nil {
		fail(fmt.Errorf("%s.script.json: %w", name, err))
	}
	usesPath := filepath.Join(dir, name+".uses.json")
	uses := map[string]int{}
	if b, err := os.ReadFile(usesPath); err == nil {
		_ = json.Unmarshal(b, &uses)
	}
	for i, r := range rules {
		if len(r.Args) > len(args) || !slices.Equal(r.Args, args[:len(r.Args)]) {
			continue
		}
		if r.Requires != "" {
			if _, err := os.Stat(filepath.Join(dir, r.Requires+".flag")); err != nil {
				continue
			}
		}
		key := strconv.Itoa(i)
		if r.Times > 0 && uses[key] >= r.Times {
			continue
		}
		uses[key]++
		b, _ := json.Marshal(uses)
		_ = os.WriteFile(usesPath, b, 0o644)
		if r.Creates != "" {
			_ = os.WriteFile(filepath.Join(dir, r.Creates+".flag"), nil, 0o644)
		}
		if r.Removes != "" {
			_ = os.Remove(filepath.Join(dir, r.Removes+".flag"))
		}
		return r, true
	}
	return rule{}, false
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "fakeprog:", err)
	os.Exit(127)
}
