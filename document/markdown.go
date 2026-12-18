package document

import (
	"bytes"
	"errors"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// markdown parses GitHub-flavoured markdown plus wikilinks. It holds no state between parses and is safe
// for concurrent use, so one is shared. goldmark is quadratic on some input, so its default inline parsers
// are metered, emphasis is capped and link reference definitions are taken in windows; see budget.
var markdown = goldmark.New(
	goldmark.WithParser(parser.NewParser(
		parser.WithBlockParsers(parser.DefaultBlockParsers()...),
		parser.WithInlineParsers(meteredInlineParsers()...),
		parser.WithParagraphTransformers(paragraphTransformers()...),
	)),
	goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.Linkify),
	goldmark.WithParserOptions(
		parser.WithInlineParsers(
			util.Prioritized(budgetGate{}, 0),
			util.Prioritized(wikiLinkParser{}, 199), // before links (200)
		),
	),
)

// ParseLimit is how long Parse may spend on a body's markdown. The caps in budget stop every input known
// to be slow well before it; the limit is a backstop for ones not known yet.
const ParseLimit = 2 * time.Second

// errTooComplex is returned for a body over one of the caps in budget. It depends on the content only.
var errTooComplex = errors.New("the markdown is too complex to parse")

// ErrTooSlow is returned by Parse for a body that took longer than its time limit. Unlike the other
// errors it depends on the load too, so trying again may work.
var ErrTooSlow = errors.New("the markdown took too long to parse")

// budgetKey holds the *budget of the parse in progress.
var budgetKey = parser.NewContextKey()

const (
	// maxDelimiters is how many emphasis and strikethrough delimiters one block may have; goldmark pairs
	// them in quadratic time. Past it they are plain text.
	maxDelimiters = 1000
	// meterPerByte and meterBase set the work the inline parsers may do, in bytes and lines scanned. Prose,
	// tables and link lists stay under 1 per byte; a paragraph of thousands of lines with a bracket on each
	// can reach a few hundred. At the limit a parse takes under a second.
	meterPerByte = 320
	meterBase    = 1 << 24
	// cellBase plus one per byte of the body is how many table cells a body may have. goldmark pads every
	// row to the header's width, so a wide header over many short rows makes cells the source doesn't
	// hold, about 170 bytes each.
	cellBase = 1 << 16
)

// parseMarkdown collects headings and links from body. bodyLine is the file line the body starts on.
func parseMarkdown(body string, bodyLine int, docPath string, limit time.Duration) ([]Heading, []Link, error) {
	src := []byte(body)
	b := &budget{
		deadline: time.Now().Add(limit),
		work:     meterBase + meterPerByte*len(src),
		cells:    cellBase + len(src),
	}
	pc := parser.NewContext()
	pc.Set(budgetKey, b)
	root := markdown.Parser().Parse(text.NewReader(src), parser.WithContext(pc))
	switch {
	case b.tooComplex:
		return nil, nil, errTooComplex
	case b.timedOut || time.Now().After(b.deadline):
		return nil, nil, ErrTooSlow
	}

	var headings []Heading
	var links []Link
	lineOff, line := 0, bodyLine
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			if n.Lines().Len() == 0 {
				return ast.WalkSkipChildren, nil // an empty heading has nothing to show or find
			}
			// Headings come in source order, so lines are counted on from the previous one.
			start := n.Lines().At(0).Start
			if start < lineOff {
				lineOff, line = 0, bodyLine
			}
			line += bytes.Count(src[lineOff:start], []byte("\n"))
			lineOff = start
			headings = append(headings, Heading{
				Level: n.Level,
				Text:  inlineText(n, src),
				Line:  line,
			})
		case *ast.Link:
			links = append(links, markdownLink(string(n.Destination), inlineText(n, src), docPath))
			return ast.WalkSkipChildren, nil
		case *ast.Image:
			links = append(links, markdownLink(string(n.Destination), inlineText(n, src), docPath))
			return ast.WalkSkipChildren, nil
		case *ast.AutoLink:
			url := string(n.URL(src))
			links = append(links, Link{Target: url, Kind: LinkMarkdown, Text: url})
		case *wikiLink:
			links = append(links, n.link())
		}
		return ast.WalkContinue, nil
	})
	return headings, links, nil
}

// budget is what a parse may still spend. Once tooComplex or timedOut is set, budgetGate turns inline
// parsing off, so the rest of the parse is linear and the result is thrown away.
type budget struct {
	deadline   time.Time
	calls      int
	work       int // bytes the metered inline parsers may still scan
	pending    int // a "<" scan charged unless the parser consumes it
	cells      int // table cells the body may still make
	block      ast.Node
	delimiters int // in block
	tooComplex bool
	timedOut   bool
}

func (b *budget) stopped() bool { return b.tooComplex || b.timedOut }

// check reports whether the parse has stopped. The clock is read every 64 calls; between two reads the
// inline parsers run at most 64 times, each bounded by the meter.
func (b *budget) check() bool {
	b.calls++
	if !b.stopped() && b.calls%64 == 0 && time.Now().After(b.deadline) {
		b.timedOut = true
	}
	return b.stopped()
}

func (b *budget) spend(n int) {
	b.work -= n
	if b.work < 0 {
		b.tooComplex = true
	}
}

// budgetGate runs before every other inline parser. Normally it declines, so the others run as usual. It
// takes over in two cases: delimiters past maxDelimiters in a block become plain text, and once the parse
// has stopped, the rest of each line is plain text.
type budgetGate struct{}

// budgetTriggers is every character an inline parser can trigger on: goldmark dispatches on ASCII
// punctuation and spaces only.
var budgetTriggers = func() []byte {
	var out []byte
	for c := range byte(128) {
		if util.IsPunct(c) || c == ' ' {
			out = append(out, c)
		}
	}
	return out
}()

func (budgetGate) Trigger() []byte { return budgetTriggers }

func (budgetGate) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	b, _ := pc.Get(budgetKey).(*budget)
	if b == nil {
		return nil
	}
	line, seg := block.PeekLine()
	if b.check() {
		return plainText(block, line, seg, len(bytes.TrimRight(line, "\r\n")))
	}
	if c := line[0]; c != '*' && c != '_' && c != '~' {
		return nil
	}
	if parent != b.block {
		b.block, b.delimiters = parent, 0
	}
	b.delimiters++
	if b.delimiters <= maxDelimiters {
		return nil
	}
	// Up to the next character another parser than emphasis or strikethrough may want; linkify starts at
	// a space.
	end := bytes.IndexAny(line[1:], " []!`<\\\r\n")
	if end < 0 {
		end = len(line) - 1
	}
	return plainText(block, line, seg, end+1)
}

// plainText takes the first n bytes of line, at least one, as text.
func plainText(block text.Reader, line []byte, seg text.Segment, n int) ast.Node {
	n = max(n, 1)
	if n > len(line) {
		n = len(line)
	}
	block.Advance(n)
	return ast.NewTextSegment(text.NewSegment(seg.Start, seg.Start+n))
}

// meteredInlineParsers is goldmark's default inline parsers, metered.
func meteredInlineParsers() []util.PrioritizedValue {
	out := parser.DefaultInlineParsers()
	for i, p := range out {
		out[i].Value = metered{p.Value.(parser.InlineParser)}
	}
	return out
}

// metered charges an inline parser's scanning to the budget. The link parser rescans the rest of a
// paragraph from every bracket on some input, which is where most quadratic cases are.
type metered struct{ parser.InlineParser }

func (m metered) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	b, _ := pc.Get(budgetKey).(*budget)
	if b == nil {
		return m.InlineParser.Parse(parent, block, pc)
	}
	if b.stopped() {
		return nil
	}
	lines := parent.Lines()
	size := 0
	if n := lines.Len(); n > 0 {
		size = lines.At(n-1).Stop - lines.At(0).Start
	}
	node := m.InlineParser.Parse(parent, meterReader{Reader: block, b: b, lines: lines.Len(), size: size}, pc)
	b.spend(b.pending)
	b.pending = 0
	return node
}

func (m metered) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	if cb, ok := m.InlineParser.(parser.CloseBlocker); ok {
		cb.CloseBlock(parent, block, pc)
	}
}

// meterReader charges what a call on a block reader costs: bytes advanced, the lines Value walks back from
// the end of the block, a
// closure search that fails runs to the end of the block, and a scan from "<" (a link destination,
// autolink or HTML) that isn't consumed ran to the next ">".
type meterReader struct {
	text.Reader
	b           *budget
	lines, size int
}

func (r meterReader) Advance(n int) {
	r.b.pending = 0
	r.b.spend(n)
	r.Reader.Advance(n)
}

func (r meterReader) Value(seg text.Segment) []byte {
	line, _ := r.Position()
	r.b.spend((r.lines-line)/2 + seg.Len()) // a line step costs about half a scanned byte
	return r.Reader.Value(seg)
}

func (r meterReader) PeekLine() ([]byte, text.Segment) {
	line, seg := r.Reader.PeekLine()
	if len(line) > 0 && line[0] == '<' {
		// These scans stop at ">", or run to the end of the line without one.
		r.b.pending = len(line)
		if i := bytes.IndexByte(line, '>'); i >= 0 {
			r.b.pending = i + 1
		}
	}
	return line, seg
}

func (r meterReader) FindClosure(opener, closer byte, options text.FindClosureOptions) (*text.Segments, bool) {
	segs, found := r.Reader.FindClosure(opener, closer, options)
	if !found {
		r.b.spend(r.size)
	} else if n := segs.Len(); n > 0 {
		r.b.spend(segs.At(n-1).Stop - segs.At(0).Start)
	}
	return segs, found
}

// paragraphTransformers is goldmark's default, with the link reference transformer windowed, and the
// table cell count checked before the table extension's transformer (200) runs.
func paragraphTransformers() []util.PrioritizedValue {
	out := parser.DefaultParagraphTransformers()
	for i, t := range out {
		if t.Value == parser.LinkReferenceParagraphTransformer {
			out[i].Value = boundedRefs{parser.LinkReferenceParagraphTransformer}
		}
	}
	return append(out, util.Prioritized(tableCells{}, 199))
}

// tableCells charges the cells a table would get, its delimiter row's width times its rows, to the budget.
// Past it the parse is too complex, and the paragraph is dropped so the table is never built. The table
// extension builds from the first line it takes as a delimiter row, or from none, so the rule here must
// be exactly its own.
type tableCells struct{}

func (tableCells) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	b, _ := pc.Get(budgetKey).(*budget)
	if b == nil {
		return
	}
	lines := node.Lines()
	src := reader.Source()
	for i := 1; i < lines.Len(); i++ {
		seg := lines.At(i)
		cols := delimiterColumns(seg.Value(src))
		if cols == 0 {
			continue
		}
		b.cells -= cols * (lines.Len() - i + 1)
		if b.cells < 0 {
			b.tooComplex = true
			node.Parent().RemoveChild(node.Parent(), node)
		}
		return
	}
}

// delimiterColumns returns the columns of a table delimiter row like "|---|:-:|", or 0 for a line that
// isn't one. It follows goldmark's isTableDelim and parseDelimiter.
func delimiterColumns(line []byte) int {
	if w, _ := util.IndentWidth(line, 0); w > 3 {
		return 0
	}
	allDashes := true
	for _, c := range line {
		if c != '-' {
			allDashes = false
		}
		if !util.IsSpace(c) && c != '-' && c != '|' && c != ':' {
			return 0
		}
	}
	if allDashes {
		return 0
	}
	cols := bytes.Split(line, []byte("|"))
	if util.IsBlank(cols[0]) {
		cols = cols[1:]
	}
	if len(cols) > 0 && util.IsBlank(cols[len(cols)-1]) {
		cols = cols[:len(cols)-1]
	}
	for _, col := range cols {
		if !delimiterColumn(col) {
			return 0
		}
	}
	return len(cols)
}

// delimiterColumn matches goldmark's column patterns together: ^\s*:?-+:?\s*$, where \s is RE2's.
func delimiterColumn(col []byte) bool {
	col = bytes.Trim(col, " \t\n\f\r")
	col = bytes.TrimPrefix(col, []byte(":"))
	col = bytes.TrimSuffix(col, []byte(":"))
	return len(col) > 0 && len(bytes.Trim(col, "-")) == 0
}

// boundedRefs runs the link reference transformer on at most refWindow lines at a time. goldmark takes
// time proportional to the definitions it finds times the paragraph's lines; in windows that is linear.
// A definition split across two windows is cut at the boundary, which takes a paragraph of over refWindow
// lines that starts with definitions.
type boundedRefs struct{ parser.ParagraphTransformer }

const refWindow = 1024

func (t boundedRefs) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	all := node.Lines()
	if all.Len() <= refWindow {
		t.ParagraphTransformer.Transform(node, reader, pc)
		return
	}
	parent := node.Parent()
	for i := 0; i < all.Len(); i += refWindow {
		window := ast.NewParagraph()
		lines := text.NewSegments()
		lines.AppendAll(all.Sliced(i, min(i+refWindow, all.Len())))
		window.SetLines(lines)
		window.SetBlankPreviousLines(i == 0 && node.HasBlankPreviousLines())
		parent.InsertBefore(parent, node, window)
		t.ParagraphTransformer.Transform(window, reader, pc)
		if window.Parent() == nil {
			continue // all definitions
		}
		rest := text.NewSegments()
		rest.AppendAll(window.Lines().Sliced(0, window.Lines().Len()))
		rest.AppendAll(all.Sliced(min(i+refWindow, all.Len()), all.Len()))
		parent.RemoveChild(parent, window)
		node.SetLines(rest)
		return
	}
	parent.RemoveChild(parent, node)
}

func inlineText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch c := c.(type) {
		case *ast.Text:
			b.Write(c.Segment.Value(src))
			if c.SoftLineBreak() || c.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(c.Value)
		case *ast.AutoLink:
			b.Write(c.Label(src))
		case *wikiLink:
			b.WriteString(c.label())
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}

// wikiLink is an Obsidian-style [[target#fragment|label]] link.
type wikiLink struct {
	ast.BaseInline
	target, fragment, text string
}

var kindWikiLink = ast.NewNodeKind("WikiLink")

func (n *wikiLink) Kind() ast.NodeKind { return kindWikiLink }

func (n *wikiLink) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Target": n.target}, nil)
}

func (n *wikiLink) label() string {
	if n.text != "" {
		return n.text
	}
	return n.target
}

func (n *wikiLink) link() Link {
	raw := n.target
	if n.fragment != "" {
		raw += "#" + n.fragment
	}
	if n.text != "" {
		raw += "|" + n.text
	}
	return Link{
		Target:    "[[" + raw + "]]",
		Candidate: wikiCandidate(n.target),
		Kind:      LinkWiki,
		Text:      n.label(),
	}
}

// wikiLinkParser recognises [[...]] and Obsidian embeds ![[...]] on one line. Anything else is left to
// the regular link parser.
type wikiLinkParser struct{}

func (wikiLinkParser) Trigger() []byte { return []byte{'[', '!'} }

func (wikiLinkParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, _ := block.PeekLine()
	start := 2
	if bytes.HasPrefix(line, []byte("!")) {
		start = 3
	}
	if !bytes.HasPrefix(line[start-2:], []byte("[[")) {
		return nil
	}
	// The target can't hold brackets, so the first one must start "]]". Stopping there keeps a line of
	// many "[[" linear.
	end := bytes.IndexAny(line[start:], "[]")
	if end <= 0 || !bytes.HasPrefix(line[start+end:], []byte("]]")) {
		return nil
	}
	end += start
	inner := string(line[start:end])
	if strings.ContainsRune(inner, '\n') {
		return nil
	}
	block.Advance(end + 2)

	// Inside tables Obsidian escapes the separator as \|.
	inner = strings.ReplaceAll(inner, `\|`, "|")
	n := &wikiLink{}
	inner, n.text, _ = strings.Cut(inner, "|")
	n.target, n.fragment, _ = strings.Cut(inner, "#")
	n.target = strings.TrimSpace(n.target)
	n.text = strings.TrimSpace(n.text)
	return n
}
