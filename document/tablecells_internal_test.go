package document

import (
	"strings"
	"testing"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// delimiterColumns must take exactly the lines goldmark's table extension takes as delimiter rows, with
// the same width, or a decoy could make the cell check charge a line goldmark then skips. Internal: it
// compares the unexported rule with goldmark's table transformer for every short line over the
// characters that matter.
func TestDelimiterColumnsMatchesGoldmark(t *testing.T) {
	t.Parallel()
	alphabet := []byte{'-', '|', ':', ' ', '\t', '\v', 'x'}
	var lines []string
	var grow func(prefix []byte)
	grow = func(prefix []byte) {
		lines = append(lines, string(prefix))
		if len(prefix) == 5 {
			return
		}
		for _, c := range alphabet {
			grow(append(prefix, c))
		}
	}
	grow(nil)
	for _, line := range lines {
		want := 0
		for k := 1; k <= 6; k++ {
			if goldmarkTableColumns(strings.Repeat("|h", k)+"|\n", line+"\n") == k {
				want = k
				break
			}
		}
		if got := delimiterColumns([]byte(line + "\n")); got != want {
			t.Errorf("delimiterColumns(%q): got %d, want %d", line, got, want)
		}
	}
}

// goldmarkTableColumns runs the table transformer on a paragraph of header and delimiter, and returns the
// columns of the table it builds, or 0.
func goldmarkTableColumns(header, delimiter string) int {
	src := []byte(header + delimiter)
	doc := ast.NewDocument()
	p := ast.NewParagraph()
	p.Lines().Append(text.NewSegment(0, len(header)))
	p.Lines().Append(text.NewSegment(len(header), len(src)))
	doc.AppendChild(doc, p)
	extension.NewTableParagraphTransformer().Transform(p, text.NewReader(src), parser.NewContext())
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if table, ok := n.(*extast.Table); ok {
			return len(table.Alignments)
		}
	}
	return 0
}
