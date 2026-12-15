// Package hostprog is the Console's one seam to the Host's external programs.
//
// The Console touches the Host only through these programs and the filesystem. The path of each
// program is configuration, so tests and the Host differ only in which programs are configured.
package hostprog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Names of the external programs the Console runs.
const (
	Docker    = "docker"
	Tmux      = "tmux"
	Claude    = "claude"
	Launchctl = "launchctl"
	Tailscale = "tailscale"
	Git       = "git"
	Ps        = "ps"
	Osascript = "osascript"
	Open      = "open"
	Df        = "df"
	Top       = "top"
	Sysctl    = "sysctl"
)

// All lists every program name, in a stable order.
var All = []string{Docker, Tmux, Claude, Launchctl, Tailscale, Git, Ps, Osascript, Open, Df, Top, Sysctl}

// Programs maps a program name to the absolute path that is run for it.
type Programs map[string]string

// InDir configures every program as dir/<name>. Used to point the Console at a folder of fakes.
func InDir(dir string) Programs {
	p := Programs{}
	for _, n := range All {
		p[n] = filepath.Join(dir, n)
	}
	return p
}

// Defaults finds each program on the Host. Under launchd the PATH is short, so well-known install
// locations are searched as well. A program that is not found keeps its bare name, so running it
// fails with a clear "not found" error rather than at start-up.
func Defaults() Programs {
	extra := map[string][]string{
		Tailscale: {"/Applications/Tailscale.app/Contents/MacOS/Tailscale"},
		Launchctl: {"/bin/launchctl"},
		Git:       {"/usr/bin/git"},
		Ps:        {"/bin/ps"},
		Osascript: {"/usr/bin/osascript"},
		Open:      {"/usr/bin/open"},
		Df:        {"/bin/df"},
		Top:       {"/usr/bin/top"},
		Sysctl:    {"/usr/sbin/sysctl"},
	}
	dirs := []string{"/opt/homebrew/bin", "/usr/local/bin", filepath.Join(os.Getenv("HOME"), ".local/bin")}
	p := Programs{}
	for _, n := range All {
		p[n] = n
		if found, err := exec.LookPath(n); err == nil {
			p[n] = found
			continue
		}
		cands := append([]string{}, extra[n]...)
		for _, d := range dirs {
			cands = append(cands, filepath.Join(d, n))
		}
		for _, c := range cands {
			if fi, err := os.Stat(c); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				p[n] = c
				break
			}
		}
	}
	return p
}

// Result is what a finished program produced.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// ErrNotConfigured means no path was configured for a program name.
var ErrNotConfigured = errors.New("program not configured")

// Run runs a configured program to completion. A non-zero exit is not an error: it is in Result.
// An error means the program could not be started (or ctx ended it).
func (p Programs) Run(ctx context.Context, dir, name string, args ...string) (Result, error) {
	return p.RunEnv(ctx, dir, nil, name, args...)
}

// RunEnv is Run with extra environment variables, added to the Console's own.
func (p Programs) RunEnv(ctx context.Context, dir string, env []string, name string, args ...string) (Result, error) {
	path, ok := p[name]
	if !ok || path == "" {
		return Result{}, fmt.Errorf("%s: %w", name, ErrNotConfigured)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := Result{Stdout: out.Bytes(), Stderr: errb.Bytes()}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		res.ExitCode = ee.ExitCode()
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("run %s: %w", name, err)
	}
	return res, nil
}
