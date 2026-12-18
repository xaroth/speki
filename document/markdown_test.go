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
// complex, within seconds: before the guard these took from 30 seconds to many minutes.
func TestParsePathological(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name        string
		unit        string
		wantComplex bool
	}{
		{name: "nested quotes", unit: ">"},
		{name: "emphasis", unit: "*a"},
		{name: "open brackets", unit: "["},
		{name: "open wikilinks", unit: "[["},
		{name: "unclosed links", unit: "[a](", wantComplex: true},
		{name: "unclosed angle destinations", unit: "[a](<", wantComplex: true},
		{name: "unclosed images", unit: "![a](", wantComplex: true},
		{name: "labels on lines", unit: "[a]\n", wantComplex: true},
		{name: "reference definitions", unit: "[a]:\n", wantComplex: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			raw := []byte(strings.Repeat(testCase.unit, (document.MaxSize-1)/len(testCase.unit)))
			start := time.Now()
			_, err := document.Parse("x.md", raw)
			if elapsed := time.Since(start); elapsed > 10*time.Second {
				t.Errorf("took %v, want under 10s", elapsed)
			}
			if testCase.wantComplex && (err == nil || !strings.Contains(err.Error(), "too complex")) {
				t.Errorf("got error %v, want too complex", err)
			}
		})
	}
}

// Many reference definitions in a paragraph of their own are fine; the bound is on definitions times
// lines.
func TestParseManyReferenceDefinitions(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("[x][r0] and [y][r1999]\n\n")
	for i := range 2000 {
		fmt.Fprintf(&b, "[r%d]: https://example.com/%d\n", i, i)
	}
	d := mustParse(t, "x.md", []byte(b.String()))
	want := []string{"https://example.com/0", "https://example.com/1999"}
	var got []string
	for _, l := range d.Links {
		got = append(got, l.Target)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("links (-want +got):\n%s", diff)
	}
}
