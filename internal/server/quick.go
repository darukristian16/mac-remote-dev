package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/projects"
	"github.com/darukristian16/mac-remote-dev/internal/quick"
)

func (s *srv) quickReady(w http.ResponseWriter) bool {
	if s.cfg.Quick == nil || s.cfg.Projects == nil {
		writeErr(w, http.StatusInternalServerError, "Quick commands are not set up in this Console.")
		return false
	}
	return true
}

// quickProject is the Project a request is about, by its id (its canonical path).
func (s *srv) quickProject(w http.ResponseWriter, id string) (string, bool) {
	p, err := s.cfg.Projects.Find(id)
	if err != nil {
		writeQuickErr(w, err)
		return "", false
	}
	return p.ID, true
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "The request is not valid JSON.")
		return false
	}
	return true
}

// writeQuickErr says why a Quick command or run request was not done. Docker-style: the reasons the
// owner can act on are the message; anything else is in the Console's log, not on the page.
func writeQuickErr(w http.ResponseWriter, err error) {
	var q *quick.Reason
	var pr *projects.Reason
	var busy *quick.BusyError
	switch {
	case errors.As(err, &busy):
		writeJSON(w, http.StatusConflict, map[string]string{"error": busy.Error(), "run_id": busy.RunID})
	case errors.As(err, &q):
		writeErr(w, q.Code, q.Msg)
	case errors.As(err, &pr):
		writeErr(w, pr.Code, pr.Msg)
	default:
		log.Printf("server: quick: %v", err)
		writeErr(w, http.StatusInternalServerError, "That did not work; the Console's log says why.")
	}
}

func (s *srv) listQuick(w http.ResponseWriter, r *http.Request) {
	if !s.quickReady(w) {
		return
	}
	project, ok := s.quickProject(w, r.URL.Query().Get("project"))
	if !ok {
		return
	}
	l, err := s.cfg.Quick.Commands().List(project)
	if err != nil {
		writeQuickErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": l})
}

func (s *srv) saveQuick(w http.ResponseWriter, r *http.Request) {
	if !s.quickReady(w) {
		return
	}
	var body struct {
		Project string
		quick.Command
	}
	if !decodeBody(w, r, &body) {
		return
	}
	project, ok := s.quickProject(w, body.Project)
	if !ok {
		return
	}
	l, err := s.cfg.Quick.Commands().Save(project, body.Command)
	if err != nil {
		writeQuickErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": l})
}

func (s *srv) deleteQuick(w http.ResponseWriter, r *http.Request) {
	if !s.quickReady(w) {
		return
	}
	var body struct{ Project, ID string }
	if !decodeBody(w, r, &body) {
		return
	}
	project, ok := s.quickProject(w, body.Project)
	if !ok {
		return
	}
	l, gone, err := s.cfg.Quick.Commands().Delete(project, body.ID)
	if err != nil {
		writeQuickErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": l, "deleted": gone})
}

func (s *srv) startRun(w http.ResponseWriter, r *http.Request) {
	if !s.quickReady(w) {
		return
	}
	var body struct {
		Project   string
		Command   string
		Confirmed bool
	}
	if !decodeBody(w, r, &body) {
		return
	}
	project, ok := s.quickProject(w, body.Project)
	if !ok {
		return
	}
	run, err := s.cfg.Quick.Start(r.Context(), project, body.Command, body.Confirmed)
	if err != nil {
		writeQuickErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *srv) listRuns(w http.ResponseWriter, r *http.Request) {
	if !s.quickReady(w) {
		return
	}
	project := r.URL.Query().Get("project")
	if project != "" {
		var ok bool
		if project, ok = s.quickProject(w, project); !ok {
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": s.cfg.Quick.List(project)})
}

func (s *srv) getRun(w http.ResponseWriter, r *http.Request) {
	if !s.quickReady(w) {
		return
	}
	run, ok := s.cfg.Quick.Get(r.PathValue("id"))
	if !ok {
		writeQuickErr(w, quick.ErrUnknownRun)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *srv) stopRun(w http.ResponseWriter, r *http.Request) {
	if !s.quickReady(w) {
		return
	}
	run, err := s.cfg.Quick.Stop(r.Context(), r.PathValue("id"))
	if err != nil {
		writeQuickErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// runOutput streams a run's output as server-sent events: "text" with the next piece (its id is
// where a reconnect goes on from), "end" with the run once it has ended and all is sent. It reads a
// file, so any number of pages can follow one run.
func (s *srv) runOutput(w http.ResponseWriter, r *http.Request) {
	if !s.quickReady(w) {
		return
	}
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "Output opens only from the Console's own page.")
		return
	}
	id := r.PathValue("id")
	if _, ok := s.cfg.Quick.Get(id); !ok {
		writeQuickErr(w, quick.ErrUnknownRun)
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
	defer func() { _ = http.NewResponseController(w).SetWriteDeadline(time.Time{}) }()
	send := func(event, at string, data any) error {
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		// A Phone that has gone must not keep the stream open until TCP gives up.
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
	from, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	if q := r.URL.Query().Get("from"); q != "" && from == 0 {
		from, _ = strconv.ParseInt(q, 10, 64)
	}
	err := s.cfg.Quick.Follow(r.Context(), id, max(from, 0),
		func(c quick.Chunk) error {
			return send("text", strconv.FormatInt(c.Next, 10), map[string]string{"text": c.Text})
		},
		func() error { return send("ping", "", struct{}{}) })
	switch {
	case r.Context().Err() != nil:
	case err != nil:
		log.Printf("server: run output: %v", err)
		_ = send("fail", "", map[string]string{"error": "The output could not be read."})
	default:
		run, _ := s.cfg.Quick.Get(id)
		_ = send("end", "", run)
	}
}
