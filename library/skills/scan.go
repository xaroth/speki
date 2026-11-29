package skills

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/xaroth/speki/document"
)

// definition matches a link reference or footnote definition, which doesn't render when unused.
var definition = regexp.MustCompile(`^\s{0,3}\[([^\]]*)\]:`)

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
					add(n, fmt.Sprintf("control or format character %U; these can hide or reorder text, remove it", r))
				}
			}
		}
		if strings.Contains(l, "<!--") {
			add(n, "HTML comments (<!--) aren't allowed; write &lt;!-- in examples")
		}
		if m := definition.FindStringSubmatch(l); m != nil {
			if strings.HasPrefix(m[1], "^") {
				add(n, "footnote definitions aren't allowed; use inline links")
			} else {
				add(n, "link reference definitions aren't allowed; use inline links")
			}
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

// hiddenRune returns the first control or format character in l other than a tab.
func hiddenRune(l string) (rune, bool) {
	for _, r := range l {
		if r != '\t' && document.HiddenOrBreak(r) {
			return r, true
		}
	}
	return 0, false
}
