// Package projects is the Projects list: every git repo directly under ~/dev/projects, plus folders
// the owner added, minus the ones they hid. A Project is identified by its canonical absolute path
// (symlinks resolved). Added and hidden Projects live in the central config, never in a Project.
package projects

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/darukristian16/mac-remote-dev/internal/config"
	"github.com/darukristian16/mac-remote-dev/internal/remote"
)

// Project is one row of the list.
type Project struct {
	// ID is the canonical absolute path; the API takes it back as "path".
	ID string `json:"id"`
	// Name is the folder's name, or "~" for the home folder itself.
	Name string `json:"name"`
	// Path is where it is, as the owner writes it: ~/dev/projects/name.
	Path string `json:"path"`
	// Added is true for a folder the owner added rather than a discovered repo.
	Added bool `json:"added"`
	// Git is true for a git repo (a folder or a worktree), the only kind that can spawn worktrees.
	Git bool `json:"git"`
	// Spawn is where Remote Control starts new Claude sessions: same-dir or worktree.
	Spawn string `json:"spawn"`
	// RC is the Project's Remote Control.
	RC remote.Status `json:"rc"`
}

// List is the reply of every Projects endpoint.
type List struct {
	Projects []Project `json:"projects"`
	Hidden   []Project `json:"hidden"`
}

// Reason is an error the owner can act on (a 4xx): the message is shown as is.
type Reason struct {
	Code int
	Msg  string
}

func (r *Reason) Error() string { return r.Msg }

func reason(code int, format string, a ...any) error {
	return &Reason{Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Service lists and changes Projects.
type Service struct {
	home  string // canonical
	dir   string // canonical home/dev/projects, or home/dev/projects if it does not exist
	store *config.Store
	rc    *remote.Supervisor // nil: every Remote Control shows as stopped
}

// New returns the Projects list for the given home folder, storing changes in store.
func New(home string, store *config.Store) (*Service, error) {
	h, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, fmt.Errorf("home folder %s: %w", home, err)
	}
	dir := filepath.Join(h, "dev", "projects")
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	return &Service{home: h, dir: dir, store: store}, nil
}

// SetRemote connects the Remote Control supervisor; done once, before serving.
func (s *Service) SetRemote(rc *remote.Supervisor) { s.rc = rc }

// StartRemote starts a Project's Remote Control in its spawn mode.
func (s *Service) StartRemote(ctx context.Context, id string) (List, error) {
	return s.withRemote(id, func(p Project) error {
		if err := s.rc.Start(ctx, p.ID, p.Spawn); err != nil {
			return fmt.Errorf("Remote Control for %s could not start: %w", p.Name, err)
		}
		return nil
	})
}

// StopRemote stops a Project's Remote Control, or clears its failure.
func (s *Service) StopRemote(ctx context.Context, id string) (List, error) {
	return s.withRemote(id, func(p Project) error {
		if err := s.rc.Stop(ctx, p.ID); err != nil {
			return fmt.Errorf("Remote Control for %s could not stop: %w", p.Name, err)
		}
		return nil
	})
}

// SetSpawn chooses where a Project's new Claude sessions start. It applies the next time Remote
// Control starts: a running one is left alone, since restarting it would end its sessions.
func (s *Service) SetSpawn(id, mode string) (List, error) {
	if mode != remote.SameDir && mode != remote.Worktree {
		return List{}, reason(400, "Choose same-dir or worktree.")
	}
	f, err := s.store.Get()
	if err != nil {
		return List{}, err
	}
	p, ok := s.all(f)[id]
	if !ok {
		return List{}, reason(404, "%s is not a Project.", s.display(id))
	}
	if mode == remote.Worktree && !p.Git {
		return List{}, reason(400, "%s is not a git repo, so it cannot start sessions in a new worktree.", p.Path)
	}
	f, err = s.store.Update(func(f *config.File) error {
		if f.Projects.Spawn == nil {
			f.Projects.Spawn = map[string]string{}
		}
		if mode == remote.SameDir {
			delete(f.Projects.Spawn, id)
		} else {
			f.Projects.Spawn[id] = mode
		}
		return nil
	})
	if err != nil {
		return List{}, err
	}
	return s.list(f, ""), nil
}

func (s *Service) withRemote(id string, do func(Project) error) (List, error) {
	if s.rc == nil {
		return List{}, reason(503, "Remote Control is not set up in this Console.")
	}
	f, err := s.store.Get()
	if err != nil {
		return List{}, err
	}
	p, ok := s.all(f)[id]
	if !ok {
		return List{}, reason(404, "%s is not a Project.", s.display(id))
	}
	if err := do(p); err != nil {
		return List{}, err
	}
	return s.list(f, ""), nil
}

// Home is the owner's home folder (~), canonical.
func (s *Service) Home() string { return s.home }

// Dir is the folder whose repos are listed automatically.
func (s *Service) Dir() string { return s.dir }

// InProjectsDir reports whether path (which need not exist yet) is inside the folder of discovered
// repos. The Console refuses to keep its config there.
func (s *Service) InProjectsDir(path string) bool {
	return within(canonicalLoose(path), s.dir)
}

// List returns the Projects whose name contains q (case ignored), and every hidden one.
func (s *Service) List(q string) (List, error) {
	f, err := s.store.Get()
	if err != nil {
		return List{}, err
	}
	return s.list(f, q), nil
}

// Add makes a folder under ~ (or ~ itself) a Project; a hidden one is shown again.
func (s *Service) Add(input string) (List, error) {
	p, err := s.resolve(input)
	if err != nil {
		return List{}, err
	}
	discovered := s.discover()
	f, err := s.store.Update(func(f *config.File) error {
		f.Projects.Hidden = remove(f.Projects.Hidden, p)
		if _, ok := discovered[p]; !ok && !slices.Contains(f.Projects.Added, p) {
			f.Projects.Added = append(f.Projects.Added, p)
		}
		return nil
	})
	if err != nil {
		return List{}, err
	}
	return s.list(f, ""), nil
}

// Hide removes a Project from the list until it is shown again.
func (s *Service) Hide(id string) (List, error) {
	f, err := s.store.Get()
	if err != nil {
		return List{}, err
	}
	all := s.all(f)
	if _, ok := all[id]; !ok {
		return List{}, reason(404, "%s is not a Project.", s.display(id))
	}
	f, err = s.store.Update(func(f *config.File) error {
		if !slices.Contains(f.Projects.Hidden, id) {
			f.Projects.Hidden = append(f.Projects.Hidden, id)
		}
		return nil
	})
	if err != nil {
		return List{}, err
	}
	return s.list(f, ""), nil
}

// Show puts a hidden Project back in the list.
func (s *Service) Show(id string) (List, error) {
	f, err := s.store.Get()
	if err != nil {
		return List{}, err
	}
	if !slices.Contains(f.Projects.Hidden, id) {
		return List{}, reason(404, "%s is not hidden.", s.display(id))
	}
	f, err = s.store.Update(func(f *config.File) error {
		f.Projects.Hidden = remove(f.Projects.Hidden, id)
		return nil
	})
	if err != nil {
		return List{}, err
	}
	return s.list(f, ""), nil
}

// ---- internals ----------------------------------------------------------------------------------

// discover returns the git repos directly under the projects folder, by canonical path, with the
// path the owner sees. A missing folder is an empty list.
func (s *Service) discover() map[string]Project {
	out := map[string]Project{}
	ents, err := os.ReadDir(s.dir)
	if err != nil {
		return out
	}
	for _, e := range ents {
		full := filepath.Join(s.dir, e.Name())
		if fi, err := os.Stat(full); err != nil || !fi.IsDir() { // follows symlinks
			continue
		}
		if _, err := os.Stat(filepath.Join(full, ".git")); err != nil { // a folder, or a worktree's file
			continue
		}
		id, err := filepath.EvalSymlinks(full)
		if err != nil {
			continue
		}
		out[id] = Project{ID: id, Name: e.Name(), Path: s.display(full), Git: true}
	}
	return out
}

// all is every Project before hiding: discovered repos, then added folders that still exist.
func (s *Service) all(f config.File) map[string]Project {
	all := s.discover()
	for _, id := range f.Projects.Added {
		if _, ok := all[id]; ok {
			continue
		}
		if fi, err := os.Stat(id); err != nil || !fi.IsDir() {
			continue // gone for now; kept in the config in case it comes back
		}
		name := filepath.Base(id)
		if id == s.home {
			name = "~"
		}
		_, gerr := os.Stat(filepath.Join(id, ".git"))
		all[id] = Project{ID: id, Name: name, Path: s.display(id), Added: true, Git: gerr == nil}
	}
	for id, p := range all {
		p.Spawn = remote.SameDir
		if f.Projects.Spawn[id] == remote.Worktree && p.Git {
			p.Spawn = remote.Worktree
		}
		p.RC = remote.Status{State: remote.Stopped}
		if s.rc != nil {
			p.RC = s.rc.Status(id)
		}
		all[id] = p
	}
	return all
}

func (s *Service) list(f config.File, q string) List {
	all := s.all(f)
	q = strings.ToLower(strings.TrimSpace(q))
	l := List{Projects: []Project{}, Hidden: []Project{}}
	for id, p := range all {
		switch {
		case slices.Contains(f.Projects.Hidden, id):
			l.Hidden = append(l.Hidden, p)
		case matches(p, q):
			l.Projects = append(l.Projects, p)
		}
	}
	byName(l.Projects)
	byName(l.Hidden)
	return l
}

// matches is the search rule; web/src/projects.tsx applies the same one to the list it has.
func matches(p Project, q string) bool {
	return q == "" || strings.Contains(strings.ToLower(p.Name), q)
}

func byName(ps []Project) {
	sort.Slice(ps, func(i, j int) bool {
		a, b := strings.ToLower(ps[i].Name), strings.ToLower(ps[j].Name)
		if a != b {
			return a < b
		}
		return ps[i].ID < ps[j].ID
	})
}

// resolve turns what the owner typed (~, ~/x or an absolute path) into a canonical folder under ~.
func (s *Service) resolve(input string) (string, error) {
	in := strings.TrimSpace(input)
	if in == "" {
		return "", reason(400, "Type the folder's path, such as ~/scratch.")
	}
	p := in
	switch {
	case p == "~":
		p = s.home
	case strings.HasPrefix(p, "~/"):
		p = filepath.Join(s.home, p[2:])
	case filepath.IsAbs(p):
	default:
		return "", reason(400, "Start the path with ~/ or /, such as ~/scratch.")
	}
	c, err := filepath.EvalSymlinks(filepath.Clean(p))
	if errors.Is(err, os.ErrNotExist) {
		return "", reason(400, "%s does not exist.", in)
	}
	if err != nil {
		return "", reason(400, "%s cannot be opened: %v", in, err)
	}
	if !within(c, s.home) {
		return "", reason(400, "%s is outside ~. Only folders under ~, or ~ itself, can be Projects.", in)
	}
	fi, err := os.Stat(c)
	if err != nil {
		return "", reason(400, "%s cannot be opened: %v", in, err)
	}
	if !fi.IsDir() {
		return "", reason(400, "%s is a file, not a folder.", in)
	}
	return c, nil
}

// display writes a path under ~ the way the owner does.
func (s *Service) display(p string) string {
	if p == s.home {
		return "~"
	}
	if rel, ok := strings.CutPrefix(p, s.home+string(filepath.Separator)); ok {
		return "~/" + rel
	}
	if c := canonicalLoose(p); c != p {
		return s.display(c)
	}
	return p
}

// within reports whether p is root or inside it. Both must be clean; it never matches /a/bc for /a/b.
func within(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
}

// canonicalLoose resolves symlinks of the longest part of path that exists.
func canonicalLoose(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	rest := ""
	for cur := abs; ; cur = filepath.Dir(cur) {
		if c, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(c, rest)
		}
		if cur == filepath.Dir(cur) {
			return abs
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}

func remove(xs []string, x string) []string {
	return slices.DeleteFunc(xs, func(v string) bool { return v == x })
}
