package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingFileIsEmptyAndFirstUpdateCreatesIt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "config.json")
	s := Open(p)
	f, err := s.Get()
	if err != nil || f.Version != Version || len(f.Projects.Added) != 0 {
		t.Fatalf("got %+v, %v", f, err)
	}
	if _, err := s.Update(func(f *File) error { f.Projects.Added = append(f.Projects.Added, "/a"); return nil }); err != nil {
		t.Fatal(err)
	}
	f, err = Open(p).Get()
	if err != nil || len(f.Projects.Added) != 1 || f.Projects.Added[0] != "/a" {
		t.Fatalf("reopened: %+v, %v", f, err)
	}
}

func TestFailedUpdateChangesNothing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	s := Open(p)
	want := errors.New("no")
	if _, err := s.Update(func(f *File) error { f.Projects.Hidden = []string{"/x"}; return want }); err != want {
		t.Fatalf("got %v", err)
	}
	if f, _ := s.Get(); len(f.Projects.Hidden) != 0 {
		t.Fatalf("memory changed: %+v", f)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file written: %v", err)
	}
}

func TestGetReturnsACopy(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "config.json"))
	s.Update(func(f *File) error { f.Projects.Added = []string{"/a"}; return nil })
	f, _ := s.Get()
	f.Projects.Added[0] = "/changed"
	if g, _ := s.Get(); g.Projects.Added[0] != "/a" {
		t.Fatal("Get exposed the stored slice")
	}
}

func TestNewerVersionIsRefused(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"version": 5}`), 0o600)
	if _, err := Open(p).Get(); err == nil || !strings.Contains(err.Error(), "newer than this Console") {
		t.Fatalf("got %v", err)
	}
}

func TestOlderFilesAreRead(t *testing.T) {
	for _, old := range []string{
		`{"version":1,"projects":{"added":["/a"],"hidden":[]}}`,
		`{"version":2,"projects":{"added":["/a"],"hidden":[],"spawn":{"/a":"worktree"}}}`, // Remote Control's spawn mode, no longer read
		`{"version":3,"projects":{"added":["/a"],"hidden":[],"pinned":[]}}`,
	} {
		p := filepath.Join(t.TempDir(), "config.json")
		os.WriteFile(p, []byte(old), 0o600)
		if _, err := Open(p).Update(func(f *File) error { return nil }); err != nil {
			t.Fatal(err)
		}
		f, err := Open(p).Get()
		if err != nil || f.Version != Version || len(f.Projects.Added) != 1 || f.Projects.Added[0] != "/a" {
			t.Fatalf("%s reopened: %+v, %v", old, f, err)
		}
	}
}

// Pins are written and read back, and an older Console (version 2), which does not know them and
// would drop them when it saved, refuses the file instead.
func TestPinnedAreKeptAndAnOlderConsoleRefusesThem(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if _, err := Open(p).Update(func(f *File) error { f.Projects.Pinned = []string{"/b", "/a"}; return nil }); err != nil {
		t.Fatal(err)
	}
	f, err := Open(p).Get()
	if err != nil || len(f.Projects.Pinned) != 2 || f.Projects.Pinned[0] != "/b" || f.Projects.Pinned[1] != "/a" {
		t.Fatalf("reopened: %+v, %v", f, err)
	}
	if f.Version <= 2 {
		t.Fatalf("version %d: an older Console would read this file and drop the pins", f.Version)
	}
	f.Projects.Pinned[0] = "/changed"
	if g, _ := Open(p).Get(); g.Projects.Pinned[0] != "/b" {
		t.Fatal("Get exposed the stored slice")
	}
	raw, _ := os.ReadFile(p)
	if !strings.Contains(string(raw), `"pinned"`) {
		t.Fatalf("file has no pinned list:\n%s", raw)
	}
}

func TestQuickCommandsSurviveAReopenAndAGetIsACopy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	s := Open(p)
	if _, err := s.Update(func(f *File) error {
		f.Quick["/p"] = []Quick{{ID: "aaaa1111", Name: "Test", Command: "make test"}, {ID: "bbbb2222", Name: "Deploy", Command: "./deploy", Confirm: true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, _ := s.Get()
	f.Quick["/p"][0].Name = "changed" // must not reach the store
	f.Quick["/q"] = []Quick{{ID: "cccc3333"}}
	g, err := Open(p).Get()
	if err != nil || len(g.Quick["/p"]) != 2 || g.Quick["/p"][0].Name != "Test" || !g.Quick["/p"][1].Confirm || len(g.Quick["/q"]) != 0 {
		t.Fatalf("reopened: %+v, %v", g, err)
	}
}

func TestAnOlderConfigWithoutQuickCommandsOpens(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"version":3,"projects":{"added":["/a"],"hidden":[],"pinned":[]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(p)
	f, err := s.Get()
	if err != nil || len(f.Projects.Added) != 1 {
		t.Fatalf("%+v, %v", f, err)
	}
	if _, err := s.Update(func(f *File) error { f.Quick["/a"] = []Quick{{ID: "x", Name: "n", Command: "c"}}; return nil }); err != nil {
		t.Fatal(err)
	}
}
