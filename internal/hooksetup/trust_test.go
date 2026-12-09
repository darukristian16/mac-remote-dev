package hooksetup

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const uploads = "/Users/owner/Library/Caches/Console/uploads"

const claudeState = `{
  "numStartups": 3,
  "projects": {
    "/Users/owner/dev/projects/app": {
      "allowedTools": [],
      "hasTrustDialogAccepted": true
    }
  },
  "theme": "dark"
}
`

func trusted(t *testing.T, p, dir string) map[string]any {
	t.Helper()
	var top struct {
		Projects map[string]map[string]any `json:"projects"`
	}
	if err := json.Unmarshal([]byte(read(t, p)), &top); err != nil {
		t.Fatal(err)
	}
	return top.Projects[dir]
}

func TestTrustMarksTheFolderTrustedAndKeepsEverythingElse(t *testing.T) {
	p := write(t, claudeState)
	if ok, err := Trusted(p, uploads); ok || err != nil {
		t.Fatalf("Trusted before: %v %v", ok, err)
	}
	if read(t, p) != claudeState {
		t.Fatal("Trusted wrote the file")
	}
	res, err := Trust(p, uploads)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Backup == "" || read(t, res.Backup) != claudeState {
		t.Fatalf("result %+v", res)
	}
	if got := trusted(t, p, uploads); got["hasTrustDialogAccepted"] != true {
		t.Fatalf("uploads entry %v", got)
	}
	if ok, err := Trusted(p, uploads); !ok || err != nil {
		t.Fatalf("Trusted after Trust: %v %v", ok, err)
	}
	if got := trusted(t, p, "/Users/owner/dev/projects/app"); got["hasTrustDialogAccepted"] != true || got["allowedTools"] == nil {
		t.Fatalf("the other project changed: %v", got)
	}
	out := read(t, p)
	if strings.Index(out, `"numStartups"`) > strings.Index(out, `"projects"`) || strings.Index(out, `"projects"`) > strings.Index(out, `"theme"`) {
		t.Fatalf("key order changed:\n%s", out)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}

	// A second run changes nothing and makes no backup.
	res, err = Trust(p, uploads)
	if err != nil || res.Changed || res.Backup != "" {
		t.Fatalf("second run %+v %v", res, err)
	}
}

func TestTrustKeepsAnEntryClaudeAlreadyHasForTheFolder(t *testing.T) {
	p := write(t, `{"projects": {"`+uploads+`": {"lastCost": 0.5, "hasTrustDialogAccepted": false}}}`)
	if _, err := Trust(p, uploads); err != nil {
		t.Fatal(err)
	}
	if got := trusted(t, p, uploads); got["hasTrustDialogAccepted"] != true || got["lastCost"] != 0.5 {
		t.Fatalf("entry %v", got)
	}
}

func TestTrustWritesAFileThatIsNotThere(t *testing.T) {
	p := write(t, "")
	os.Remove(p)
	res, err := Trust(p, uploads)
	if err != nil || !res.Changed || res.Backup != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if got := trusted(t, p, uploads); got["hasTrustDialogAccepted"] != true {
		t.Fatalf("entry %v", got)
	}
}

func TestTrustLeavesAFileItCannotReadAsItWas(t *testing.T) {
	for _, body := range []string{`{"projects": [1, 2]}`, `{"projects": {"` + uploads + `": "x"}}`, `not json`} {
		p := write(t, body)
		if _, err := Trust(p, uploads); err == nil {
			t.Errorf("%s: no error", body)
		}
		if read(t, p) != body {
			t.Errorf("%s: file changed to %s", body, read(t, p))
		}
	}
}
