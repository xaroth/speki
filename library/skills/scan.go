package skills

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/xaroth/speki/document"
)

// commandFence matches a fence whose info string starts with !, which some hosts run as a command.
var commandFence = regexp.MustCompile("^\\s*`{3,}!")

// scan checks a file's text line by line, without a markdown parser, so speki's parsing is never what
// keeps text hidden. Each rule is reported once, at its first line.
func scan(raw []byte) []lineProblem {
	var problems []lineProblem
	seen := make(map[string]bool)
	add := func(line int, reason string) {
		if !seen[reason] {
			seen[reason] = true
			problems = append(problems, lineProblem{line: line, reason: reason})
		}
	}
	hidden := false
	lines := strings.Split(string(raw), "\n")
	for i, l := range lines {
		n := i + 1
		// A \r is fine only as part of a \r\n line ending.
		if i < len(lines)-1 {
			l = strings.TrimSuffix(l, "\r")
		}
		if !hidden {
			if r, ok := hiddenRune(l); ok {
				hidden = true
				if n == 1 && strings.HasPrefix(l, "\ufeff") {
					add(n, "starts with a byte order mark; save the file without one")
				} else {
					add(n, runeReason(r))
				}
			}
		}
		// Comments, declarations, CDATA and processing instructions all render as nothing on GitHub.
		if strings.Contains(l, "<!") || strings.Contains(l, "<?") {
			add(n, "<! and <? aren't allowed: HTML comments and declarations don't render; rephrase, or outside code write &lt;")
		}
		// Any ]: may end a link reference or footnote definition, which doesn't render. Telling every form
		// markdown allows (escapes, labels over several lines, inside quotes and lists) apart needs a parser.
		if strings.Contains(l, "]:") {
			add(n, "]: isn't allowed: it can end a link reference or footnote definition, which doesn't render; use inline links")
		}
		if strings.Contains(l, "!`") {
			add(n, "! followed by a backtick runs a command on some hosts; put a space between them")
		}
		if commandFence.MatchString(l) {
			add(n, "a code fence starting with ! runs a command on some hosts; remove the !")
		}
	}
	return problems
}

// hiddenRune returns the first rune in l, other than a tab, that refused reports.
func hiddenRune(l string) (rune, bool) {
	for _, r := range l {
		if r != '\t' && refused(r) {
			return r, true
		}
	}
	return 0, false
}

// refused reports whether r can hide, reorder or change text without showing: a line break, a control or
// format character, a variation selector, or a code point Unicode hasn't assigned.
func refused(r rune) bool {
	return document.HiddenOrBreak(r) || unicode.Is(unicode.Variation_Selector, r) || unassigned(r)
}

func unassigned(r rune) bool {
	return !unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs)
}

func runeReason(r rune) string {
	switch {
	case unicode.Is(unicode.Variation_Selector, r):
		return fmt.Sprintf("variation selector %U; these can hide text, remove it", r)
	case unassigned(r):
		return fmt.Sprintf("unassigned code point %U; remove it", r)
	default:
		return fmt.Sprintf("control or format character %U; these can hide or reorder text, remove it", r)
	}
}
