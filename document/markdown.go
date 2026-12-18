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
// for concurrent use, so one is shared.
var markdown = goldmark.New(
	goldmark.WithParser(parser.NewParser(
		parser.WithBlockParsers(parser.DefaultBlockParsers()...),
		parser.WithInlineParsers(parser.DefaultInlineParsers()...),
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

// parseBudget is how long parsing a body's markdown may take. goldmark's link parser is quadratic on
// some inputs ("[a](" repeated), so a hostile file could otherwise hold a write lock or an index build
// for minutes. Real documents up to MaxSize parse in well under a tenth of this.
const parseBudget = 2 * time.Second

// errTooComplex is returned for a body whose markdown can't be parsed within parseBudget.
var errTooComplex = errors.New("the markdown is too complex to parse")

// budgetKey holds the *budget of the parse in progress.
var budgetKey = parser.NewContextKey()

// parseMarkdown collects headings and links from body. bodyLine is the file line the body starts on.
func parseMarkdown(body string, bodyLine int, docPath string) ([]Heading, []Link, error) {
	return parseMarkdownWithin(body, bodyLine, docPath, parseBudget)
}

func parseMarkdownWithin(body string, bodyLine int, docPath string, limit time.Duration) ([]Heading, []Link, error) {
	src := []byte(body)
	b := &budget{deadline: time.Now().Add(limit)}
	pc := parser.NewContext()
	pc.Set(budgetKey, b)
	root := markdown.Parser().Parse(text.NewReader(src), parser.WithContext(pc))
	if b.spent {
		return nil, nil, errTooComplex
	}

	var headings []Heading
	var links []Link
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			if n.Lines().Len() == 0 {
				return ast.WalkSkipChildren, nil // an empty heading has nothing to show or find
			}
			headings = append(headings, Heading{
				Level: n.Level,
				Text:  inlineText(n, src),
				Line:  bodyLine + bytes.Count(src[:n.Lines().At(0).Start], []byte("\n")),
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

// maxRefWork bounds, for one paragraph, the lines that could hold a link reference definition times all
// lines: goldmark extracts definitions in time proportional to that, about 25 ms at this limit.
const maxRefWork = 1 << 22

// paragraphTransformers is goldmark's default, with the link reference transformer bounded.
func paragraphTransformers() []util.PrioritizedValue {
	out := parser.DefaultParagraphTransformers()
	for i, t := range out {
		if t.Value == parser.LinkReferenceParagraphTransformer {
			out[i].Value = boundedRefs{parser.LinkReferenceParagraphTransformer}
		}
	}
	return out
}

// boundedRefs runs the link reference transformer only within the budget and on paragraphs within
// maxRefWork. Otherwise it spends the budget, so the parse fails instead of stalling.
type boundedRefs struct{ parser.ParagraphTransformer }

func (t boundedRefs) Transform(node *ast.Paragraph, reader text.Reader, pc parser.Context) {
	b, _ := pc.Get(budgetKey).(*budget)
	if b != nil {
		if b.spent || time.Now().After(b.deadline) || refCandidates(node, reader.Source())*node.Lines().Len() > maxRefWork {
			b.spent = true
			return
		}
	}
	t.ParagraphTransformer.Transform(node, reader, pc)
}

// refCandidates counts the lines of node holding "]:". A definition's label must end in "]:" on one line.
func refCandidates(node *ast.Paragraph, src []byte) int {
	n := 0
	lines := node.Lines()
	for i := range lines.Len() {
		seg := lines.At(i)
		if bytes.Contains(seg.Value(src), []byte("]:")) {
			n++
		}
	}
	return n
}

// budget tracks the time a parse may still take.
type budget struct {
	deadline time.Time
	calls    int
	spent    bool
}

// exceeded reports whether the deadline has passed. The clock is read every 64 calls; between two reads
// the inline parsers run at most 64 times, each bounded by the size of its paragraph.
func (b *budget) exceeded() bool {
	if b.spent {
		return true
	}
	b.calls++
	if b.calls%64 == 0 && time.Now().After(b.deadline) {
		b.spent = true
	}
	return b.spent
}

// budgetGate runs before every other inline parser. Within budget it declines, so the others run as
// usual. Once the budget is spent it takes each trigger character as plain text, which turns the rest of
// the parse linear. The result is thrown away then, so what it builds doesn't matter.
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

func (budgetGate) Parse(_ ast.Node, block text.Reader, pc parser.Context) ast.Node {
	b, _ := pc.Get(budgetKey).(*budget)
	if b == nil || !b.exceeded() {
		return nil
	}
	_, seg := block.Position()
	block.Advance(1)
	return ast.NewTextSegment(text.NewSegment(seg.Start, seg.Start+1))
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
