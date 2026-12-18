package mcpserver

import (
	"strings"
	"testing"
)

// fold looks a character up before decomposing or lowercasing it, so every table entry is reached.
func TestConfusablesFoldToTargets(t *testing.T) {
	t.Parallel()
	for r, target := range confusables {
		if _, ok := lookAlikes[r]; ok {
			continue
		}
		if got, want := string(appendFold(nil, r)), string(appendFoldString(nil, target)); got != want {
			t.Errorf("%U folds to %q, want %q", r, got, want)
		}
	}
}

func TestLessThans(t *testing.T) {
	t.Parallel()
	for r := range lessThans {
		s := string(r) + "/document>"
		if got, want := escapeMarkers(s), "&lt;/document>"; got != want {
			t.Errorf("%U: got %q, want %q", r, got, want)
		}
	}
}

func benchmarkEscape(b *testing.B, s string) {
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		escapeMarkers(s)
	}
}

func BenchmarkEscapeMarkers(b *testing.B) {
	const mib = 1 << 20
	b.Run("less-than", func(b *testing.B) { benchmarkEscape(b, strings.Repeat("<", mib)) })
	b.Run("less-than and U+FDFA", func(b *testing.B) { benchmarkEscape(b, strings.Repeat("<\uFDFA", mib/4)) })
	b.Run("less-than and slash", func(b *testing.B) { benchmarkEscape(b, strings.Repeat("</", mib/2)) })
	b.Run("tags", func(b *testing.B) { benchmarkEscape(b, strings.Repeat("<docume ", mib/8)) })
	b.Run("prose", func(b *testing.B) { benchmarkEscape(b, strings.Repeat("Deploys go through the edge proxy. ", mib/35)) })
}
