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
	os.WriteFile(p, []byte(`{"version": 3}`), 0o600)
	if _, err := Open(p).Get(); err == nil || !strings.Contains(err.Error(), "newer than this Console") {
		t.Fatalf("got %v", err)
	}
}

func TestVersion1FileIsReadAndSpawnIsKept(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"version":1,"projects":{"added":["/a"],"hidden":[]}}`), 0o600)
	s := Open(p)
	if _, err := s.Update(func(f *File) error {
		if f.Projects.Spawn == nil {
			f.Projects.Spawn = map[string]string{}
		}
		f.Projects.Spawn["/a"] = "worktree"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, err := Open(p).Get()
	if err != nil || f.Version != 2 || f.Projects.Spawn["/a"] != "worktree" || f.Projects.Added[0] != "/a" {
		t.Fatalf("reopened: %+v, %v", f, err)
	}
	g, _ := s.Get()
	g.Projects.Spawn["/a"] = "changed"
	if h, _ := s.Get(); h.Projects.Spawn["/a"] != "worktree" {
		t.Fatal("Get exposed the stored map")
	}
}
