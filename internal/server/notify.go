package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path/filepath"

	"github.com/darukristian16/mac-remote-dev/internal/caller"
	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
)

// bodyRunes is how much of a session's line a notification carries.
const bodyRunes = 180

var statusWords = map[sessions.Status]string{sessions.NeedsYou: "Needs you", sessions.Done: "Done", sessions.Failed: "Failed"}

// Notices turns session events into notifications and sends them, one after another so that two about
// one session arrive in order. The function it returns never blocks; ctx ends the sending.
func Notices(ctx context.Context, p *push.Service, home string) func(sessions.Event) {
	queue := make(chan push.Message, 64)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-queue:
				p.Send(ctx, m)
			}
		}
	}()
	return func(e sessions.Event) {
		select {
		case queue <- sessionNotice(e, home):
		default:
			log.Print("push: too many notifications waiting; one was dropped")
		}
	}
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
