package server_test

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/darukristian16/mac-remote-dev/internal/server"
	"github.com/darukristian16/mac-remote-dev/internal/testkit"
)

type uploadReply struct{ Path, Error string }

// upload sends body as a file named name to a session, the way the page does.
func upload(t *testing.T, c *testkit.Console, id, name, contentType string, body []byte, header ...string) (int, uploadReply) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, c.URL+"/api/sessions/"+id+"/upload?name="+url.QueryEscape(name), bytes.NewReader(body))
	must(t, err)
	req.Header.Set(testkit.DeviceHeader, testkit.Phone)
	req.Header.Set("Content-Type", contentType)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	var r uploadReply
	testkit.JSON(t, res, &r)
	return res.StatusCode, r
}

func runningSession(t *testing.T) (*testkit.Console, sessionView) {
	t.Helper()
	h := newRealHost(t, "wait")
	home := t.TempDir()
	mkdir(t, home, "dev/projects/app/.git")
	c := startConsole(t, h, home)
	code, s, msg := startSession(t, c, canon(t, filepath.Join(home, "dev/projects/app")), false)
	if code != 200 {
		t.Fatalf("start: %d %s", code, msg)
	}
	return c, s
}

var uploadName = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{4}(\.[a-z0-9]{1,8})?$`)

func TestUploadLandsInTheSessionsFolderUnderANameTheConsoleMakes(t *testing.T) {
	c, s := runningSession(t)
	data := []byte("\x89PNG\r\n\x1a\nnot really a picture")

	code, r := upload(t, c, s.ID, "../../Screenshot 2026.PNG", "application/octet-stream", data)
	if code != 200 {
		t.Fatalf("upload: %d %s", code, r.Error)
	}
	dir := filepath.Join(c.Uploads, s.ID[:8])
	if filepath.Dir(r.Path) != dir {
		t.Fatalf("path %s, want it in %s", r.Path, dir)
	}
	base := filepath.Base(r.Path)
	if !uploadName.MatchString(base) || filepath.Ext(base) != ".png" {
		t.Fatalf("name %q: want the Console's own name keeping the extension .png", base)
	}
	got, err := os.ReadFile(r.Path)
	must(t, err)
	if !bytes.Equal(got, data) {
		t.Fatalf("content %q", got)
	}
	if fi, err := os.Stat(r.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v %v, want 0600", fi.Mode(), err)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v %v, want 0700", fi.Mode(), err)
	}

	// A second file of the same name is a second file.
	_, r2 := upload(t, c, s.ID, "Screenshot 2026.PNG", "application/octet-stream", []byte("two"))
	if r2.Path == "" || r2.Path == r.Path {
		t.Fatalf("second upload %q, first %q", r2.Path, r.Path)
	}
}

func TestAnUploadKeepsOnlyAPlainExtension(t *testing.T) {
	c, s := runningSession(t)
	for name, ext := range map[string]string{
		"notes.md":        ".md",
		"archive.tar.gz":  ".gz",
		"no-extension":    "",
		"":                "",
		"x.p ng":          "",
		"run.sh;rm -rf ~": "",
		"x.waytoolongext": "",
		"x.$(id)":         "",
	} {
		code, r := upload(t, c, s.ID, name, "application/octet-stream", []byte("x"))
		if code != 200 {
			t.Fatalf("%q: %d %s", name, code, r.Error)
		}
		if base := filepath.Base(r.Path); !uploadName.MatchString(base) || filepath.Ext(base) != ext {
			t.Errorf("%q → %q, want extension %q", name, base, ext)
		}
	}
}

func TestAnUploadLargerThanTheCapIsRefusedAndLeavesNothing(t *testing.T) {
	c, s := runningSession(t)
	code, r := upload(t, c, s.ID, "big.mov", "application/octet-stream", make([]byte, server.UploadMax+1))
	if code != http.StatusRequestEntityTooLarge || r.Error != "This file is larger than 25 MB, the most the Console takes." {
		t.Fatalf("%d %q", code, r.Error)
	}
	left, _ := os.ReadDir(filepath.Join(c.Uploads, s.ID[:8]))
	if len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	// The cap itself is fine.
	if code, r := upload(t, c, s.ID, "edge.bin", "application/octet-stream", make([]byte, server.UploadMax)); code != 200 {
		t.Fatalf("at the cap: %d %s", code, r.Error)
	}
}

func TestUploadToASessionThatIsNotRunningSaysItEnded(t *testing.T) {
	c, _ := runningSession(t)
	code, r := upload(t, c, "00000000-0000-4000-8000-000000000000", "a.png", "application/octet-stream", []byte("x"))
	if code != 404 || r.Error != "This Claude session has ended." {
		t.Fatalf("%d %q", code, r.Error)
	}
	if entries, _ := os.ReadDir(c.Uploads); len(entries) > 1 {
		t.Fatalf("uploads folder holds %v", entries)
	}
}

// A form on another site can post text/plain or multipart without asking first; the upload takes
// only application/octet-stream, which needs a CORS preflight the Console never answers.
func TestUploadIsRefusedFromAnotherSiteOrAsAForm(t *testing.T) {
	c, s := runningSession(t)
	for _, ct := range []string{"text/plain", "multipart/form-data; boundary=x", "application/x-www-form-urlencoded", "image/png"} {
		if code, r := upload(t, c, s.ID, "a.png", ct, []byte("x")); code != http.StatusUnsupportedMediaType {
			t.Errorf("%s: %d %q", ct, code, r.Error)
		}
	}
	if code, _ := upload(t, c, s.ID, "a.png", "application/octet-stream", []byte("x"), "Origin", "https://evil.example"); code != http.StatusForbidden {
		t.Errorf("other origin: %d", code)
	}
	// octet-stream is for uploads only: other changes are still JSON only.
	req, _ := http.NewRequest(http.MethodPost, c.URL+"/api/sessions", bytes.NewReader([]byte(`{}`)))
	req.Header.Set(testkit.DeviceHeader, testkit.Phone)
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("octet-stream to /api/sessions: %d", res.StatusCode)
	}
	if entries, _ := os.ReadDir(filepath.Join(c.Uploads, s.ID[:8])); len(entries) != 0 {
		t.Fatalf("refused uploads left %v", entries)
	}
}

// macOS may clear ~/Library/Caches under the Console: the next upload makes the folder again.
func TestAnUploadMakesTheSessionsFolderAgainIfItWasCleared(t *testing.T) {
	c, s := runningSession(t)
	dir := filepath.Join(c.Uploads, s.ID[:8])
	must(t, os.RemoveAll(c.Uploads))
	code, r := upload(t, c, s.ID, "a.png", "application/octet-stream", []byte("x"))
	if code != 200 || filepath.Dir(r.Path) != dir {
		t.Fatalf("%d %q %q", code, r.Path, r.Error)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v %v, want 0700", fi.Mode(), err)
	}
}

// A picture from the phone's gallery may come with no extension in its name; Claude tells a picture
// by its extension, so the Console names it from what the file is.
func TestAnUploadWithoutAPlainExtensionIsNamedFromWhatItIs(t *testing.T) {
	c, s := runningSession(t)
	for name, tc := range map[string]struct {
		body []byte
		ext  string
	}{
		"1000012345": {[]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), ".png"},
		"IMG.p ng":   {[]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"), ".jpg"},
		"anim":       {[]byte("GIF89a\x01\x00\x01\x00"), ".gif"},
		"pic":        {append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 16)...), ".webp"},
		"notes":      {[]byte("just some text"), ""},
		"photo.jpeg": {[]byte("\x89PNG\r\n\x1a\n"), ".jpeg"}, // a plain extension is kept as sent
	} {
		code, r := upload(t, c, s.ID, name, "application/octet-stream", tc.body)
		if code != 200 {
			t.Fatalf("%q: %d %s", name, code, r.Error)
		}
		got, err := os.ReadFile(r.Path)
		must(t, err)
		if !bytes.Equal(got, tc.body) || filepath.Ext(r.Path) != tc.ext {
			t.Errorf("%q → %q, want extension %q and the bytes as sent", name, filepath.Base(r.Path), tc.ext)
		}
	}
}
