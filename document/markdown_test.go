package document_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/xaroth/speki/document"
)

func TestHeadings(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name string
		raw  []byte
		want []document.Heading
	}{
		{
			name: "atx, setext and inline markup",
			raw:  []byte("---\ntitle: T\n---\n\n# One\n\nText\n\n## Two *em* `code`\n\nSetext\n------\n\n```\n# not a heading\n```\n"),
			want: []document.Heading{
				{Level: 1, Text: "One", Line: 5},
				{Level: 2, Text: "Two em code", Line: 9},
				{Level: 2, Text: "Setext", Line: 11},
			},
		},
		{
			name: "empty headings are skipped",
			raw:  []byte("#\n\ntext\n\n##\n\n## Real\n"),
			want: []document.Heading{{Level: 2, Text: "Real", Line: 7}},
		},
		{
			name: "lines counted with CRLF",
			raw:  readFixture(t, "crlf.md"),
			want: []document.Heading{{Level: 1, Text: "Heading", Line: 6}},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			d := mustParse(t, "x.md", testCase.raw)
			if diff := cmp.Diff(testCase.want, d.Headings); diff != "" {
				t.Errorf("headings (-want +got):\n%s", diff)
			}
		})
	}
}

func TestWikiLinkParsing(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name string
		want []document.Link
	}{
		{"[[A Note]]", []document.Link{{Target: "[[A Note]]", Candidate: "a note", Kind: document.LinkWiki, Text: "A Note"}}},
		{"[[a.md|x]]", []document.Link{{Target: "[[a.md|x]]", Candidate: "a", Kind: document.LinkWiki, Text: "x"}}},
		{"`[[in code]]`", nil},
		{"[[]]", nil},
		{"[[open", nil},
		{"[[a]b]]", nil},
		{"[[a[b]]", nil},
		{"[[a]] [[b]]", []document.Link{
			{Target: "[[a]]", Candidate: "a", Kind: document.LinkWiki, Text: "a"},
			{Target: "[[b]]", Candidate: "b", Kind: document.LinkWiki, Text: "b"},
		}},
		{"| a | [[page\\|label]] |\n|---|---|\n| 1 | 2 |", []document.Link{{Target: "[[page|label]]", Candidate: "page", Kind: document.LinkWiki, Text: "label"}}},
		{"![[diagram.png]]", []document.Link{{Target: "[[diagram.png]]", Candidate: "diagram.png", Kind: document.LinkWiki, Text: "diagram.png"}}},
		{"[see [[inner]]](x.md)", []document.Link{{Target: "x.md", Candidate: "x.md", Kind: document.LinkMarkdown, Text: "see inner"}}},
		{"[x](y.md) and [[z]]", []document.Link{
			{Target: "y.md", Candidate: "y.md", Kind: document.LinkMarkdown, Text: "x"},
			{Target: "[[z]]", Candidate: "z", Kind: document.LinkWiki, Text: "z"},
		}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			d := mustParse(t, "doc.md", []byte(testCase.name))
			if diff := cmp.Diff(testCase.want, d.Links, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("links (-want +got):\n%s", diff)
			}
		})
	}
}

// goldmark is quadratic on some inputs. A file near MaxSize must still be parsed, or refused as too
// complex, quickly: before the guards these took from 30 seconds to over 10 minutes. The time limit is set
// far out, so the outcome checked is the deterministic one even under the race detector.
func TestParsePathological(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name        string
		unit        string
		wantComplex bool
	}{
		{name: "nested quotes", unit: ">"},
		{name: "emphasis", unit: "*a"},
		{name: "mixed emphasis", unit: "*a_"},
		{name: "strong and emphasis", unit: "a**b_"},
		{name: "open brackets", unit: "["},
		{name: "open wikilinks", unit: "[["},
		{name: "open reference links", unit: "[a]["},
		{name: "reference definitions", unit: "[a]:\n"},
		{name: "setext headings", unit: "a\n=\n"},
		{name: "unclosed links", unit: "[a](", wantComplex: true},
		{name: "unclosed angle destinations", unit: "[a](<", wantComplex: true},
		{name: "unclosed images", unit: "![a](", wantComplex: true},
		{name: "unclosed links on lines", unit: "\n[a](", wantComplex: true},
		{name: "labels on lines", unit: "[a]\n", wantComplex: true},
		{name: "unclosed html", unit: "<a ", wantComplex: true},
		{name: "rows padded to a wide header", unit: "", wantComplex: true},
		// Lines that look like delimiter rows but that goldmark skips, before the real one.
		{name: "wide table after a split dash decoy", unit: "x\n-||-\n", wantComplex: true},
		{name: "wide table after a spaced dash decoy", unit: "x\n|- -|\n", wantComplex: true},
		{name: "wide table after an inner colon decoy", unit: "x\n|-:-|\n", wantComplex: true},
		{name: "wide table after an indented decoy", unit: "x\n    |-|-|\n", wantComplex: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var raw []byte
			// goldmark pads every row to the header's width: 2,000 columns over 1,000 rows is 11 KB of
			// source and 2 million cells.
			wide := strings.Repeat("|h", 2000) + "|\n" + strings.Repeat("|-", 2000) + "|\n" + strings.Repeat("|x\n", 1000)
			switch {
			case testCase.unit == "":
				raw = []byte(wide)
			case strings.HasPrefix(testCase.name, "wide table"):
				raw = []byte(testCase.unit + wide)
			default:
				raw = []byte(strings.Repeat(testCase.unit, (document.MaxSize-1)/len(testCase.unit)))
			}
			start := time.Now()
			_, err := document.ParseWithin("x.md", raw, time.Hour)
			if elapsed := time.Since(start); elapsed > time.Minute {
				t.Errorf("took %v, want under a minute", elapsed)
			}
			switch {
			case testCase.wantComplex && (err == nil || !strings.Contains(err.Error(), "too complex")):
				t.Errorf("got error %v, want too complex", err)
			case !testCase.wantComplex && err != nil:
				t.Errorf("got error %v, want nil", err)
			}
		})
	}
}

// Large but ordinary input stays usable: the caps count what goldmark actually spends.
func TestParseLargeOrdinary(t *testing.T) {
	t.Parallel()
	defs := func(n int, after string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "[r%d]: https://example.com/%d\n", i, i)
		}
		return b.String() + after
	}
	testCases := []struct {
		name      string
		raw       string
		wantLinks []string
	}{
		{name: "pasted log lines", raw: strings.Repeat("[INFO 12:00:01]: worker started\n", 30000)},
		{
			name:      "large definition block",
			raw:       "[x][r0] and [y][r31999]\n\n" + defs(32000, ""),
			wantLinks: []string{"https://example.com/0", "https://example.com/31999"},
		},
		{
			name:      "text after definitions over several windows",
			raw:       defs(3000, "text [z][r2999]\n"),
			wantLinks: []string{"https://example.com/2999"},
		},
		{
			name:      "links after emphasis past its cap",
			raw:       strings.Repeat("*a* ", 1500) + "[x](y.md) [[z]] *b* https://example.com/u\n",
			wantLinks: []string{"y.md", "[[z]]", "https://example.com/u"},
		},
		{name: "inline html on one long line", raw: strings.Repeat("x <span>y</span> ", 30000) + "\n"},
		{name: "wide table", raw: "|" + strings.Repeat(" h |", 50) + "\n|" + strings.Repeat("---|", 50) + "\n" + strings.Repeat("|"+strings.Repeat(" c |", 50)+"\n", 5000)},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			d, err := document.ParseWithin("x.md", []byte(testCase.raw), time.Hour)
			if err != nil {
				t.Fatalf("Parse: got error %v, want nil", err)
			}
			var got []string
			for _, l := range d.Links {
				got = append(got, l.Target)
			}
			if diff := cmp.Diff(testCase.wantLinks, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("links (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseTimeLimit(t *testing.T) {
	t.Parallel()
	_, err := document.ParseWithin("x.md", []byte(strings.Repeat("Some [text](a.md) here.\n", 1000)), 0)
	if err == nil || !strings.Contains(err.Error(), "took too long") {
		t.Errorf("got error %v, want took too long", err)
	}
}

func TestHeadingLinesMany(t *testing.T) {
	t.Parallel()
	d := mustParse(t, "x.md", []byte("# A\n\n"+strings.Repeat("b\n=\n\n", 5000)+"## Last\n"))
	if got := len(d.Headings); got != 5002 {
		t.Fatalf("got %d headings, want 5002", got)
	}
	want := []document.Heading{{Level: 1, Text: "b", Line: 3 + 3*4999}, {Level: 2, Text: "Last", Line: 3 + 3*5000}}
	if diff := cmp.Diff(want, d.Headings[5000:]); diff != "" {
		t.Errorf("last headings (-want +got):\n%s", diff)
	}
}
