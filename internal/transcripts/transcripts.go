// Package transcripts reads a Project's past Claude sessions from Claude Code's transcripts in
// ~/.claude/projects/, read only: when each started, its first prompt, and the folder it ran in.
//
// Claude Code keeps one folder per working folder, named by Folder, with one <session id>.jsonl per
// session (subagents' transcripts sit in subfolders and are skipped). Folder names are lossy, so a
// transcript belongs to a Project by the cwd its entries record, as the caller judges it (the board's
// rule: the nearest Project above it, so a subfolder or a worktree under <Project>/.claude/worktrees/
// belongs to it). Only the start of each file is read: the first real
// prompt comes after some metadata (about 30 KB in, checked against claude 2.1.339 on 2026-12-08).
package transcripts

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// headBytes is how much of a transcript is read looking for its first prompt.
const headBytes = 4 << 20

// maxPrompt is how many characters of the first prompt are kept.
const maxPrompt = 200

// worktrees is where `claude --worktree` puts a Project's worktrees.
const worktrees = "/.claude/worktrees/"

// Past is one past session.
type Past struct {
	ID string `json:"id"`
	// Cwd is the folder it ran in: the Project's, one of its worktrees, or a folder in it.
	Cwd string `json:"-"`
	// Worktree is the worktree's name, when it ran in one.
	Worktree string    `json:"worktree,omitempty"`
	Started  time.Time `json:"started"`
	// Changed is when its transcript was last written.
	Changed time.Time `json:"changed"`
	Prompt  string    `json:"prompt"`
}

// Reader reads past sessions, keeping what it read of each file until the file changes.
type Reader struct {
	root  string
	mu    sync.Mutex
	cache map[string]entry // by file path
}

type entry struct {
	size int64
	mod  time.Time
	p    Past
	ok   bool
}

// New returns a Reader of the transcripts under root (~/.claude/projects).
func New(root string) *Reader {
	return &Reader{root: root, cache: map[string]entry{}}
}

var notWord = regexp.MustCompile(`[^A-Za-z0-9]`)

// Folder is the name Claude Code gives the transcripts folder of the working folder dir: every
// character that is not a letter or a digit becomes "-".
func Folder(dir string) string {
	return notWord.ReplaceAllString(dir, "-")
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsID reports whether id has the shape of a Claude session id.
func IsID(id string) bool { return uuid.MatchString(id) }

// Belongs says whether a session that ran in cwd is one of the Project's.
type Belongs func(cwd string) bool

// List returns the past sessions of the Project at project (a canonical path), newest first.
// Sessions with no prompt are left out: there is nothing to resume.
func (r *Reader) List(project string, belongs Belongs) ([]Past, error) {
	files, err := r.files(project)
	if err != nil {
		return nil, err
	}
	var out []Past
	for _, f := range files {
		if p, ok := r.read(f, project, belongs); ok {
			out = append(out, p)
		}
	}
	// Newest first by when each started, the time its row shows; a later write does not move it.
	started := func(p Past) time.Time {
		if p.Started.IsZero() {
			return p.Changed
		}
		return p.Started
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := started(out[i]), started(out[j]); !a.Equal(b) {
			return a.After(b)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Find returns the past session id of the Project at project.
func (r *Reader) Find(project, id string, belongs Belongs) (Past, bool) {
	if !IsID(id) {
		return Past{}, false
	}
	dirs, err := r.dirs(project)
	if err != nil {
		return Past{}, false
	}
	for _, d := range dirs {
		if p, ok := r.read(filepath.Join(d, id+".jsonl"), project, belongs); ok && p.ID == id {
			return p, true
		}
	}
	return Past{}, false
}

// dirs are the transcripts folders that may hold the Project's sessions.
func (r *Reader) dirs(project string) ([]string, error) {
	ents, err := os.ReadDir(r.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The Project's folder, and every folder in it (worktrees, subfolders), named with its name and "-".
	base := Folder(project)
	var out []string
	for _, e := range ents {
		if e.IsDir() && (e.Name() == base || strings.HasPrefix(e.Name(), base+"-")) {
			out = append(out, filepath.Join(r.root, e.Name()))
		}
	}
	return out, nil
}

func (r *Reader) files(project string) ([]string, error) {
	dirs, err := r.dirs(project)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range dirs {
		ents, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".jsonl") && IsID(strings.TrimSuffix(e.Name(), ".jsonl")) {
				out = append(out, filepath.Join(d, e.Name()))
			}
		}
	}
	return out, nil
}

// read reads one transcript, from the cache while the file is unchanged, and says whether it is a
// session of the Project with a prompt.
func (r *Reader) read(path, project string, belongs Belongs) (Past, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return Past{}, false
	}
	r.mu.Lock()
	c, hit := r.cache[path]
	r.mu.Unlock()
	if !hit || c.size != fi.Size() || !c.mod.Equal(fi.ModTime()) {
		p, ok := head(path)
		p.ID = strings.TrimSuffix(filepath.Base(path), ".jsonl")
		p.Changed = fi.ModTime().UTC()
		c = entry{size: fi.Size(), mod: fi.ModTime(), p: p, ok: ok}
		r.mu.Lock()
		r.cache[path] = c
		r.mu.Unlock()
	}
	if !c.ok {
		return Past{}, false
	}
	p := c.p
	if p.Cwd != project && (!strings.HasPrefix(p.Cwd, project+"/") || !belongs(p.Cwd)) {
		return Past{}, false
	}
	p.Worktree = ""
	if name, ok := strings.CutPrefix(p.Cwd, project+worktrees); ok && !strings.Contains(name, "/") {
		p.Worktree = name
	}
	return p, true
}

// head reads the start of a transcript for its cwd, its first timestamp and its first prompt.
func head(path string) (Past, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Past{}, false
	}
	defer f.Close()
	br := bufio.NewReaderSize(io.LimitReader(f, headBytes), 64<<10)
	var p Past
	for {
		line, err := readLine(br)
		if len(line) > 0 {
			var e struct {
				Type      string    `json:"type"`
				Cwd       string    `json:"cwd"`
				Timestamp time.Time `json:"timestamp"`
				IsMeta    bool      `json:"isMeta"`
				Sidechain bool      `json:"isSidechain"`
				Message   struct {
					Content json.RawMessage `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal(line, &e) == nil {
				if p.Cwd == "" && e.Cwd != "" {
					p.Cwd = e.Cwd
				}
				if p.Started.IsZero() && !e.Timestamp.IsZero() {
					p.Started = e.Timestamp.UTC()
				}
				if e.Type == "user" && !e.IsMeta && !e.Sidechain {
					if t := prompt(e.Message.Content); t != "" {
						p.Prompt = t
						return p, p.Cwd != ""
					}
				}
			}
		}
		if err != nil {
			return p, false
		}
	}
}

// readLine returns the next line; one longer than the buffer is skipped (returned empty).
func readLine(br *bufio.Reader) ([]byte, error) {
	line, err := br.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		for errors.Is(err, bufio.ErrBufferFull) {
			_, err = br.ReadSlice('\n')
		}
		return nil, err
	}
	return line, err
}

// prompt is a user message's text as the owner typed it, on one line and cut to maxPrompt; empty
// for what Claude Code writes itself (slash commands and their output, interrupts).
func prompt(c json.RawMessage) string {
	var s string
	if json.Unmarshal(c, &s) != nil {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(c, &blocks) != nil {
			return ""
		}
		for _, b := range blocks {
			if b.Type == "text" {
				s = b.Text
				break
			}
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || strings.HasPrefix(s, "<") || strings.HasPrefix(s, "[Request interrupted") {
		return ""
	}
	if r := []rune(s); len(r) > maxPrompt {
		s = string(r[:maxPrompt]) + "…"
	}
	return s
}
