package server_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

func TestPinnedProjectsListFirstThenTheRestByName(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dev/projects/alpha/.git", "dev/projects/beta/.git", "dev/projects/Gamma/.git", "dev/projects/delta/.git")
	l := getList(t, c, "/api/projects")

	l = postOK(t, c, "/api/projects/pin", l.find("Gamma").ID)
	if want := []string{"Gamma", "alpha", "beta", "delta"}; !reflect.DeepEqual(l.names(), want) {
		t.Fatalf("after pinning Gamma: %v, want %v", l.names(), want)
	}
	l = postOK(t, c, "/api/projects/pin", l.find("delta").ID)
	l = postOK(t, c, "/api/projects/pin", l.find("delta").ID) // pinning again changes nothing
	if raw, err := os.ReadFile(c.Config); err != nil || strings.Count(string(raw), l.find("delta").ID) != 1 {
		t.Fatalf("delta pinned once, stored %d times (%v)", strings.Count(string(raw), l.find("delta").ID), err)
	}
	if want := []string{"delta", "Gamma", "alpha", "beta"}; !reflect.DeepEqual(l.names(), want) {
		t.Fatalf("pinned by name, then the rest: %v, want %v", l.names(), want)
	}
	if !l.find("delta").Pinned || !l.find("Gamma").Pinned || l.find("alpha").Pinned {
		t.Errorf("pinned flags: %+v", l.Projects)
	}

	// Search keeps the order: a pinned match first.
	if got := getList(t, c, "/api/projects?q=a").names(); !reflect.DeepEqual(got, []string{"delta", "Gamma", "alpha", "beta"}) {
		t.Errorf("search a: %v", got)
	}
	if got := getList(t, c, "/api/projects?q=lph").names(); !reflect.DeepEqual(got, []string{"alpha"}) {
		t.Errorf("search lph: %v", got)
	}

	l = postOK(t, c, "/api/projects/unpin", l.find("delta").ID)
	if want := []string{"Gamma", "alpha", "beta", "delta"}; !reflect.DeepEqual(l.names(), want) || l.find("delta").Pinned {
		t.Fatalf("after unpinning delta: %v, want %v", l.names(), want)
	}
}

func TestPinAndUnpinRefuseWhatIsNotThere(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dev/projects/a/.git")
	l := getList(t, c, "/api/projects")
	if code, e := post(t, c, "/api/projects/pin", filepath.Join(c.Home, "nope")); code != 404 || !strings.Contains(e.Error, "~/nope is not a Project.") {
		t.Errorf("pin unknown: %d %q", code, e.Error)
	}
	if code, e := post(t, c, "/api/projects/unpin", filepath.Join(c.Home, "nope")); code != 404 || !strings.Contains(e.Error, "~/nope is not a Project.") {
		t.Errorf("unpin unknown: %d %q", code, e.Error)
	}
	if code, e := post(t, c, "/api/projects/unpin", l.find("a").ID); code != 404 || !strings.Contains(e.Error, "is not pinned.") {
		t.Errorf("unpin one that is not pinned: %d %q", code, e.Error)
	}
}

// A pin is a flag on the Project: hiding a pinned Project takes it from the list, showing it puts
// it back where it was, pinned.
func TestAHiddenPinnedProjectIsPinnedAgainWhenShown(t *testing.T) {
	c := testkit.Start(t, testkit.Options{})
	mkdir(t, c.Home, "dev/projects/a/.git", "dev/projects/b/.git", "dev/projects/c/.git")
	l := getList(t, c, "/api/projects")
	l = postOK(t, c, "/api/projects/pin", l.find("c").ID)
	l = postOK(t, c, "/api/projects/hide", l.find("c").ID)
	if !reflect.DeepEqual(l.names(), []string{"a", "b"}) || !reflect.DeepEqual(l.hiddenNames(), []string{"c"}) {
		t.Fatalf("after hide: %v hidden %v", l.names(), l.hiddenNames())
	}
	l = postOK(t, c, "/api/projects/show", l.find("c").ID)
	if !reflect.DeepEqual(l.names(), []string{"c", "a", "b"}) || !l.find("c").Pinned {
		t.Fatalf("after show: %v", l.names())
	}
}

func TestPinsSurviveARestartAndAFolderThatComesBack(t *testing.T) {
	c1 := testkit.Start(t, testkit.Options{})
	mkdir(t, c1.Home, "dev/projects/a/.git", "dev/projects/b/.git", "work")
	postOK(t, c1, "/api/projects", "~/work")
	l := getList(t, c1, "/api/projects")
	postOK(t, c1, "/api/projects/pin", l.find("b").ID)
	postOK(t, c1, "/api/projects/pin", l.find("work").ID)

	c2 := testkit.Start(t, testkit.Options{Home: c1.Home, Config: c1.Config})
	l = getList(t, c2, "/api/projects")
	if want := []string{"b", "work", "a"}; !reflect.DeepEqual(l.names(), want) {
		t.Fatalf("after restart: %v, want %v", l.names(), want)
	}
}
