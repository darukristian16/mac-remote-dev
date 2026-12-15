// Package projects is the Projects list: every git repo directly under ~/dev/projects, plus folders
// the owner added, minus the ones they hid, the pinned ones first. A Project is identified by its
// canonical absolute path (symlinks resolved). Added, hidden and pinned Projects live in the central
// config, never in a Project.
package projects

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/darukristian16/mac-remote-dev/internal/config"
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
	// Pinned is true for a Project the owner pinned: Pinned projects list first.
	Pinned bool `json:"pinned"`
	// Git is true for a git repo (a folder or a worktree), the only kind that can spawn worktrees.
	Git bool `json:"git"`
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

// Find returns one Project, hidden ones included.
func (s *Service) Find(id string) (Project, error) {
	f, err := s.store.Get()
	if err != nil {
		return Project{}, err
	}
	p, ok := s.all(f)[id]
	if !ok {
		return Project{}, reason(404, "%s is not a Project.", s.display(id))
	}
	return p, nil
}

// Store is the central config the Projects, and the Quick commands, are kept in.
func (s *Service) Store() *config.Store { return s.store }

// Home is the owner's home folder (~), canonical.
func (s *Service) Home() string { return s.home }

// Of is the Project a folder belongs to: the nearest Project at or above dir (up to ~), else dir
// itself. The Sessions board and past sessions use it for sessions started in a folder of a Project.
func (s *Service) Of(dir string) string {
	p := filepath.Clean(dir)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	for d := p; ; d = filepath.Dir(d) {
		if x, err := s.Find(d); err == nil {
			return x.ID
		}
		if d == s.home || d == filepath.Dir(d) {
			return p
		}
	}
}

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

// Pin makes a Project list first. Pinning one that is pinned changes nothing; a hidden one keeps
// its pin for when it is shown.
func (s *Service) Pin(id string) (List, error) {
	f, err := s.store.Get()
	if err != nil {
		return List{}, err
	}
	if _, ok := s.all(f)[id]; !ok {
		return List{}, reason(404, "%s is not a Project.", s.display(id))
	}
	f, err = s.store.Update(func(f *config.File) error {
		if !slices.Contains(f.Projects.Pinned, id) {
			f.Projects.Pinned = append(f.Projects.Pinned, id)
		}
		return nil
	})
	if err != nil {
		return List{}, err
	}
	return s.list(f, ""), nil
}

// Unpin takes a Project out of the pinned ones.
func (s *Service) Unpin(id string) (List, error) {
	f, err := s.store.Get()
	if err != nil {
		return List{}, err
	}
	if _, ok := s.all(f)[id]; !ok {
		return List{}, reason(404, "%s is not a Project.", s.display(id))
	}
	if !slices.Contains(f.Projects.Pinned, id) {
		return List{}, reason(404, "%s is not pinned.", s.display(id))
	}
	f, err = s.store.Update(func(f *config.File) error {
		f.Projects.Pinned = remove(f.Projects.Pinned, id)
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
	return all
}

func (s *Service) list(f config.File, q string) List {
	all := s.all(f)
	q = strings.ToLower(strings.TrimSpace(q))
	l := List{Projects: []Project{}, Hidden: []Project{}}
	for id, p := range all {
		p.Pinned = slices.Contains(f.Projects.Pinned, id)
		switch {
		case slices.Contains(f.Projects.Hidden, id):
			l.Hidden = append(l.Hidden, p)
		case matches(p, q):
			l.Projects = append(l.Projects, p)
		}
	}
	byName(l.Projects)
	// Pinned first, each group by name (a stable sort keeps byName's order inside them).
	sort.SliceStable(l.Projects, func(i, j int) bool { return l.Projects[i].Pinned && !l.Projects[j].Pinned })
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
