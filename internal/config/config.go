// Package config is the Console's one central config file on the Host: added, hidden and Pinned
// Projects now, and dev servers and Quick commands as later slices add them.
// It lives outside every Project (by default next to the tsnet state) and is written atomically:
// a reader sees the old file or the new one, never half of either.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// Version is the file format this build writes. A file with a higher version is refused, so an
// older Console never drops what a newer one stored.
const Version = 4

// File is the whole config file.
type File struct {
	Version  int      `json:"version"`
	Projects Projects `json:"projects"`
	// Quick holds each Project's Quick commands, by the Project's canonical path (version 4; an older
	// Console would drop them, so it refuses the file).
	Quick map[string][]Quick `json:"quick"`
}

// Quick is one Quick command: a name, the command line, and whether a tap asks first.
type Quick struct {
	// ID is made when it is saved and never changes, so a run still knows its command after a rename.
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"`
	Confirm bool   `json:"confirm,omitempty"`
}

// Projects holds the owner's changes to the discovered list, by canonical absolute path.
type Projects struct {
	Added  []string `json:"added"`
	Hidden []string `json:"hidden"`
	// Pinned Projects list first (version 3; an older Console would drop them, so it refuses the file).
	Pinned []string `json:"pinned"`
	// Version 2 also held "spawn" (Remote Control's spawn mode per Project); it is no longer read,
	// since a Claude session's folder or worktree is chosen when it starts.
}

func (f File) clone() File {
	f.Projects.Added = slices.Clone(f.Projects.Added)
	f.Projects.Hidden = slices.Clone(f.Projects.Hidden)
	f.Projects.Pinned = slices.Clone(f.Projects.Pinned)
	q := make(map[string][]Quick, len(f.Quick))
	for k, v := range f.Quick {
		q[k] = slices.Clone(v)
	}
	f.Quick = q
	return f
}

// Store reads the file once and writes every change through to disk.
type Store struct {
	path string
	mu   sync.Mutex
	cur  File
	// broken is set when the file exists but cannot be used. The Console keeps serving, but every
	// read and change reports it, and the file is never overwritten.
	broken error
}

// Open loads the file at path. A missing file is an empty config; one that cannot be read or
// parsed makes a Store whose every call returns that reason.
func Open(path string) *Store {
	s := &Store{path: path, cur: File{Version: Version}}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s
	case err != nil:
		s.broken = fmt.Errorf("the Console config %s cannot be read: %v", path, err)
		return s
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		s.broken = fmt.Errorf("the Console config %s is not valid JSON (%v); fix or move it, then restart the Console", path, err)
		return s
	}
	if f.Version > Version {
		s.broken = fmt.Errorf("the Console config %s is version %d, newer than this Console understands (%d)", path, f.Version, Version)
		return s
	}
	f.Version = Version
	s.cur = f
	return s
}

// Path is where the file lives.
func (s *Store) Path() string { return s.path }

// Get returns a copy of the current config.
func (s *Store) Get() (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken != nil {
		return File{}, s.broken
	}
	return s.cur.clone(), nil
}

// Update applies fn to a copy of the config and writes the result. If fn or the write fails,
// nothing changes, on disk or in memory.
func (s *Store) Update(fn func(*File) error) (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken != nil {
		return File{}, s.broken
	}
	next := s.cur.clone()
	if err := fn(&next); err != nil {
		return File{}, err
	}
	next.Version = Version
	if err := writeAtomic(s.path, next); err != nil {
		return File{}, fmt.Errorf("save the Console config: %w", err)
	}
	s.cur = next
	return next.clone(), nil
}

// writeAtomic writes to a temporary file in the same folder, flushes it, and renames it over the
// old file, then flushes the folder so the rename survives a power cut.
func writeAtomic(path string, f File) error {
	if f.Projects.Added == nil {
		f.Projects.Added = []string{}
	}
	if f.Projects.Hidden == nil {
		f.Projects.Hidden = []string{}
	}
	if f.Projects.Pinned == nil {
		f.Projects.Pinned = []string{}
	}
	if f.Quick == nil {
		f.Quick = map[string][]Quick{}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	done = true
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}
