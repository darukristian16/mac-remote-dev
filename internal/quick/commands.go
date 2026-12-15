// Package quick is the Quick commands of each Project and the runs of them. A Quick command is a
// name and a command line the owner saved for a Project; a run is one go at it, in a tmux window
// with the owner's login shell, whose output is kept in a file so it can be followed live and read
// afterwards. The Console reaches the Host only through `tmux` and the filesystem.
package quick

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/darukristian16/mac-remote-dev/internal/config"
)

// Limits on what the owner saves.
const (
	MaxName     = 60
	MaxCommand  = 4000
	MaxPerOwner = 40
)

// Command is one saved Quick command.
type Command = config.Quick

// Reason is an error the owner can act on: the message is shown as is, Code is the HTTP status.
type Reason struct {
	Code int
	Msg  string
}

func (r *Reason) Error() string { return r.Msg }

func reason(code int, format string, a ...any) error {
	return &Reason{Code: code, Msg: fmt.Sprintf(format, a...)}
}

// Commands lists and changes the Quick commands, which live in the central config.
type Commands struct{ Store *config.Store }

// List is a Project's Quick commands, in the order saved.
func (c Commands) List(project string) ([]Command, error) {
	f, err := c.Store.Get()
	if err != nil {
		return nil, err
	}
	out := f.Quick[project]
	if out == nil {
		out = []Command{}
	}
	return out, nil
}

// Find is one Quick command of a Project.
func (c Commands) Find(project, id string) (Command, error) {
	l, err := c.List(project)
	if err != nil {
		return Command{}, err
	}
	for _, x := range l {
		if x.ID == id {
			return x, nil
		}
	}
	return Command{}, reason(404, "That Quick command is gone.")
}

// Save adds a Quick command (no ID), changes one (its ID), or puts back one that was deleted (an ID
// that is not there). It returns the Project's list.
func (c Commands) Save(project string, in Command) ([]Command, error) {
	in.Name, in.Command = strings.TrimSpace(in.Name), strings.TrimSpace(in.Command)
	switch {
	case in.Name == "":
		return nil, reason(422, "Give the Quick command a name.")
	case utf8.RuneCountInString(in.Name) > MaxName:
		return nil, reason(422, "The name is longer than %d characters.", MaxName)
	case in.Command == "":
		return nil, reason(422, "Write the command to run.")
	case len(in.Command) > MaxCommand:
		return nil, reason(422, "The command is longer than %d characters.", MaxCommand)
	case strings.ContainsRune(in.Command, 0) || strings.ContainsRune(in.Name, 0):
		return nil, reason(422, "The text holds a character that cannot be saved.")
	case in.ID != "" && !validID(in.ID):
		return nil, reason(422, "That is not a Quick command.")
	}
	f, err := c.Store.Update(func(f *config.File) error {
		l := f.Quick[project]
		for _, x := range l {
			if x.ID != in.ID && strings.EqualFold(x.Name, in.Name) {
				return reason(409, "This Project already has a Quick command called %s.", x.Name)
			}
		}
		if i := slices.IndexFunc(l, func(x Command) bool { return x.ID == in.ID && in.ID != "" }); i >= 0 {
			l[i] = in
		} else {
			if len(l) >= MaxPerOwner {
				return reason(422, "A Project can have %d Quick commands.", MaxPerOwner)
			}
			if in.ID == "" {
				id, err := newID(4)
				if err != nil {
					return err
				}
				in.ID = id
			}
			l = append(l, in)
		}
		f.Quick[project] = l
		return nil
	})
	if err != nil {
		return nil, err
	}
	return f.Quick[project], nil
}

// Delete removes a Quick command and returns the Project's list and what was removed, so the page
// can offer to put it back.
func (c Commands) Delete(project, id string) ([]Command, Command, error) {
	var gone Command
	f, err := c.Store.Update(func(f *config.File) error {
		l := f.Quick[project]
		i := slices.IndexFunc(l, func(x Command) bool { return x.ID == id })
		if i < 0 {
			return reason(404, "That Quick command is gone.")
		}
		gone = l[i]
		f.Quick[project] = slices.Delete(l, i, i+1)
		if len(f.Quick[project]) == 0 {
			delete(f.Quick, project)
		}
		return nil
	})
	if err != nil {
		return nil, Command{}, err
	}
	l := f.Quick[project]
	if l == nil {
		l = []Command{}
	}
	return l, gone, nil
}

func validID(s string) bool {
	if len(s) != 8 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func newID(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
