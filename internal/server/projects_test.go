package server_test

import (
	"bytes"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

type project struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Added  bool   `json:"added"`
	Pinned bool   `json:"pinned"`
}

type list struct {
	Projects []project `json:"projects"`
	Hidden   []project `json:"hidden"`
	Error    string    `json:"error"`
}

func (l list) names() []string {
	out := []string{}
	for _, p := range l.Projects {
		out = append(out, p.Name)
	}
	return out
}

func (l list) hiddenNames() []string {
	out := []string{}
	for _, p := range l.Hidden {
		out = append(out, p.Name)
	}
	return out
}

func (l list) find(name string) project {
	for _, p := range append(l.Projects, l.Hidden...) {
		if p.Name == name {
			return p
		}
	}
	return project{}
}

// mkdir makes folders under root; a name ending in /.git makes a repo, "/.git=file" a worktree.
func mkdir(t *testing.T, root string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if dir, ok := strings.CutSuffix(p, "/.git=file"); ok {
			must(t, os.MkdirAll(filepath.Join(root, dir), 0o755))
			must(t, os.WriteFile(filepath.Join(root, dir, ".git"), []byte("gitdir: /elsewhere\n"), 0o644))
			continue
		}
		must(t, os.MkdirAll(filepath.Join(root, p), 0o755))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func getList(t *testing.T, c *testkit.Console, path string) list {
	t.Helper()
	var l list
	res := c.Get(t, testkit.Phone, path)
	testkit.JSON(t, res, &l)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, res.StatusCode, l.Error)
	}
	return l
}

func post(t *testing.T, c *testkit.Console, path, p string) (int, list) {
	t.Helper()
	var l list
	res := c.Post(t, testkit.Phone, path, map[string]string{"path": p})
	testkit.JSON(t, res, &l)
	return res.StatusCode, l
}

func postOK(t *testing.T, c *testkit.Console, path, p string) list {
	t.Helper()
	code, l := post(t, c, path, p)
	if code != http.StatusOK {
		t.Fatalf("POST %s %q: %d %s", path, p, code, l.Error)
	}
	return l
}

func TestReposUnderDevProjectsAreListedWithoutConfiguration(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dev/projects/beta/.git", "dev/projects/Alpha/.git", "dev/projects/wt/.git=file",
		"dev/projects/not-a-repo/src", "dev/projects/deep/nested/.git", "elsewhere/gamma/.git")
	must(t, os.WriteFile(filepath.Join(c.Home, "dev/projects/notes.txt"), nil, 0o644))
	must(t, os.Symlink(filepath.Join(c.Home, "elsewhere/gamma"), filepath.Join(c.Home, "dev/projects/gamma-link")))

	l := getList(t, c, "/api/projects")
	if want := []string{"Alpha", "beta", "gamma-link", "wt"}; !reflect.DeepEqual(l.names(), want) {
		t.Fatalf("names %v, want %v", l.names(), want)
	}
	if p := l.find("beta"); p.Path != "~/dev/projects/beta" || !filepath.IsAbs(p.ID) || p.Added {
		t.Errorf("beta: %+v", p)
	}
	if p := l.find("gamma-link"); p.Path != "~/dev/projects/gamma-link" || !strings.HasSuffix(p.ID, "/elsewhere/gamma") {
		t.Errorf("symlinked repo: %+v", p)
	}

	// A new repo appears on the next read.
	mkdir(t, c.Home, "dev/projects/fresh/.git")
	if l := getList(t, c, "/api/projects"); !reflect.DeepEqual(l.names(), []string{"Alpha", "beta", "fresh", "gamma-link", "wt"}) {
		t.Fatalf("after a new repo: %v", l.names())
	}
}

func TestNoProjectsFolderIsAnEmptyList(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	l := getList(t, c, "/api/projects")
	if l.Projects == nil || len(l.Projects) != 0 || l.Hidden == nil {
		t.Fatalf("got %+v", l)
	}
}

func TestSearchFiltersByNameIgnoringCase(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dev/projects/odoo-dev/.git", "dev/projects/Odoo-POS/.git", "dev/projects/hariku/.git")
	for q, want := range map[string][]string{
		"odoo": {"odoo-dev", "Odoo-POS"}, "  POS ": {"Odoo-POS"}, "": {"hariku", "odoo-dev", "Odoo-POS"},
		"zzz": {}, "projects": {}, // the path is not searched
	} {
		if got := getList(t, c, "/api/projects?q="+strings.ReplaceAll(q, " ", "%20")).names(); !reflect.DeepEqual(got, want) {
			t.Errorf("q=%q: %v, want %v", q, got, want)
		}
	}
}

func TestAddAnyFolderUnderHomeIncludingHome(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dev/projects/repo/.git", "scratch/sub")

	l := postOK(t, c, "/api/projects", "~/scratch/sub")
	if p := l.find("sub"); p.Path != "~/scratch/sub" || !p.Added {
		t.Fatalf("added: %+v", l)
	}
	l = postOK(t, c, "/api/projects", "~")
	if p := l.find("~"); p.Path != "~" || !p.Added {
		t.Fatalf("~: %+v", l)
	}
	// Absolute paths and a trailing slash name the same folder; adding twice keeps one.
	postOK(t, c, "/api/projects", filepath.Join(c.Home, "scratch/sub")+"/")
	// Adding a discovered repo changes nothing.
	l = postOK(t, c, "/api/projects", "~/dev/projects/repo")
	if want := []string{"repo", "sub", "~"}; !reflect.DeepEqual(l.names(), want) {
		t.Fatalf("names %v, want %v", l.names(), want)
	}
}

func TestAddRefusesWhatCannotBeAProject(t *testing.T) {
	outside := t.TempDir()
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dir")
	must(t, os.WriteFile(filepath.Join(c.Home, "file.txt"), nil, 0o644))
	must(t, os.Symlink(outside, filepath.Join(c.Home, "escape")))
	mkdir(t, filepath.Dir(c.Home), filepath.Base(c.Home)+"-sibling") // shares the home folder's prefix

	for in, want := range map[string]string{
		"":                  "Type the folder's path",
		"~/missing":         "~/missing does not exist.",
		"~/file.txt":        "is a file, not a folder.",
		"~/escape":          "is outside ~.",
		outside:             "is outside ~.",
		c.Home + "-sibling": "is outside ~.",
		"~/dir/../../":      "is outside ~.",
		"relative/dir":      "Start the path with ~/ or /",
	} {
		code, l := post(t, c, "/api/projects", in)
		if code != http.StatusBadRequest || !strings.Contains(l.Error, want) {
			t.Errorf("%q: %d %q, want 400 containing %q", in, code, l.Error, want)
		}
	}
	if l := getList(t, c, "/api/projects"); len(l.Projects) != 0 {
		t.Fatalf("nothing should have been added: %v", l.names())
	}
}

func TestHideAndShow(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dev/projects/keep/.git", "dev/projects/noise/.git", "scratch")
	postOK(t, c, "/api/projects", "~/scratch")
	l := getList(t, c, "/api/projects")

	l = postOK(t, c, "/api/projects/hide", l.find("noise").ID)
	l = postOK(t, c, "/api/projects/hide", l.find("scratch").ID)
	if !reflect.DeepEqual(l.names(), []string{"keep"}) || !reflect.DeepEqual(l.hiddenNames(), []string{"noise", "scratch"}) {
		t.Fatalf("after hide: %v hidden %v", l.names(), l.hiddenNames())
	}
	// Hidden ones are not in search results either.
	if got := getList(t, c, "/api/projects?q=noise").names(); len(got) != 0 {
		t.Errorf("search found a hidden Project: %v", got)
	}
	l = postOK(t, c, "/api/projects/show", l.find("noise").ID)
	if !reflect.DeepEqual(l.names(), []string{"keep", "noise"}) || !reflect.DeepEqual(l.hiddenNames(), []string{"scratch"}) {
		t.Fatalf("after show: %v hidden %v", l.names(), l.hiddenNames())
	}
	// Adding a hidden folder shows it again.
	l = postOK(t, c, "/api/projects", "~/scratch")
	if len(l.Hidden) != 0 || len(l.Projects) != 3 {
		t.Fatalf("after re-add: %v hidden %v", l.names(), l.hiddenNames())
	}

	if code, e := post(t, c, "/api/projects/hide", filepath.Join(c.Home, "nope")); code != 404 || !strings.Contains(e.Error, "~/nope is not a Project.") {
		t.Errorf("hide unknown: %d %q", code, e.Error)
	}
	if code, e := post(t, c, "/api/projects/show", l.find("keep").ID); code != 404 || !strings.Contains(e.Error, "is not hidden.") {
		t.Errorf("show visible: %d %q", code, e.Error)
	}
}

func TestAddedAndHiddenSurviveARestart(t *testing.T) {
	c1 := testkit.Start(t, testkit.Options{})
	mkdir(t, c1.Home, "dev/projects/a/.git", "dev/projects/b/.git", "x")
	postOK(t, c1, "/api/projects", "~/x")
	postOK(t, c1, "/api/projects/hide", getList(t, c1, "/api/projects").find("b").ID)

	c2 := testkit.Start(t, testkit.Options{Home: c1.Home, Config: c1.Config})
	l := getList(t, c2, "/api/projects")
	if !reflect.DeepEqual(l.names(), []string{"a", "x"}) || !reflect.DeepEqual(l.hiddenNames(), []string{"b"}) {
		t.Fatalf("after restart: %v hidden %v", l.names(), l.hiddenNames())
	}
}

func TestAddedFolderThatVanishesIsLeftOutButKept(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "tmpwork")
	postOK(t, c, "/api/projects", "~/tmpwork")
	must(t, os.Rename(filepath.Join(c.Home, "tmpwork"), filepath.Join(c.Home, "moved")))
	if l := getList(t, c, "/api/projects"); len(l.Projects) != 0 {
		t.Fatalf("vanished folder listed: %v", l.names())
	}
	must(t, os.Rename(filepath.Join(c.Home, "moved"), filepath.Join(c.Home, "tmpwork")))
	if l := getList(t, c, "/api/projects"); !reflect.DeepEqual(l.names(), []string{"tmpwork"}) {
		t.Fatalf("returned folder not listed: %v", l.names())
	}
}

// The config is written atomically to its own file, and nothing is ever written inside a Project.
func TestConfigIsWrittenAtomicallyAndNeverInsideAProject(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dev/projects/a/.git", "dev/projects/b/.git", "x")
	must(t, os.WriteFile(filepath.Join(c.Home, "dev/projects/a/README.md"), []byte("# a\n"), 0o644))
	before := snapshot(t, c.Home)

	postOK(t, c, "/api/projects", "~/x")
	postOK(t, c, "/api/projects", "~")
	postOK(t, c, "/api/projects/hide", getList(t, c, "/api/projects").find("a").ID)
	postOK(t, c, "/api/projects/show", getList(t, c, "/api/projects").find("a").ID)

	if after := snapshot(t, c.Home); !reflect.DeepEqual(before, after) {
		t.Fatalf("files under ~ changed:\nbefore %v\nafter  %v", before, after)
	}
	ents, err := os.ReadDir(filepath.Dir(c.Config))
	must(t, err)
	if len(ents) != 1 || ents[0].Name() != "config.json" {
		t.Fatalf("config folder holds %v; want only config.json (no temporary file left)", ents)
	}
	fi, err := os.Stat(c.Config)
	must(t, err)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("config mode %v, want 0600", fi.Mode().Perm())
	}
	b, err := os.ReadFile(c.Config)
	must(t, err)
	if !bytes.Contains(b, []byte(`"version": 3`)) {
		t.Errorf("config has no version: %s", b)
	}
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[p] = string(b)
		} else {
			out[p] = d.Type().String()
		}
		return nil
	}))
	return out
}

func TestUnreadableConfigIsReportedAndNeverOverwritten(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "config.json")
	must(t, os.WriteFile(conf, []byte("{not json"), 0o600))
	c := testkit.Start(t, testkit.Options{Config: conf})
	mkdir(t, c.Home, "x")

	var l list
	res := c.Get(t, testkit.Phone, "/api/projects")
	testkit.JSON(t, res, &l)
	if res.StatusCode != 500 || !strings.Contains(l.Error, "is not valid JSON") {
		t.Errorf("list: %d %q", res.StatusCode, l.Error)
	}
	if code, l := post(t, c, "/api/projects", "~/x"); code != 500 || !strings.Contains(l.Error, "fix or move it") {
		t.Errorf("add: %d %q", code, l.Error)
	}
	if b, _ := os.ReadFile(conf); string(b) != "{not json" {
		t.Fatalf("config was overwritten: %q", b)
	}
}

func TestChangesMustBeJSONFromTheConsolesOwnPage(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "x")
	send := func(ct, origin string) int {
		req, _ := http.NewRequest(http.MethodPost, c.URL+"/api/projects", strings.NewReader(`{"path":"~/x"}`))
		req.Header.Set(testkit.DeviceHeader, testkit.Phone)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		return res.StatusCode
	}
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x"} {
		if code := send(ct, ""); code != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: %d, want 415", ct, code)
		}
	}
	if code := send("application/json", "https://evil.example"); code != http.StatusForbidden {
		t.Errorf("foreign Origin: %d, want 403", code)
	}
	if code := send("application/json; charset=utf-8", c.URL); code != http.StatusOK {
		t.Errorf("own Origin: %d, want 200", code)
	}
	if l := getList(t, c, "/api/projects"); !reflect.DeepEqual(l.names(), []string{"x"}) {
		t.Fatalf("only the accepted change should apply: %v", l.names())
	}
}
