package mcpserver

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// oneLine makes vault-supplied text safe to show on one line of a text result: line breaks become
// spaces, control and format characters (which can hide or reorder text) are dropped, and fence tags
// are escaped.
func oneLine(s string) string {
	return escapeMarkers(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t' || unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s))
}

// fence wraps vault content in a block named kind. The random boundary on the closing tag stops
// content from ending the block early.
func fence(kind, content string) string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	boundary := hex.EncodeToString(b[:])
	content = escapeMarkers(content)
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return "<" + kind + " boundary=\"" + boundary + "\">\n" + content + "</" + kind + " boundary=\"" + boundary + "\">\n"
}

var fenceNames = []string{"document", "guidelines", "results", "outline"}

// escapeMarkers escapes every "<" that starts something a reader could take for a fence tag: the name
// after it, with invisible characters, spacing and a slash skipped, and look-alike letters folded to
// ASCII, is one of fenceNames.
func escapeMarkers(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if isLessThan(r) && startsFenceName(s[i+size:]) {
			b.WriteString("&lt;")
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

func isLessThan(r rune) bool {
	return r == '<' || r == '＜' || r == '﹤' || r == '‹' || r == '〈' || r == '⟨'
}

func startsFenceName(s string) bool {
	var name strings.Builder
	for _, r := range s {
		if name.Len() >= maxFoldedName {
			break
		}
		switch {
		case ignorable(r):
			continue
		case name.Len() == 0 && (r == '/' || r == '／' || r == '⁄' || r == '∕'):
			continue
		}
		name.WriteString(fold(r))
	}
	folded := name.String()
	for _, n := range foldedNames {
		if strings.HasPrefix(folded, n) {
			return true
		}
	}
	return false
}

func ignorable(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Mn, unicode.Me, unicode.Z)
}

var foldedNames, maxFoldedName = func() ([]string, int) {
	names := make([]string, len(fenceNames))
	longest := 0
	for i, n := range fenceNames {
		names[i] = foldString(n)
		longest = max(longest, len(names[i]))
	}
	return names, longest
}()

// fold maps r to a skeleton in the spirit of UTS #39: compatibility forms (fullwidth, mathematical) and
// accents are taken apart, look-alikes become their prototypes, and letters that are confusable in ASCII
// (I, l, 1; O, 0; m, rn) share one form. Case is ignored.
func fold(r rune) string {
	var b strings.Builder
	for _, d := range norm.NFKD.String(string(r)) {
		if unicode.In(d, unicode.Mn, unicode.Me) {
			continue
		}
		if p, ok := lookAlikes[d]; ok {
			b.WriteString(p)
		} else if p, ok := confusables[d]; ok {
			b.WriteString(foldString(p))
		} else if p, ok := confusables[unicode.ToLower(d)]; ok {
			b.WriteString(foldString(p))
		} else {
			b.WriteString(foldString(string(d)))
		}
	}
	return b.String()
}

// lookAlikes are look-alikes UTS #39 doesn't map to Latin letters but that pass for them in many fonts.
var lookAlikes = map[rune]string{'м': "rn", 'п': "n", 'т': "t"}

// foldString folds ASCII confusables and case.
func foldString(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r = unicode.ToLower(r); r {
		case 'i', '1', '|':
			b.WriteByte('l')
		case '0':
			b.WriteByte('o')
		case 'm':
			b.WriteString("rn")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
