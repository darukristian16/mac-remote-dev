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

func TestOlderFilesAreRead(t *testing.T) {
	for _, old := range []string{
		`{"version":1,"projects":{"added":["/a"],"hidden":[]}}`,
		`{"version":2,"projects":{"added":["/a"],"hidden":[],"spawn":{"/a":"worktree"}}}`, // Remote Control's spawn mode, no longer read
	} {
		p := filepath.Join(t.TempDir(), "config.json")
		os.WriteFile(p, []byte(old), 0o600)
		if _, err := Open(p).Update(func(f *File) error { return nil }); err != nil {
			t.Fatal(err)
		}
		f, err := Open(p).Get()
		if err != nil || f.Version != 2 || len(f.Projects.Added) != 1 || f.Projects.Added[0] != "/a" {
			t.Fatalf("%s reopened: %+v, %v", old, f, err)
		}
	}
}
