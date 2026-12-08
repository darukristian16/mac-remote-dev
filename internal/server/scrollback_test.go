package server_test

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

func scrollback(t *testing.T, c *testkit.Console, device, id string) (int, string, string) {
	code, body := scrollbackBody(t, c, device, id)
	return code, body.Text, body.Error
}

type scrollbackView struct {
	Text, Error string
	Cols        int
}

func scrollbackBody(t *testing.T, c *testkit.Console, device, id string) (int, scrollbackView) {
	t.Helper()
	res := c.Get(t, device, "/api/sessions/"+id+"/scrollback")
	var body scrollbackView
	code := res.StatusCode
	testkit.JSON(t, res, &body)
	return code, body
}

func TestScrollbackIsTheWholeHistoryAsPlainTextWithWrappedLinesJoined(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	_, s, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)
	waitFor(t, func() bool {
		out, _ := exec.Command(h.tmux, "capture-pane", "-p", "-t", s.Tmux+":").Output()
		return strings.Contains(string(out), "Claude stand-in ready")
	})

	// More lines than the pane is tall, so the first ones are only in the history; one line wider
	// than the pane, so tmux wraps it; and colour, which the text leaves out.
	long := strings.Repeat("abcdefghij", 25)
	lines := []string{long, "\x1b[31mred\x1b[0m"}
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	for _, l := range lines {
		must(t, exec.Command(h.tmux, "send-keys", "-t", s.Tmux+":", "-l", l).Run())
		must(t, exec.Command(h.tmux, "send-keys", "-t", s.Tmux+":", "Enter").Run())
	}
	waitFor(t, func() bool {
		_, text, _ := scrollback(t, c, testkit.Phone, s.ID)
		return strings.Contains(text, "got line 60")
	})

	code, text, _ := scrollback(t, c, testkit.Phone, s.ID)
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	for _, want := range []string{"Claude stand-in ready\n", "got line 1\n", "got " + long + "\n", "got line 60"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b") {
		t.Fatalf("escape codes in the text:\n%q", text)
	}
	if strings.HasSuffix(text, "\n\n") {
		t.Fatalf("blank lines left at the end: %q", text[len(text)-20:])
	}

	// The terminal's width in columns, which the page lays the text out in: here the size a session
	// starts at, then what a client makes it.
	if _, b := scrollbackBody(t, c, testkit.Phone, s.ID); b.Cols != 120 {
		t.Fatalf("cols %d, want 120", b.Cols)
	}
	must(t, exec.Command(h.tmux, "resize-window", "-t", s.Tmux+":", "-x", "48", "-y", "29").Run())
	if _, b := scrollbackBody(t, c, testkit.Phone, s.ID); b.Cols != 48 {
		t.Fatalf("cols after resizing %d, want 48", b.Cols)
	}
}

func TestScrollbackRefusesStrangersAndSessionsItDidNotStart(t *testing.T) {
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	_, s, _ := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)

	if code, _, _ := scrollback(t, c, testkit.Stranger, s.ID); code != 403 {
		t.Fatalf("stranger: %d", code)
	}
	if code, _, msg := scrollback(t, c, testkit.Phone, "00000000-0000-4000-8000-000000000000"); code != 404 || msg == "" {
		t.Fatalf("unknown session: %d %q", code, msg)
	}
}
