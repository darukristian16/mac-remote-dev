package services

import (
	"bufio"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanMakesPlainText(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31mred\x1b[0m done":                 "red done",
		"\x1b]8;;http://x\x07link\x1b]8;;\x1b\\!": "link!",
		"10%\r50%\r100%":                          "100%",
		"tty line\r":                              "tty line",
		"a\tb\x00\x08c":                           "a\tbc",
		"é <b>&</b>":                              "é <b>&</b>",
		"cut off \x1b[3":                          "cut off ",
		"bold\x1b(B\x1b[m end":                    "bold end",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestALongLineIsCutAndTheNextIsWhole(t *testing.T) {
	r := bufio.NewReader(strings.NewReader(strings.Repeat("é", lineMax) + "\nnext\n"))
	long, err := readLine(r)
	if err != nil || len(long) > lineMax+4 || !strings.HasSuffix(long, "é …") {
		t.Fatalf("%d bytes, %v", len(long), err)
	}
	if next, _ := readLine(r); next != "next" {
		t.Fatalf("next %q", next)
	}
	for _, c := range []string{"中", "🙂"} { // the cut falls inside a character
		long, _ := readLine(bufio.NewReader(strings.NewReader("x" + strings.Repeat(c, lineMax) + "\n")))
		if len(long) < lineMax-4 || !utf8.ValidString(long) {
			t.Fatalf("%s: kept %d bytes, valid %v", c, len(long), utf8.ValidString(long))
		}
	}
}
