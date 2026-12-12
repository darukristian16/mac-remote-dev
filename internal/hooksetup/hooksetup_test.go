package hooksetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The installed executable's path has a space in it.
const bin = "/Users/owner/Library/Application Support/Console/bin/console"

const theirs = `{
  "permissions": {"allow": ["Bash(ls)"]},
  "model": "opus",
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "say done"}]}
    ],
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "/usr/local/bin/guard"}]}
    ]
  },
  "theme": "dark"
}
`

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func backups(t *testing.T, p string) []string {
	m, _ := filepath.Glob(p + ".console-backup-*")
	return m
}

func TestCommandQuotesThePath(t *testing.T) {
	if got := Command(bin); got != `'/Users/owner/Library/Application Support/Console/bin/console' hook` {
		t.Fatalf("got %s", got)
	}
	if got := Command("/a/it's/console"); got != `'/a/it'\''s/console' hook` {
		t.Fatalf("got %s", got)
	}
}

func TestInstallKeepsEverythingElseAndIsIdempotent(t *testing.T) {
	p := write(t, theirs)
	cmd := Command(bin)
	res, err := Install(p, cmd)
	if err != nil || !res.Changed || res.Backup == "" {
		t.Fatalf("first run: %+v %v", res, err)
	}
	if read(t, res.Backup) != theirs {
		t.Fatal("the backup is not the file as it was")
	}
	after := read(t, p)
	var doc struct {
		Permissions map[string]any              `json:"permissions"`
		Model       string                      `json:"model"`
		Theme       string                      `json:"theme"`
		Hooks       map[string][]map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(after), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Model != "opus" || doc.Theme != "dark" || doc.Permissions == nil {
		t.Fatalf("other settings changed: %s", after)
	}
	plain := strings.Count(after, `"command": "`+cmd+`"`)
	waiting := strings.Count(after, `"command": "`+cmd+` --wait"`)
	if plain != len(Events)-1 || waiting != 1 {
		t.Fatalf("%d plain and %d waiting Console hooks, want %d and 1", plain, waiting, len(Events)-1)
	}
	for _, ev := range Events {
		if len(doc.Hooks[ev]) == 0 {
			t.Fatalf("no %s hook", ev)
		}
	}
	if len(doc.Hooks["Stop"]) != 2 || len(doc.Hooks["PreToolUse"]) != 2 {
		t.Fatalf("the owner's own hooks were not kept: %s", after)
	}
	// Keys keep their order.
	if !(strings.Index(after, `"permissions"`) < strings.Index(after, `"model"`) &&
		strings.Index(after, `"model"`) < strings.Index(after, `"hooks"`) &&
		strings.Index(after, `"hooks"`) < strings.Index(after, `"theme"`)) {
		t.Fatalf("keys reordered: %s", after)
	}

	// A second run changes nothing and writes nothing, backup included.
	res2, err := Install(p, cmd)
	if err != nil || res2.Changed || res2.Backup != "" {
		t.Fatalf("second run: %+v %v", res2, err)
	}
	if read(t, p) != after || len(backups(t, p)) != 1 {
		t.Fatal("the second run wrote something")
	}

	// Uninstall leaves the owner's file as it was, in content.
	if _, err := Uninstall(p, cmd); err != nil {
		t.Fatal(err)
	}
	var a, b any
	_ = json.Unmarshal([]byte(read(t, p)), &a)
	_ = json.Unmarshal([]byte(theirs), &b)
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	if string(aj) != string(bj) {
		t.Fatalf("after uninstall:\n%s\nwant\n%s", aj, bj)
	}
}

// An earlier install from another path is replaced, not doubled.
func TestInstallReplacesAnOlderConsolePath(t *testing.T) {
	p := write(t, "{}")
	if _, err := Install(p, Command("/old/place/console")); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(p, Command(bin)); err != nil {
		t.Fatal(err)
	}
	s := read(t, p)
	if strings.Contains(s, "/old/place") || strings.Count(s, "Application Support") != len(Events) {
		t.Fatalf("got %s", s)
	}
}

func TestNoFileAndEmptyHooks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "settings.json")
	if res, err := Uninstall(p, Command(bin)); err != nil || res.Changed {
		t.Fatalf("uninstall with no file: %+v %v", res, err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("uninstall created the file")
	}
	res, err := Install(p, Command(bin))
	if err != nil || !res.Changed || res.Backup != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := Uninstall(p, Command(bin)); err != nil {
		t.Fatal(err)
	}
	if s := strings.TrimSpace(read(t, p)); s != "{}" {
		t.Fatalf("got %s", s)
	}
}

func TestRefusesAFileItCannotRead(t *testing.T) {
	p := write(t, `{"hooks": [1, 2]}`)
	if _, err := Install(p, Command(bin)); err == nil {
		t.Fatal("accepted hooks that are not an object")
	}
	if read(t, p) != `{"hooks": [1, 2]}` || len(backups(t, p)) != 0 {
		t.Fatal("a refused file was changed")
	}
}

// Claude Code rewrites settings.json with its own key order and may add groups after ours; a run
// then has nothing to do. Seen live: every setup run said "changed" and made a backup.
func TestInstallAcceptsItsHookAfterClaudeRewritesTheFile(t *testing.T) {
	cmd := Command(bin)
	q, _ := json.Marshal(cmd)
	ourGroup := `{"hooks": [{"type": "command", "command": ` + string(q) + `, "timeout": 5, "async": true}]}`
	var evs []string
	for _, ev := range Events {
		groups := ourGroup
		if ev == "PermissionRequest" {
			w, _ := json.Marshal(cmd + " --wait")
			groups = `{"hooks": [{"timeout": 600, "command": ` + string(w) + `, "type": "command"}]}`
		}
		if ev == "Stop" {
			groups += `, {"hooks": [{"type": "command", "command": "say done"}]}`
		}
		evs = append(evs, `"`+ev+`": [`+groups+`]`)
	}
	body := "{\n  \"advisorModel\": \"opus\",\n  \"hooks\": {" + strings.Join(evs, ", ") + "}\n}\n"
	p := write(t, body)
	res, err := Install(p, cmd)
	if err != nil || res.Changed || res.Backup != "" {
		t.Fatalf("run on a rewritten file: %+v %v", res, err)
	}
	if read(t, p) != body || len(backups(t, p)) != 0 {
		t.Fatal("the run wrote something")
	}
}

// A Console hook that differs from the wanted one, or is there twice, is still put right.
func TestInstallRepairsAStaleOrDoubledHook(t *testing.T) {
	cmd := Command(bin)
	q, _ := json.Marshal(cmd)
	for name, groups := range map[string]string{
		"not async":   `{"hooks": [{"type": "command", "command": ` + string(q) + `, "timeout": 5}]}`,
		"old timeout": `{"hooks": [{"type": "command", "command": ` + string(q) + `, "timeout": 30, "async": true}]}`,
		"matcher":     `{"matcher": "Bash", "hooks": [{"type": "command", "command": ` + string(q) + `, "timeout": 5, "async": true}]}`,
		"twice": `{"hooks": [{"type": "command", "command": ` + string(q) + `, "timeout": 5, "async": true}]}, ` +
			`{"hooks": [{"type": "command", "command": ` + string(q) + `, "timeout": 5, "async": true}]}`,
		"shared group": `{"hooks": [{"type": "command", "command": "say hi"}, {"type": "command", "command": ` + string(q) + `, "timeout": 5, "async": true}]}`,
	} {
		var evs []string
		for _, ev := range Events {
			evs = append(evs, `"`+ev+`": [`+groups+`]`)
		}
		p := write(t, `{"hooks": {`+strings.Join(evs, ", ")+`}}`)
		res, err := Install(p, cmd)
		if err != nil || !res.Changed {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
		var doc struct {
			Hooks map[string][]map[string]any `json:"hooks"`
		}
		if err := json.Unmarshal([]byte(read(t, p)), &doc); err != nil {
			t.Fatal(err)
		}
		w, _ := json.Marshal(cmd + " --wait")
		after := read(t, p)
		if n := strings.Count(after, string(q)) + strings.Count(after, string(w)); n != len(Events) || strings.Contains(after, "matcher") {
			t.Fatalf("%s: %d Console hooks, want %d", name, n, len(Events))
		}
		res2, _ := Install(p, cmd)
		if res2.Changed {
			t.Fatalf("%s: second run changed again", name)
		}
	}
}

// handlers returns every hook handler of one event in the file at p, in order.
func handlers(t *testing.T, p, event string) []map[string]any {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Hooks []map[string]any `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(read(t, p)), &doc); err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, g := range doc.Hooks[event] {
		out = append(out, g.Hooks...)
	}
	return out
}

func TestPermissionRequestWaitsAndTheRestDoNot(t *testing.T) {
	p := write(t, "")
	cmd := Command("/x y/console")
	if _, err := Install(p, cmd); err != nil {
		t.Fatal(err)
	}
	wait := handlers(t, p, "PermissionRequest")[0]
	if wait["command"] != "'/x y/console' hook --wait" || wait["timeout"] != float64(600) {
		t.Fatalf("PermissionRequest: %v", wait)
	}
	if _, ok := wait["async"]; ok {
		t.Fatalf("PermissionRequest has an async key: %v", wait)
	}
	stop := handlers(t, p, "Stop")[0]
	if stop["command"] != "'/x y/console' hook" || stop["async"] != true || stop["timeout"] != float64(5) {
		t.Fatalf("Stop: %v", stop)
	}
	if res, err := Install(p, cmd); err != nil || res.Changed {
		t.Fatalf("second run: %+v %v", res, err)
	}
}

func TestInstallUpgradesAnAsyncPermissionHook(t *testing.T) {
	cmd := Command(bin)
	q, _ := json.Marshal(cmd)
	p := write(t, `{"hooks": {"PermissionRequest": [`+
		`{"hooks": [{"type": "command", "command": `+string(q)+`, "async": true, "timeout": 5}]}, `+
		`{"matcher": "Bash", "hooks": [{"type": "command", "command": "say asking"}]}]}}`)
	if res, err := Install(p, cmd); err != nil || !res.Changed {
		t.Fatalf("%+v %v", res, err)
	}
	got, _ := json.Marshal(handlers(t, p, "PermissionRequest"))
	want, _ := json.Marshal([]map[string]any{
		{"type": "command", "command": "say asking"},
		{"type": "command", "command": cmd + " --wait", "timeout": 600},
	})
	if string(got) != string(want) {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	if !strings.Contains(read(t, p), `"matcher": "Bash"`) {
		t.Fatal("the owner's matcher was lost")
	}
	if n := len(backups(t, p)); n != 1 {
		t.Fatalf("%d backups, want 1", n)
	}
}

func TestUninstallRemovesTheWaitingHook(t *testing.T) {
	cmd := Command(bin)
	installed := write(t, "{}")
	if _, err := Install(installed, cmd); err != nil {
		t.Fatal(err)
	}
	older := write(t, `{"hooks": {"PermissionRequest": [{"hooks": [{"type": "command", "command": "'/old/console' hook --wait", "timeout": 600}]}]}}`)
	for _, p := range []string{installed, older} {
		if res, err := Uninstall(p, cmd); err != nil || !res.Changed {
			t.Fatalf("%+v %v", res, err)
		}
		if s := read(t, p); strings.Contains(s, "/console' hook") {
			t.Fatalf("a Console hook is left: %s", s)
		}
	}
}
