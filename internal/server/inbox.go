package server

import "net/http"

func (s *srv) inboxReady(w http.ResponseWriter) bool {
	if s.cfg.Inbox == nil {
		writeErr(w, http.StatusInternalServerError, "Home is not set up in this Console.")
		return false
	}
	return true
}

func (s *srv) writeInbox(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.cfg.Inbox.Items()})
}

func (s *srv) listInbox(w http.ResponseWriter, r *http.Request) {
	if s.inboxReady(w) {
		s.writeInbox(w)
	}
}

func (s *srv) dismissInbox(w http.ResponseWriter, r *http.Request) {
	if !s.inboxReady(w) {
		return
	}
	var body struct{ ID string }
	if !decodeBody(w, r, &body) {
		return
	}
	// An item that is gone (trimmed, or dismissed on another device) is as dismissed as it can be.
	s.cfg.Inbox.Dismiss(body.ID)
	s.writeInbox(w)
}

func (s *srv) clearInbox(w http.ResponseWriter, r *http.Request) {
	if !s.inboxReady(w) {
		return
	}
	s.cfg.Inbox.Clear()
	s.writeInbox(w)
}
