// Package server is the Console's HTTP handler: the JSON API, its server-sent-event streams and the
// embedded single-page app. It runs the same in process (tests), on loopback (dev) and on tsnet.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/caller"
	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/projects"
)

// Config is everything the handler depends on. Nothing in it reaches the Host except Programs.
type Config struct {
	// Resolver says which device sent each request; Allow lists the device names that may use the Console.
	Resolver caller.Resolver
	Allow    []string
	// Programs are the external programs the Console may run.
	Programs hostprog.Programs
	// SPA holds the built page (index.html and its assets, fonts, icons and licences).
	SPA fs.FS
	// HostName is the Host's name as shown in the page; Version is the Console's build.
	HostName string
	Version  string
	// Heartbeat is how often /api/events sends a ping. Default 15s.
	Heartbeat time.Duration
	// Projects is the Projects list and its changes, kept in the central config.
	Projects *projects.Service
	// Hub tells open event streams that something changed. Optional.
	Hub *Hub
}

// Hub fans one "something changed" signal out to every open event stream.
type Hub struct {
	mu   sync.Mutex
	subs map[chan string]struct{}
}

// NewHub returns a Hub with no listeners.
func NewHub() *Hub { return &Hub{subs: map[chan string]struct{}{}} }

// Notify tells every stream that topic changed. A stream that is behind keeps one pending notice.
func (h *Hub) Notify(topic string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- topic:
		default:
		}
	}
}

func (h *Hub) subscribe() (chan string, func()) {
	c := make(chan string, 8)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		delete(h.subs, c)
		h.mu.Unlock()
	}
}

// New returns the Console's handler. Every route goes through the caller allow-list.
func New(cfg Config) http.Handler {
	if cfg.Heartbeat <= 0 {
		cfg.Heartbeat = 15 * time.Second
	}
	s := &srv{cfg: cfg}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/host", s.host)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/projects", s.listProjects)
	mux.HandleFunc("POST /api/projects", s.changeProjects(func(p *projects.Service, path string) (projects.List, error) { return p.Add(path) }))
	mux.HandleFunc("POST /api/projects/hide", s.changeProjects(func(p *projects.Service, path string) (projects.List, error) { return p.Hide(path) }))
	mux.HandleFunc("POST /api/projects/show", s.changeProjects(func(p *projects.Service, path string) (projects.List, error) { return p.Show(path) }))
	mux.HandleFunc("POST /api/projects/spawn", s.setSpawn)
	mux.HandleFunc("POST /api/remote-control/start", s.changeProjectsCtx(func(r *http.Request, p *projects.Service, path string) (projects.List, error) {
		return p.StartRemote(r.Context(), path)
	}))
	mux.HandleFunc("POST /api/remote-control/stop", s.changeProjectsCtx(func(r *http.Request, p *projects.Service, path string) (projects.List, error) {
		return p.StopRemote(r.Context(), path)
	}))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "No such endpoint: "+r.Method+" "+r.URL.Path)
	})
	mux.HandleFunc("/", s.spa)
	return caller.Require(cfg.Allow, cfg.Resolver, securityHeaders(jsonOnly(mux)))
}

type srv struct{ cfg Config }

// HostInfo is the reply of GET /api/host.
type HostInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Device  string `json:"device"`
}

func (s *srv) host(w http.ResponseWriter, r *http.Request) {
	d, _ := caller.FromContext(r.Context())
	writeJSON(w, http.StatusOK, HostInfo{Name: s.cfg.HostName, Version: s.cfg.Version, Device: d.Name})
}

// events is the live stream. It says hello (with the heartbeat interval, so the page can tell a
// silent stream from a dead one), then pings, and sends "projects" when a Project's state changed
// on the Host, so the page reads the list again.
func (s *srv) events(w http.ResponseWriter, r *http.Request) {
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
	send := func(event string, data any) bool {
		b, _ := json.Marshal(data)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	if !send("hello", map[string]any{"heartbeat_ms": s.cfg.Heartbeat.Milliseconds()}) {
		return
	}
	t := time.NewTicker(s.cfg.Heartbeat)
	defer t.Stop()
	var changes chan string
	if s.cfg.Hub != nil {
		c, unsubscribe := s.cfg.Hub.subscribe()
		defer unsubscribe()
		changes = c
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case topic := <-changes:
			if !send(topic, map[string]any{}) {
				return
			}
		case <-t.C:
			if !send("ping", map[string]any{}) {
				return
			}
		}
	}
}

// spa serves a file of the built page if it exists, and index.html for every other path, so a
// reload on any screen opens the app.
func (s *srv) spa(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}
	if s.cfg.SPA == nil {
		writeErr(w, http.StatusServiceUnavailable, "The page was not built into this executable.")
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name != "" && name != "index.html" {
		if fi, err := fs.Stat(s.cfg.SPA, name); err == nil && !fi.IsDir() {
			if strings.HasPrefix(name, "assets/") || strings.HasPrefix(name, "fonts/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			http.ServeFileFS(w, r, s.cfg.SPA, name)
			return
		}
	}
	b, err := fs.ReadFile(s.cfg.SPA, "index.html")
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "The page was not built into this executable.")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

// jsonOnly refuses a change (any method but GET and HEAD) that is not sent as JSON from the Console's
// own page. A form on another site, open in the Phone's browser, could otherwise post to the Console
// as the Phone: a JSON body needs a CORS preflight, which the Console never answers.
func jsonOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "https://"+r.Host && o != "http://"+r.Host {
			writeErr(w, http.StatusForbidden, "Changes are only accepted from the Console's own page.")
			return
		}
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			writeErr(w, http.StatusUnsupportedMediaType, "Send the change as JSON (Content-Type: application/json).")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *srv) listProjects(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Projects == nil {
		writeErr(w, http.StatusServiceUnavailable, "Projects are not set up in this Console.")
		return
	}
	l, err := s.cfg.Projects.List(r.URL.Query().Get("q"))
	writeList(w, l, err)
}

// changeProjects reads {"path": "..."} and applies one change to the Projects list.
func (s *srv) changeProjects(do func(*projects.Service, string) (projects.List, error)) http.HandlerFunc {
	return s.changeProjectsCtx(func(_ *http.Request, p *projects.Service, path string) (projects.List, error) { return do(p, path) })
}

// changeProjectsCtx is changeProjects for a change that needs the request (to run Host programs).
func (s *srv) changeProjectsCtx(do func(*http.Request, *projects.Service, string) (projects.List, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Projects == nil {
			writeErr(w, http.StatusServiceUnavailable, "Projects are not set up in this Console.")
			return
		}
		var body struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, "The request is not valid JSON: "+err.Error())
			return
		}
		l, err := do(r, s.cfg.Projects, body.Path)
		writeList(w, l, err)
	}
}

// setSpawn reads {"path": "...", "mode": "same-dir" | "worktree"}.
func (s *srv) setSpawn(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Projects == nil {
		writeErr(w, http.StatusServiceUnavailable, "Projects are not set up in this Console.")
		return
	}
	var body struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "The request is not valid JSON: "+err.Error())
		return
	}
	l, err := s.cfg.Projects.SetSpawn(body.Path, body.Mode)
	writeList(w, l, err)
}

func writeList(w http.ResponseWriter, l projects.List, err error) {
	var rs *projects.Reason
	switch {
	case errors.As(err, &rs):
		writeErr(w, rs.Code, rs.Msg)
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusOK, l)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeErr replies with the Console's error shape: a reason a person can act on.
func writeErr(w http.ResponseWriter, code int, reason string) {
	writeJSON(w, code, map[string]string{"error": reason})
}
