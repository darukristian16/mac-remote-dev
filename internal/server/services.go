package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/services"
)

func (s *srv) servicesReady(w http.ResponseWriter) bool {
	if s.cfg.Services == nil {
		writeErr(w, http.StatusInternalServerError, "Services are not set up in this Console.")
		return false
	}
	return true
}

func (s *srv) listServices(w http.ResponseWriter, r *http.Request) {
	if s.servicesReady(w) {
		writeJSON(w, http.StatusOK, s.cfg.Services.List())
	}
}

func (s *srv) serviceAction(w http.ResponseWriter, r *http.Request) {
	if s.servicesReady(w) {
		s.writeServices(w, s.cfg.Services.Do(r.Context(), r.PathValue("action"), r.PathValue("id")))
	}
}

func (s *srv) restartGroup(w http.ResponseWriter, r *http.Request) {
	if !s.servicesReady(w) {
		return
	}
	var body struct{ Group string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "The request is not valid JSON.")
		return
	}
	s.writeServices(w, s.cfg.Services.RestartGroup(r.Context(), body.Group))
}

// serviceLogs streams a container's log as server-sent events: "lines" as they come, with the last
// one's time as the event id so a reconnect goes on from it; "end" when the container stops; "fail"
// with Docker's words if it cannot be read. `docker logs` runs for as long as the page is reading.
func (s *srv) serviceLogs(w http.ResponseWriter, r *http.Request) {
	if !s.servicesReady(w) {
		return
	}
	// Another site open in the Phone's browser is the Phone here: it may not set a process running.
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "Logs open only from the Console's own page.")
		return
	}
	id := r.PathValue("id")
	if !s.cfg.Services.Has(id) {
		writeErr(w, http.StatusNotFound, services.ErrUnknown.Error())
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "Streaming is not supported here.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()
	// The connection is used again for the page's next request: leave no deadline on it.
	defer func() { _ = http.NewResponseController(w).SetWriteDeadline(time.Time{}) }()
	send := func(event, at string, data any) error {
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		// A Phone that has gone must not hold `docker logs` until TCP gives up.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(20 * time.Second))
		if at != "" {
			at = "id: " + at + "\n"
		}
		if _, err := fmt.Fprintf(w, "%sevent: %s\ndata: %s\n\n", at, event, b); err != nil {
			return err
		}
		fl.Flush()
		return nil
	}
	since := r.Header.Get("Last-Event-ID")
	if since == "" {
		since = r.URL.Query().Get("since")
	}
	err := s.cfg.Services.Logs(r.Context(), id, since,
		func(l []services.Line) error { return send("lines", l[len(l)-1].At, l) },
		s.cfg.Heartbeat, func() error { return send("ping", "", struct{}{}) })
	var no services.Refused
	switch {
	case r.Context().Err() != nil:
	case errors.As(err, &no):
		_ = send("fail", "", map[string]string{"error": "Docker cannot read the log: " + no.Error()})
	case err != nil:
		log.Printf("server: logs: %v", err) // the error, never a line of the log
		_ = send("fail", "", map[string]string{"error": "The log could not be read."})
	default:
		_ = send("end", "", struct{}{})
	}
}

// writeServices answers an action with the list as it is now, or why it was not done. Docker's own
// failures are not a 502: the page reads that as the Host being unreachable.
func (s *srv) writeServices(w http.ResponseWriter, err error) {
	var no services.Refused
	switch {
	case errors.Is(err, services.ErrUnknown):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.As(err, &no):
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	case err != nil:
		log.Printf("server: services: %v", err)
		writeErr(w, http.StatusInternalServerError, "That did not work; the Console's log says why.")
	default:
		writeJSON(w, http.StatusOK, s.cfg.Services.List())
	}
}
