package services

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Line is one line of a container's log.
type Line struct {
	// At is Docker's own time for the line, as it wrote it: the place to go on from.
	At   string `json:"t"`
	Text string `json:"s"`
}

const (
	lineMax = 8 << 10                // bytes of one line that are kept
	keep    = 1500                   // lines sent at once, at most: as many as the page keeps
	gather  = 100 * time.Millisecond // how long lines are gathered before they are sent
)

// Has reports whether the container with id is on the list.
func (w *Watcher) Has(id string) bool {
	return slices.ContainsFunc(w.all(), func(s Service) bool { return s.ID == id })
}

// Logs follows the log of the container with id, handing emit the lines as they come, only those
// after since if it is set. It returns when the container stops (nil), when ctx ends, when emit
// fails, or with Docker's own words if it cannot read the log. ping is called while nothing comes.
func (w *Watcher) Logs(ctx context.Context, id, since string, emit func([]Line) error, every time.Duration, ping func() error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	after, err := time.Parse(time.RFC3339Nano, since)
	// The last 500 to start with. Going on, as many as the page keeps: fewer would leave a hole.
	args := []string{"logs", "--follow", "--timestamps", "--tail", "500"}
	if err == nil {
		args[len(args)-1] = "1500"
		args = append(args, "--since", after.Format(time.RFC3339Nano))
	}
	// One pipe for both: the container's stdout and stderr keep their order, and so do Docker's words.
	r, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	cmd := exec.CommandContext(ctx, w.o.Docker, append(args, id)...)
	cmd.Stdout, cmd.Stderr = pw, pw
	cmd.WaitDelay = time.Second
	err = cmd.Start()
	pw.Close()
	if err != nil {
		return err
	}
	lines := make(chan string, 256)
	go func() {
		defer close(lines)
		br := bufio.NewReader(r)
		for {
			s, err := readLine(br)
			if s != "" || err == nil {
				select {
				case lines <- s:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() { cancel(); _ = cmd.Wait() }()
	var waiting []Line
	skipped := 0 // dropped from the front of waiting: they came faster than the page could show
	said := ""   // the last line that was Docker's, not the log's
	flush := func() error {
		if len(waiting) == 0 {
			return nil
		}
		out := waiting
		if skipped > 0 {
			word := "lines"
			if skipped == 1 {
				word = "line"
			}
			out = append([]Line{{waiting[0].At, fmt.Sprintf("… %d %s skipped", skipped, word)}}, waiting...)
		}
		err := emit(out)
		waiting, skipped = nil, 0
		return err
	}
	tick := time.NewTicker(gather)
	defer tick.Stop()
	quiet := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case s, ok := <-lines:
			if !ok {
				if err := flush(); err != nil {
					return err
				}
				if err := cmd.Wait(); err != nil && ctx.Err() == nil {
					if said == "" {
						said = err.Error()
					}
					return Refused(strings.TrimPrefix(said, "Error response from daemon: "))
				}
				return ctx.Err()
			}
			at, text, _ := strings.Cut(s, " ")
			t, err := time.Parse(time.RFC3339Nano, at)
			if err != nil {
				said = clean(s)
				continue
			}
			if !after.IsZero() && !t.After(after) {
				continue // --since gives the line it was given again
			}
			waiting = append(waiting, Line{at, clean(text)})
			// Sent only on the tick, so a flood cannot redraw the page more than ten times a second.
			if len(waiting) >= keep { // one place is for the line that says how many were skipped
				waiting, skipped = waiting[1:], skipped+1
			}
		case <-tick.C:
			if len(waiting) > 0 {
				quiet = time.Now()
				if err := flush(); err != nil {
					return err
				}
			} else if ping != nil && time.Since(quiet) >= every {
				quiet = time.Now()
				if err := ping(); err != nil {
					return err
				}
			}
		}
	}
}

// readLine reads one line, keeping its first lineMax bytes and reading past the rest.
func readLine(r *bufio.Reader) (string, error) {
	var b []byte
	cut := false
	for {
		part, err := r.ReadSlice('\n')
		if room := lineMax - len(b); len(part) > room {
			part, cut = part[:room], true
		}
		b = append(b, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		s := strings.TrimRight(string(b), "\r\n")
		if cut {
			// The cut may fall inside a character: take off what is left of it.
			for i := 0; i < utf8.UTFMax && len(s) > 0; i++ {
				if last, size := utf8.DecodeLastRuneInString(s); last != utf8.RuneError || size != 1 {
					break
				}
				s = s[:len(s)-1]
			}
			s += " …"
		}
		return s, err
	}
}

// clean makes a log line plain text: without colour and other terminal sequences, and showing what a
// line that rewrites itself (a carriage return) ends up as.
func clean(s string) string {
	s = strings.TrimRight(s, "\r")
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 0x1b && i+1 < len(s) && s[i+1] == '[': // CSI: up to a final byte
			for i += 2; i < len(s) && (s[i] < 0x40 || s[i] > 0x7e); i++ {
			}
		case c == 0x1b && i+1 < len(s) && s[i+1] == ']': // OSC: up to BEL or ESC \
			for i += 2; i < len(s) && s[i] != 0x07 && s[i] != 0x1b; i++ {
			}
			if i < len(s) && s[i] == 0x1b {
				i++
			}
		case c == 0x1b: // ESC, any bytes between 0x20 and 0x2f, and one that ends it, such as ESC ( B
			for i++; i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f; i++ {
			}
		case c < 0x20 && c != '\t', c == 0x7f:
		default:
			out.WriteByte(c)
		}
	}
	return out.String()
}
