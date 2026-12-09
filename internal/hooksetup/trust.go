package hooksetup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
)

// Trust marks dir as a folder the owner trusts in Claude Code's own state file (~/.claude.json:
// projects[dir].hasTrustDialogAccepted), the record Claude keeps when the owner answers its trust
// prompt there. Trust covers everything below a folder, so a Console session started with --add-dir
// on its own folder under dir is not asked again each time. Every other key stays as it was, in its
// order; a run that changes nothing writes nothing.
func Trust(path, dir string) (Result, error) {
	return trust(path, dir, true)
}

// Trusted says whether dir is marked trusted in Claude Code's state file at path.
func Trusted(path, dir string) (bool, error) {
	res, err := trust(path, dir, false)
	return err == nil && !res.Changed, err
}

func trust(path, dir string, write bool) (Result, error) {
	orig, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Result{}, err
	}
	src := orig
	if !exists || len(bytes.TrimSpace(src)) == 0 {
		src = []byte("{}")
	}
	top, err := decodeObject(src)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", path, err)
	}
	var projects, entry object
	if raw, ok := top.get("projects"); ok {
		if projects, err = decodeObject(raw); err != nil {
			return Result{}, fmt.Errorf("%s: projects: %w", path, err)
		}
	}
	if raw, ok := projects.get(dir); ok {
		if entry, err = decodeObject(raw); err != nil {
			return Result{}, fmt.Errorf("%s: projects[%s]: %w", path, dir, err)
		}
	}
	if v, ok := entry.get("hasTrustDialogAccepted"); ok && string(bytes.TrimSpace(v)) == "true" {
		return Result{}, nil
	}
	if !write {
		return Result{Changed: true}, nil
	}
	entry.set("hasTrustDialogAccepted", []byte("true"))
	projects.set(dir, entry.encode())
	top.set("projects", projects.encode())
	next, err := pretty(top.encode())
	if err != nil {
		return Result{}, err
	}
	return save(path, orig, next, exists)
}
