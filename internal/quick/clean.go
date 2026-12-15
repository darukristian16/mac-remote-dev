package quick

import (
	"strings"
	"unicode/utf8"
)

// maxHold is the most of an unfinished escape sequence that is waited on (a title or a link can be
// long); past it, it is dropped.
const maxHold = 4096

// clean turns a command's raw terminal output into text the page can show: colours, cursor moves
// and titles are removed, "\r\n" is a newline, and a lone "\r" stays so the page can overwrite the
// line (a progress bar). The end of b that cannot be told yet (half a character, a "\r" that may
// start "\r\n", an unfinished escape sequence) is not turned into text: keep says how many bytes
// that is, to be read again with what follows. final means nothing follows.
func clean(b []byte, final bool) (text string, keep int) {
	var out strings.Builder
	i := 0
	for i < len(b) {
		c := b[i]
		switch {
		case c == 0x1b:
			n, done := escape(b[i:])
			if !done {
				if final || len(b)-i > maxHold {
					i = len(b)
					continue
				}
				return out.String(), len(b) - i
			}
			i += n
		case c == '\r':
			if i+1 == len(b) && !final {
				return out.String(), 1
			}
			if i+1 < len(b) && b[i+1] == '\n' {
				i++ // the newline follows
				continue
			}
			out.WriteByte('\r')
			i++
		case c == '\n' || c == '\t':
			out.WriteByte(c)
			i++
		case c < 0x20 || c == 0x7f:
			i++
		case c < utf8.RuneSelf:
			out.WriteByte(c)
			i++
		default:
			if !utf8.FullRune(b[i:]) && !final {
				return out.String(), len(b) - i
			}
			r, n := utf8.DecodeRune(b[i:])
			if r == utf8.RuneError && n == 1 {
				out.WriteRune('�')
			} else {
				out.Write(b[i : i+n])
			}
			i += n
		}
	}
	return out.String(), 0
}

// escape reads the escape sequence at the start of b (which starts with ESC): how long it is, and
// whether it is complete.
func escape(b []byte) (int, bool) {
	if len(b) < 2 {
		return 0, false
	}
	switch b[1] {
	case '[': // CSI: parameters, intermediates, one final byte
		for j := 2; j < len(b); j++ {
			if b[j] >= 0x40 && b[j] <= 0x7e {
				return j + 1, true
			}
		}
		return 0, false
	case ']', 'P', 'X', '^', '_': // OSC and the other strings: to BEL or ESC \
		for j := 2; j < len(b); j++ {
			if b[j] == 0x07 {
				return j + 1, true
			}
			if b[j] == 0x1b {
				if j+1 >= len(b) {
					return 0, false
				}
				if b[j+1] == '\\' {
					return j + 2, true
				}
			}
		}
		return 0, false
	case '(', ')', '*', '+', '#', '%': // a character set or similar: one more byte
		if len(b) < 3 {
			return 0, false
		}
		return 3, true
	default:
		return 2, true
	}
}
