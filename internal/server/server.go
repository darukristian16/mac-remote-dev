// Package server is the Console's HTTP handler: the JSON API, its server-sent-event streams and the
// embedded single-page app. It runs the same in process (tests), on loopback (dev) and on tsnet.
package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/darukristian16/mac-remote-dev/internal/caller"
	"github.com/darukristian16/mac-remote-dev/internal/health"
	"github.com/darukristian16/mac-remote-dev/internal/hostprog"
	"github.com/darukristian16/mac-remote-dev/internal/inbox"
	"github.com/darukristian16/mac-remote-dev/internal/projects"
	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/quick"
	"github.com/darukristian16/mac-remote-dev/internal/services"
	"github.com/darukristian16/mac-remote-dev/internal/sessions"
	"github.com/darukristian16/mac-remote-dev/internal/terminal"
	"github.com/darukristian16/mac-remote-dev/internal/transcripts"
)

// Go does not know the manifest's type, and the browser should not have to guess it.
func init() { _ = mime.AddExtensionType(".webmanifest", "application/manifest+json") }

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
	// Sessions are the Claude sessions the Console starts. Optional.
	Sessions *sessions.Supervisor
	// Transcripts reads past Claude sessions from ~/.claude/projects. Optional.
	Transcripts *transcripts.Reader
	// Hub tells open event streams that something changed. Optional.
	Hub *Hub
	// Push sends notifications. Optional.
	Push *push.Service
	// Services are the Docker containers. Optional.
	Services *services.Watcher
	// Health reads how the Host is doing. Optional.
	Health *health.Watcher
	// Quick are the Quick commands and their runs. Optional.
	Quick *quick.Service
	// Inbox is what Home lists. Optional.
	Inbox *inbox.Inbox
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
	mux.HandleFunc("POST /api/projects/pin", s.changeProjects(func(p *projects.Service, path string) (projects.List, error) { return p.Pin(path) }))
	mux.HandleFunc("POST /api/projects/unpin", s.changeProjects(func(p *projects.Service, path string) (projects.List, error) { return p.Unpin(path) }))
	mux.HandleFunc("POST /api/projects/show", s.changeProjects(func(p *projects.Service, path string) (projects.List, error) { return p.Show(path) }))
	mux.HandleFunc("GET /api/sessions", s.listSessions)
	mux.HandleFunc("POST /api/sessions", s.startSession)
	mux.HandleFunc("POST /api/sessions/end", s.endSession)
	mux.HandleFunc("POST /api/sessions/answer", s.answerSession)
	mux.HandleFunc("POST /api/sessions/resume", s.resumeSession)
	mux.HandleFunc("GET /api/projects/past", s.pastSessions)
	mux.HandleFunc("GET /api/sessions/{id}/terminal", s.sessionTerminal)
	mux.HandleFunc("GET /api/sessions/{id}/scrollback", s.sessionScrollback)
	mux.HandleFunc("POST /api/sessions/{id}/upload", s.sessionUpload)
	mux.HandleFunc("GET /api/push", s.pushKey)
	mux.HandleFunc("POST /api/push/subscribe", s.pushSubscribe)
	mux.HandleFunc("POST /api/push/unsubscribe", s.pushUnsubscribe)
	mux.HandleFunc("POST /api/push/test", s.pushTest)
	mux.HandleFunc("GET /api/inbox", s.listInbox)
	mux.HandleFunc("POST /api/inbox/dismiss", s.dismissInbox)
	mux.HandleFunc("POST /api/inbox/clear", s.clearInbox)
	mux.HandleFunc("GET /api/quick", s.listQuick)
	mux.HandleFunc("POST /api/quick", s.saveQuick)
	mux.HandleFunc("POST /api/quick/delete", s.deleteQuick)
	mux.HandleFunc("GET /api/runs", s.listRuns)
	mux.HandleFunc("POST /api/runs", s.startRun)
	mux.HandleFunc("GET /api/runs/{id}", s.getRun)
	mux.HandleFunc("POST /api/runs/{id}/stop", s.stopRun)
	mux.HandleFunc("GET /api/runs/{id}/output", s.runOutput)
	mux.HandleFunc("GET /api/health", s.hostHealth)
	mux.HandleFunc("GET /api/services", s.listServices)
	mux.HandleFunc("GET /api/services/{id}/logs", s.serviceLogs)
	mux.HandleFunc("POST /api/services/group", s.restartGroup)
	mux.HandleFunc("POST /api/services/{id}/{action}", s.serviceAction)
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
// silent stream from a dead one), then pings, and sends a topic ("projects", "sessions") when that
// changed on the Host, so the page reads it again.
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
// as the Phone: a JSON body needs a CORS preflight, which the Console never answers. An upload is
// sent as application/octet-stream instead, which needs the same preflight.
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
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err == nil && mt == "application/octet-stream" && isUpload(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if err != nil || mt != "application/json" {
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
		l, err := do(s.cfg.Projects, body.Path)
		writeList(w, l, err)
	}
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

// ---- Claude sessions ----------------------------------------------------------------------------

// SessionList is the reply of the sessions endpoints.
type SessionList struct {
	Sessions []sessions.Session `json:"sessions"`
	// Session is the one just started (POST /api/sessions only).
	Session *sessions.Session `json:"session,omitempty"`
}

func (s *srv) sessionsReady(w http.ResponseWriter) bool {
	if s.cfg.Sessions == nil || s.cfg.Projects == nil {
		writeErr(w, http.StatusServiceUnavailable, "Claude sessions are not set up in this Console.")
		return false
	}
	return true
}

func (s *srv) listSessions(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, SessionList{Sessions: s.cfg.Sessions.List()})
}

// startSession reads {"path": "...", "worktree": bool} and starts a Claude session in that Project.
func (s *srv) startSession(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	var body struct {
		Path     string `json:"path"`
		Worktree bool   `json:"worktree"`
		// The size of the terminal that will show the session; none or an impossible one: 120×40.
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "The request is not valid JSON: "+err.Error())
		return
	}
	p, err := s.cfg.Projects.Find(body.Path)
	if err != nil {
		writeList(w, projects.List{}, err)
		return
	}
	if body.Worktree && !p.Git {
		writeErr(w, http.StatusBadRequest, p.Path+" is not a git repo, so a session cannot start in a new worktree.")
		return
	}
	x, err := s.cfg.Sessions.Start(r.Context(), p.ID, body.Worktree, sessions.Size{Cols: body.Cols, Rows: body.Rows})
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, "The Claude session could not start. "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SessionList{Sessions: s.cfg.Sessions.List(), Session: &x})
}

// endSession reads {"id": "..."} and ends that session.
func (s *srv) endSession(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "The request is not valid JSON: "+err.Error())
		return
	}
	if err := s.cfg.Sessions.End(r.Context(), body.ID); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, "The Claude session could not be ended. "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SessionList{Sessions: s.cfg.Sessions.List()})
}

// answerSession reads {"id": "...", "ask": "...", "decision": "allow"|"deny"} and gives that answer to
// the permission prompt ask of session id, if it is still waiting.
func (s *srv) answerSession(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	var body struct {
		ID       string            `json:"id"`
		Ask      string            `json:"ask"`
		Decision sessions.Decision `json:"decision"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "The request is not valid JSON: "+err.Error())
		return
	}
	if body.Decision != sessions.Allow && body.Decision != sessions.Deny {
		writeErr(w, http.StatusBadRequest, "The decision must be allow or deny.")
		return
	}
	if err := s.cfg.Sessions.Answer(body.ID, body.Ask, body.Decision); err != nil {
		// With a valid decision, the only way to fail is that the prompt is gone (sessions.ErrGone).
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SessionList{Sessions: s.cfg.Sessions.List()})
}

// belongsTo is the board's rule for which Project a session belongs to: the nearest one above where
// it ran.
func (s *srv) belongsTo(project string) transcripts.Belongs {
	return func(cwd string) bool { return s.cfg.Projects.Of(cwd) == project }
}

// PastList is the past Claude sessions of a Project, newest first.
type PastList struct {
	Past []transcripts.Past `json:"past"`
}

// pastSessions lists a Project's past sessions (?path=), leaving out any that is running.
func (s *srv) pastSessions(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	if s.cfg.Transcripts == nil {
		writeErr(w, http.StatusServiceUnavailable, "Past sessions are not set up in this Console.")
		return
	}
	p, err := s.cfg.Projects.Find(r.URL.Query().Get("path"))
	if err != nil {
		writeList(w, projects.List{}, err)
		return
	}
	all, err := s.cfg.Transcripts.List(p.ID, s.belongsTo(p.ID))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Past sessions could not be read: "+err.Error())
		return
	}
	out := PastList{Past: []transcripts.Past{}}
	for _, x := range all {
		if !s.cfg.Sessions.Running(x.ID) {
			out.Past = append(out.Past, x)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// resumeSession reads {"path": "...", "id": "..."} and resumes that past session of the Project, in
// the folder it ran in, which the Console reads from its transcript.
func (s *srv) resumeSession(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	var body struct {
		Path string `json:"path"`
		ID   string `json:"id"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "The request is not valid JSON: "+err.Error())
		return
	}
	p, err := s.cfg.Projects.Find(body.Path)
	if err != nil {
		writeList(w, projects.List{}, err)
		return
	}
	var past transcripts.Past
	ok := s.cfg.Transcripts != nil && transcripts.IsID(body.ID)
	if ok {
		past, ok = s.cfg.Transcripts.Find(p.ID, body.ID, s.belongsTo(p.ID))
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "No transcript of this session is left in "+p.Path+", so it cannot be resumed.")
		return
	}
	x, err := s.cfg.Sessions.Resume(r.Context(), p.ID, past.ID, past.Cwd, past.Worktree, sessions.Size{Cols: body.Cols, Rows: body.Rows})
	if errors.Is(err, sessions.ErrRunning) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, "The Claude session could not be resumed. "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, SessionList{Sessions: s.cfg.Sessions.List(), Session: &x})
}

// sessionScrollback gives a running Console session's history as plain text and its width
// ({"text": …, "cols": N}).
func (s *srv) sessionScrollback(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	sb, ok, err := s.cfg.Sessions.History(r.Context(), r.PathValue("id"))
	switch {
	case !ok:
		writeErr(w, http.StatusNotFound, "This Claude session has ended.")
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "This session's history could not be read: "+err.Error())
	default:
		writeJSON(w, http.StatusOK, sb)
	}
}

// UploadMax is the largest file a session takes from the page: a phone's photo or screen recording.
const UploadMax = 25 << 20

var (
	uploadPath = regexp.MustCompile(`^/api/sessions/[^/]+/upload$`)
	plainExt   = regexp.MustCompile(`^\.[a-z0-9]{1,8}$`)
)

// pictureExt names a picture sent without a plain extension from what it is (a gallery item on the
// phone may have none), so Claude, which tells a picture by its extension, sees it as one.
var pictureExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

func isUpload(p string) bool { return uploadPath.MatchString(p) }

// sessionUpload keeps the request's body as a file in the session's uploads folder (which the session
// was started with --add-dir on) and replies with its path. The Console makes the name; of the name
// the page sends (?name=) it keeps only a plain extension, so Claude can tell a picture by it, and
// names a picture sent without one from its first bytes.
func (s *srv) sessionUpload(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	x, ok := s.cfg.Sessions.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "This Claude session has ended.")
		return
	}
	dir := s.cfg.Sessions.UploadDir(x.ID)
	if dir == "" {
		writeErr(w, http.StatusServiceUnavailable, "Uploads are not set up in this Console.")
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, "The uploads folder could not be made: "+err.Error())
		return
	}
	body := http.MaxBytesReader(w, r.Body, UploadMax)
	head := make([]byte, 512)
	n, err := io.ReadFull(body, head)
	if err != nil && err != io.EOF && !errors.Is(err, io.ErrUnexpectedEOF) {
		writeErr(w, http.StatusBadRequest, "The file did not arrive whole: "+err.Error())
		return
	}
	head = head[:n]
	ext := strings.ToLower(path.Ext(r.URL.Query().Get("name")))
	if !plainExt.MatchString(ext) {
		ext = pictureExt[http.DetectContentType(head)]
	}
	var f *os.File
	for range 10 {
		var b [2]byte
		_, _ = rand.Read(b[:])
		name := fmt.Sprintf("%s-%x%s", time.Now().Format("20060102-150405"), b, ext)
		f, err = os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "The file could not be kept: "+err.Error())
		return
	}
	_, err = f.Write(head)
	if err == nil {
		_, err = io.Copy(f, body)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		if _, big := errors.AsType[*http.MaxBytesError](err); big {
			writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("This file is larger than %d MB, the most the Console takes.", UploadMax>>20))
			return
		}
		writeErr(w, http.StatusBadRequest, "The file did not arrive whole: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": f.Name()})
}

// sessionTerminal attaches a WebSocket to a running session's tmux session.
func (s *srv) sessionTerminal(w http.ResponseWriter, r *http.Request) {
	if !s.sessionsReady(w) {
		return
	}
	// Before anything with an effect: the caller is known by its device, not by a cookie, so another
	// site open in the Phone's browser is the Phone here. Accept checks the Origin again.
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "A terminal opens only from the Console's own page.")
		return
	}
	id := r.PathValue("id")
	tmux := s.cfg.Programs[hostprog.Tmux]
	if x, ok := s.cfg.Sessions.Get(id); ok {
		terminal.Attach(w, r, tmux, "", x.Tmux, nil, nil)
		return
	}
	// Not one the Console runs: a session started in tmux elsewhere opens through a view. The view's
	// watcher lives as long as the request's context, which a hijacked connection keeps until the
	// handler returns. Only a WebSocket handshake opens one: a page's plain GET carries no Origin,
	// but it cannot set these headers.
	if r.Method != http.MethodGet || !hasToken(r.Header, "Connection", "upgrade") || !hasToken(r.Header, "Upgrade", "websocket") {
		writeErr(w, http.StatusUpgradeRequired, "A terminal opens only over a WebSocket.")
		return
	}
	v, left, err := s.cfg.Sessions.OpenView(r.Context(), id)
	switch {
	case errors.Is(err, sessions.ErrEnded):
		writeErr(w, http.StatusNotFound, "This Claude session has ended.")
		return
	case errors.Is(err, sessions.ErrRefused):
		writeErr(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		log.Printf("server: open a view: %v", err) // tmux's own words and socket paths stay on the Host
		writeErr(w, http.StatusInternalServerError, "The Claude session could not be opened.")
		return
	}
	defer func() { // the one close for this open, whatever happens to the connection
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancel()
		s.cfg.Sessions.CloseView(ctx, v)
	}()
	terminal.Attach(w, r, tmux, v.Server, v.Name, left, func() terminal.End {
		select {
		case <-left:
			return viewEnd(v.Ended())
		default:
		}
		// tmux ended the attach without the Console closing the view: tmux removed it with Claude's
		// window (closed, or emptied as Claude's pane joined another), or someone killed it. Claude's
		// pane says which.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		if here, why := s.cfg.Sessions.ViewWent(ctx, v); here {
			return terminal.End{Code: websocket.StatusTryAgainLater, Reason: why}
		}
		return terminal.End{Code: terminal.Ended, Reason: "session ended"}
	})
}

// viewEnd is how a terminal on a view closes once the view was closed under it. Claude gone is a
// session that ended (4000). Another pane in Claude's place closes for the page to try again: a new
// open is judged afresh, and refused while it lasts. Console off says so (4001): Claude runs on in
// the owner's tmux.
func viewEnd(e sessions.ViewEnd) terminal.End {
	switch e {
	case sessions.NotClaudeOnly:
		return terminal.End{Code: websocket.StatusTryAgainLater, Reason: e.String()}
	case sessions.ConsoleOff:
		return terminal.End{Code: terminal.Off, Reason: e.String()}
	}
	return terminal.End{Code: terminal.Ended, Reason: "session ended"}
}

// sameOrigin is the rule coder/websocket's Accept applies by default: no Origin, or one whose host is
// the request's Host.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(r.Host, u.Host)
}

// hasToken reports whether the header name lists token.
func hasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// hostHealth answers with the Host as last read; before the first reading it says it is not ready.
func (s *srv) hostHealth(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Health == nil {
		writeErr(w, http.StatusInternalServerError, "Host health is not set up in this Console.")
		return
	}
	writeJSON(w, http.StatusOK, s.cfg.Health.Snapshot())
}
