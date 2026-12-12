package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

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
