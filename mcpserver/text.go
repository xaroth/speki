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
	b.Grow(len(s))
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
	if r < utf8.RuneSelf {
		return r == '<'
	}
	return lessThans[r]
}

// startsFenceName reads s only as far as its folded prefix could still become a fence name.
func startsFenceName(s string) bool {
	var buf [32]byte
	name := buf[:0]
	for _, r := range s {
		switch {
		case ignorable(r):
			continue
		case len(name) == 0 && (r == '/' || r == '／' || r == '⁄' || r == '∕'):
			continue
		}
		name = appendFold(name, r)
		possible := false
		for _, n := range foldedNames {
			if len(name) >= len(n) {
				if string(name[:len(n)]) == n {
					return true
				}
			} else if n[:len(name)] == string(name) {
				possible = true
			}
		}
		if !possible {
			return false
		}
	}
	return false
}

func ignorable(r rune) bool {
	if r < utf8.RuneSelf {
		return r <= ' ' || r == 0x7f
	}
	return unicode.IsSpace(r) || unicode.IsControl(r) || r == 0x2800 || // Braille blank
		unicode.In(r, unicode.Cf, unicode.Mn, unicode.Me, unicode.Z, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

var foldedNames, maxFoldedName = func() ([]string, int) {
	names := make([]string, len(fenceNames))
	longest := 0
	for i, n := range fenceNames {
		names[i] = string(appendFoldString(nil, n))
		longest = max(longest, len(names[i]))
	}
	return names, longest
}()

// appendFold appends r's skeleton, in the spirit of UTS #39: look-alikes become their prototypes,
// compatibility forms (fullwidth, mathematical) and accents are taken apart, and letters that are
// confusable in ASCII (I, l, 1; O, 0; m, rn) share one form. Case is ignored.
func appendFold(dst []byte, r rune) []byte {
	if r < utf8.RuneSelf {
		return appendFoldASCII(dst, r)
	}
	if p, ok := lookAlikes[r]; ok {
		return appendFoldString(dst, p)
	}
	if p, ok := confusables[r]; ok {
		return appendFoldString(dst, p)
	}
	var enc [utf8.UTFMax]byte
	dec := norm.NFKD.Properties(utf8.AppendRune(enc[:0], r)).Decomposition()
	if dec == nil {
		dec = utf8.AppendRune(enc[:0], r)
	}
	for _, d := range string(dec) {
		if len(dst) > maxFoldedName { // already longer than any fence name; U+FDFA decomposes to 18 letters
			break
		}
		if d < utf8.RuneSelf {
			dst = appendFoldASCII(dst, d)
			continue
		}
		if unicode.In(d, unicode.Mn, unicode.Me) {
			continue
		}
		if p, ok := confusables[d]; ok {
			dst = appendFoldString(dst, p)
		} else if p, ok := confusables[unicode.ToLower(d)]; ok {
			dst = appendFoldString(dst, p)
		} else {
			dst = utf8.AppendRune(dst, unicode.ToLower(d))
		}
	}
	return dst
}

// lookAlikes are look-alikes UTS #39 doesn't map to Latin letters but that pass for them in many fonts.
var lookAlikes = map[rune]string{
	'м': "m", 'п': "n", 'т': "t",
	'ᴅ': "d", 'ᴇ': "e", 'ɢ': "g", 'ʟ': "l", 'ᴍ': "m", 'ɴ': "n", 'ʀ': "r", 'ᴛ': "t", // small capitals
}

// appendFoldString appends the skeleton of ASCII s.
func appendFoldString(dst []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		dst = appendFoldASCII(dst, rune(s[i]))
	}
	return dst
}

func appendFoldASCII(dst []byte, r rune) []byte {
	switch r {
	case 'i', 'I', '1', '|':
		return append(dst, 'l')
	case '0', 'O':
		return append(dst, 'o')
	case 'm', 'M':
		return append(dst, 'r', 'n')
	}
	if 'A' <= r && r <= 'Z' {
		r += 'a' - 'A'
	}
	return append(dst, byte(r))
}
