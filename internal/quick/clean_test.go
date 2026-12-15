package quick

import "testing"

func TestCleanTurnsTerminalOutputIntoText(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"plain", "hello\n", "hello\n"},
		{"crlf", "a\r\nb\r\n", "a\nb\n"},
		{"lone cr stays", "50%\r100%\r\n", "50%\r100%\n"},
		{"colours", "\x1b[31mred\x1b[0m ok", "red ok"},
		{"cursor and clear", "\x1b[2K\x1b[1Gline", "line"},
		{"title", "\x1b]0;my title\x07text", "text"},
		{"title with ST", "\x1b]0;t\x1b\\text", "text"},
		{"charset", "\x1b(Btext", "text"},
		{"controls dropped", "a\x00b\x07c\x08d", "abcd"},
		{"tab kept", "a\tb", "a\tb"},
		{"utf-8", "héllo ✓ 日本", "héllo ✓ 日本"},
		{"bad utf-8", "a\xffb", "a�b"},
	} {
		if got, keep := clean([]byte(tc.in), true); got != tc.want || keep != 0 {
			t.Errorf("%s: %q -> %q (keep %d), want %q", tc.name, tc.in, got, keep, tc.want)
		}
	}
}

// Output arrives in pieces cut anywhere; what cannot be told yet waits for the next piece.
func TestCleanHoldsBackWhatItCannotTellYet(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		keep     int
	}{
		{"cr at the end", "abc\r", 1},
		{"half an escape", "abc\x1b", 1},
		{"half a colour", "abc\x1b[3", 3},
		{"half a title", "abc\x1b]0;ti", 6},
		{"half a character", "abc\xe2\x9c", 2},
	} {
		got, keep := clean([]byte(tc.in), false)
		if keep != tc.keep || got != "abc" {
			t.Errorf("%s: %q -> %q (keep %d), want abc (keep %d)", tc.name, tc.in, got, keep, tc.keep)
		}
	}
	// The same input, in every split, gives the same text.
	in := []byte("a\r\nb\x1b[31mc\x1b[0m\xe2\x9c\x93\r\n\x1b]0;t\x07d\re")
	want, _ := clean(in, true)
	for cut := 0; cut <= len(in); cut++ {
		first, keep := clean(in[:cut], false)
		rest := append(append([]byte{}, in[cut-keep:cut]...), in[cut:]...)
		second, _ := clean(rest, true)
		if first+second != want {
			t.Fatalf("cut at %d: %q + %q, want %q", cut, first, second, want)
		}
	}
}

// A link or title can be long: a piece that ends inside one waits for the rest.
func TestCleanWaitsForALongTitle(t *testing.T) {
	long := "\x1b]8;;https://example.com/" + string(make([]byte, 0))
	for i := 0; i < 300; i++ {
		long += "segment-"
	}
	text, keep := clean([]byte("a"+long), false)
	if text != "a" || keep != len(long) {
		t.Fatalf("held back %d of %d, text %q", keep, len(long), text)
	}
	if text, _ := clean([]byte("a"+long+"\x1b\\b"), true); text != "ab" {
		t.Errorf("whole: %q", text)
	}
}
