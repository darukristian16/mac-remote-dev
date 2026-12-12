package server_test

// Notifications through the real seam: a browser subscribes over the API, hook events arrive through
// `console hook`, and the push service's stand-in opens what the Console sent.

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
	"github.com/darukristian16/mac-remote-dev/internal/testkit/pushfake"
)

func pushConsole(t *testing.T) (*testkit.Console, *pushfake.Service) {
	t.Helper()
	f := pushfake.New(t)
	c := testkit.Start(t, testkit.Options{Push: f})
	must(t, os.MkdirAll(filepath.Join(c.Home, "dev", "projects", "alpha", ".git"), 0o755))
	return c, f
}

func subscribed(t *testing.T, c *testkit.Console, f *pushfake.Service) *pushfake.Browser {
	t.Helper()
	b := f.Browser(t)
	res := c.Post(t, testkit.Phone, "/api/push/subscribe", b.Subscription())
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("subscribe: %d", res.StatusCode)
	}
	return b
}

func TestSessionEventsArePushed(t *testing.T) {
	bin := testkit.ConsoleBinary(t)
	c, f := pushConsole(t)
	b := subscribed(t, c, f)
	want := func(title, body string) {
		t.Helper()
		got := b.Received(t)
		wantMsg := push.Message{Title: title, Body: body, Tag: hookSessionID, URL: "/?open=session:" + hookSessionID}
		if got.Message != wantMsg {
			t.Fatalf("pushed %+v, want %+v", got.Message, wantMsg)
		}
	}
	send := func(file string) { runHook(t, bin, c.HookSocket, "%12", recorded(t, file, c.Home)) }

	send("01-startup.json") // the board says Done; nothing was done
	b.Nothing(t)
	send("02-prompt.json")
	b.Nothing(t)
	send("04-permission.json")
	want("alpha · Needs you", "Asks to use Bash: Create empty file made-by-claude.txt")
	send("05-notification.json") // still the same prompt
	b.Nothing(t)
	send("07-stop.json")
	want("alpha · Done", "Done. Created made-by-claude.txt.")
	send("08-stopfailure.json")
	want("alpha · Failed", "Stopped: rate limited")
	send("09-end.json")
	b.Nothing(t)
}

func TestPushEndpoints(t *testing.T) {
	c, f := pushConsole(t)
	var key struct{ Key string }
	testkit.JSON(t, c.Get(t, testkit.Phone, "/api/push"), &key)
	if len(key.Key) != 87 {
		t.Fatalf("key %q", key.Key)
	}
	b := subscribed(t, c, f)
	post := func(path string, body any, status int) {
		t.Helper()
		res := c.Post(t, testkit.Phone, path, body)
		res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("%s: %d, want %d", path, res.StatusCode, status)
		}
	}
	endpoint := map[string]string{"endpoint": b.Subscription().Endpoint}
	post("/api/push/test", endpoint, http.StatusOK)
	if got := b.Received(t); got.Message.Title != "Console" {
		t.Fatalf("test notification %+v", got.Message)
	}
	b.Status(http.StatusForbidden)
	post("/api/push/test", endpoint, http.StatusUnprocessableEntity)
	b.Received(t)
	b.Status(http.StatusCreated)
	bad := b.Subscription()
	bad.Endpoint = "https://example.com/push"
	post("/api/push/subscribe", bad, http.StatusUnprocessableEntity)
	post("/api/push/unsubscribe", endpoint, http.StatusOK)
	post("/api/push/test", endpoint, http.StatusConflict)

	res := c.Post(t, testkit.Stranger, "/api/push/subscribe", b.Subscription())
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("a stranger subscribed: %d", res.StatusCode)
	}
}

func TestAConsoleWithoutPushSaysSo(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	res := c.Get(t, testkit.Phone, "/api/push")
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("%d", res.StatusCode)
	}
}
