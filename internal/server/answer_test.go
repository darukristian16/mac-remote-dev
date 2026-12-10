package server_test

// Allow or Deny through the API, with a real `console hook --wait` held open on the other side.

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/darukristian16/mac-remote-dev/internal/sessions"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

const (
	answerPath  = "/api/sessions/answer"
	allowStdout = `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}` + "\n"
	denyStdout  = `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"Denied from the Console by the owner."}}}` + "\n"
)

// heldPrompt is a Console with one permission prompt waiting. wait gives what its hook printed.
func heldPrompt(t *testing.T) (c *testkit.Console, ask sessions.Ask, wait func() string) {
	t.Helper()
	bin := testkit.ConsoleBinary(t)
	c = permissionConsole(t)
	wait = startWaitHook(t, bin, c.HookSocket, "1", recorded(t, "04-permission.json", c.Home))
	return c, waitForAsk(t, c, hookSessionID), wait
}

func answer(askID, decision string) map[string]string {
	return map[string]string{"id": hookSessionID, "ask": askID, "decision": decision}
}

// refusal checks res has status code and gives the reason in its body.
func refusal(t *testing.T, res *http.Response, code int) string {
	t.Helper()
	var e struct{ Error string }
	testkit.JSON(t, res, &e)
	if res.StatusCode != code || e.Error == "" {
		t.Fatalf("got %d %q, want %d with a reason", res.StatusCode, e.Error, code)
	}
	return e.Error
}

func TestAnswerFromThePhone(t *testing.T) {
	c, ask, wait := heldPrompt(t)
	res := c.Post(t, testkit.Phone, answerPath, answer(ask.ID, "allow"))
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("answer: %d %s", res.StatusCode, body)
	}
	var l struct {
		Sessions []row `json:"sessions"`
	}
	testkit.JSON(t, res, &l)
	if len(l.Sessions) != 1 {
		t.Fatalf("sessions = %+v", l.Sessions)
	}
	if x := l.Sessions[0]; x.ID != hookSessionID || x.Status != "working" || x.Detail != "Sent Allow from the Console" || x.Ask != nil {
		t.Fatalf("row = %+v", x)
	}
	if got := wait(); got != allowStdout {
		t.Fatalf("hook printed %q, want %q", got, allowStdout)
	}
}

func TestSecondAnswerIs409(t *testing.T) {
	c, ask, wait := heldPrompt(t)
	res := c.Post(t, testkit.Phone, answerPath, answer(ask.ID, "allow"))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("first answer: %d", res.StatusCode)
	}
	reason := refusal(t, c.Post(t, testkit.Laptop, answerPath, answer(ask.ID, "deny")), http.StatusConflict)
	if reason != "That prompt was already answered or timed out." {
		t.Fatalf("reason = %q", reason)
	}
	if got := wait(); got != allowStdout {
		t.Fatalf("hook printed %q, want %q", got, allowStdout)
	}
}

func TestAnswerRefuses(t *testing.T) {
	c, ask, wait := heldPrompt(t)
	for _, d := range []string{"always", "Allow", ""} {
		refusal(t, c.Post(t, testkit.Phone, answerPath, answer(ask.ID, d)), http.StatusBadRequest)
	}
	notJSON := func() *http.Response {
		req, err := http.NewRequest(http.MethodPost, c.URL+answerPath, strings.NewReader("{not json"))
		must(t, err)
		req.Header.Set(testkit.DeviceHeader, testkit.Phone)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		return res
	}
	refusal(t, notJSON(), http.StatusBadRequest)
	refusal(t, c.Post(t, testkit.Phone, answerPath, answer("no-such-prompt", "allow")), http.StatusConflict)
	for _, dev := range []string{testkit.Stranger, testkit.NoDevice} {
		reason := refusal(t, c.Post(t, dev, answerPath, answer(ask.ID, "allow")), http.StatusForbidden)
		if !strings.Contains(reason, "may not use the Console") {
			t.Fatalf("%q: reason = %q", dev, reason)
		}
	}
	foreign := func() *http.Response {
		body := `{"id":"` + hookSessionID + `","ask":"` + ask.ID + `","decision":"allow"}`
		req, err := http.NewRequest(http.MethodPost, c.URL+answerPath, strings.NewReader(body))
		must(t, err)
		req.Header.Set(testkit.DeviceHeader, testkit.Phone)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://evil.example")
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		return res
	}
	refusal(t, foreign(), http.StatusForbidden)

	// None of those touched the prompt: it is still on the board and takes the owner's answer.
	if x, ok := boardRow(t, c, hookSessionID); !ok || x.Ask == nil || x.Ask.ID != ask.ID {
		t.Fatalf("the prompt is no longer held: %v %+v", ok, x)
	}
	res := c.Post(t, testkit.Phone, answerPath, answer(ask.ID, "deny"))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("answer after the refusals: %d", res.StatusCode)
	}
	if got := wait(); got != denyStdout {
		t.Fatalf("hook printed %q, want %q", got, denyStdout)
	}
}
