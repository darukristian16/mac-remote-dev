package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/darukristian16/mac-remote-dev/internal/caller"
	"github.com/darukristian16/mac-remote-dev/internal/health"
	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/quick"
	"github.com/darukristian16/mac-remote-dev/internal/services"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
)

// bodyRunes is how much of a session's line a notification carries.
const bodyRunes = 180

var statusWords = map[sessions.Status]string{sessions.NeedsYou: "Needs you", sessions.Done: "Done", sessions.Failed: "Failed"}

// Notices turns what happens on the Host into notifications and sends them, one after another so
// that two about one thing arrive in order. Its methods never block.
type Notices struct {
	queue chan push.Message
	home  string
}

// NewNotices returns Notices that send until ctx ends.
func NewNotices(ctx context.Context, p *push.Service, home string) *Notices {
	n := &Notices{queue: make(chan push.Message, 64), home: home}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-n.queue:
				p.Send(ctx, m)
			}
		}
	}()
	return n
}

func (n *Notices) send(m push.Message) {
	select {
	case n.queue <- m:
	default:
		log.Print("push: too many notifications waiting; one was dropped")
	}
}

// Session tells of a session event.
func (n *Notices) Session(e sessions.Event) { n.send(sessionNotice(e, n.home)) }

// Service tells of a container that has become Crashed or Unhealthy.
func (n *Notices) Service(e services.Event) { n.send(serviceNotice(e)) }

// Run tells of a Quick command that has ended on its own.
func (n *Notices) Run(r quick.Run) { n.send(runNotice(r, n.home)) }

func runNotice(r quick.Run, home string) push.Message {
	project := filepath.Base(r.Project)
	if r.Project == home {
		project = "~"
	}
	word := "Done"
	if r.State != quick.Done {
		word = r.Outcome
	}
	return push.Message{Title: r.Name + " · " + word, Body: project, Tag: "run-" + r.CommandID, URL: "/?open=run:" + r.ID}
}

// Host tells of the disk passing "nearly full" or Tailscale signing out.
func (n *Notices) Host(e health.Event) { n.send(hostNotice(e)) }

func hostNotice(e health.Event) push.Message {
	if e.Kind == "disk" {
		return push.Message{Title: "Disk nearly full", Body: fmt.Sprintf("%d%% used, %s free", e.UsedPct, freeWords(e.Free)), Tag: "host-disk", URL: "/?open=host"}
	}
	return push.Message{Title: "Tailscale signed out", Body: "Sign the Host back in to keep your way in.", Tag: "host-tailscale", URL: "/?open=host"}
}

func freeWords(b int64) string {
	if gb := float64(b) / (1 << 30); gb >= 10 {
		return fmt.Sprintf("%.0f GB", gb)
	} else if gb >= 1 {
		return fmt.Sprintf("%.1f GB", gb)
	}
	return fmt.Sprintf("%d MB", (b+1<<19)>>20)
}

func serviceNotice(e services.Event) push.Message {
	word, body := "Unhealthy", e.Group
	if body == services.Other {
		body = ""
	}
	if e.Status == services.Crashed {
		word = "Crashed"
		if e.ExitCode != 0 {
			body = strings.TrimPrefix(body+" · exit "+strconv.Itoa(e.ExitCode), " · ")
		}
	}
	tag := e.ID
	if len(tag) > 12 {
		tag = tag[:12]
	}
	return push.Message{Title: e.Name + " · " + word, Body: body, Tag: "svc-" + tag, URL: "/?open=service:" + e.ID}
}

func sessionNotice(e sessions.Event, home string) push.Message {
	name := filepath.Base(e.Project)
	if e.Project == home {
		name = "~"
	}
	body := []rune(e.Detail)
	if len(body) > bodyRunes {
		body = append(body[:bodyRunes-1], '…')
	}
	return push.Message{Title: name + " · " + statusWords[e.Status], Body: string(body), Tag: e.ID, URL: "/?open=session:" + e.ID}
}

func (s *srv) pushReady(w http.ResponseWriter) bool {
	if s.cfg.Push == nil {
		writeErr(w, http.StatusInternalServerError, "Notifications are not set up in this Console.")
		return false
	}
	return true
}

func (s *srv) pushKey(w http.ResponseWriter, r *http.Request) {
	if s.pushReady(w) {
		writeJSON(w, http.StatusOK, map[string]string{"key": s.cfg.Push.PublicKey()})
	}
}

// pushBody reads a JSON body into v, or says why not.
func (s *srv) pushBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if !s.pushReady(w) {
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "The request is not valid JSON.")
		return false
	}
	return true
}

func (s *srv) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	var sub push.Subscription
	if !s.pushBody(w, r, &sub) {
		return
	}
	d, _ := caller.FromContext(r.Context())
	writePush(w, s.cfg.Push.Subscribe(d.Name, sub))
}

func (s *srv) pushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	var body struct{ Endpoint string }
	if s.pushBody(w, r, &body) {
		writePush(w, s.cfg.Push.Unsubscribe(body.Endpoint))
	}
}

func (s *srv) pushTest(w http.ResponseWriter, r *http.Request) {
	var body struct{ Endpoint string }
	if s.pushBody(w, r, &body) {
		writePush(w, s.cfg.Push.SendTo(r.Context(), body.Endpoint,
			push.Message{Title: "Console", Body: "Notifications work on this device.", Tag: "test", URL: "/"}))
	}
}

// writePush answers a change to notifications. A push service's refusal is not a 502: the page reads
// that as the Host being unreachable.
func writePush(w http.ResponseWriter, err error) {
	var no push.Refused
	switch {
	case errors.Is(err, push.ErrNotSubscribed):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.As(err, &no):
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	case err != nil:
		log.Printf("server: push: %v", err)
		writeErr(w, http.StatusInternalServerError, "That did not work; the Console's log says why.")
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
