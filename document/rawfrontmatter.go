package document

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// Frontmatter is a file's frontmatter block, decoded but not interpreted, for callers with their own
// rules for its values.
type Frontmatter struct {
	// Node is the top-level mapping, with unique plain-text keys and no anchors or aliases. Its line
	// numbers count from the line after the opening ---; add 1 for the line in the file.
	Node     *yaml.Node
	Size     int  // bytes between the delimiter lines
	Comments bool // the block holds YAML comments
}

// FrontmatterProblem says why a frontmatter block can't be used.
type FrontmatterProblem int

// The reasons a frontmatter block can't be used.
const (
	FrontmatterTooLarge FrontmatterProblem = iota + 1
	FrontmatterSyntax
	FrontmatterManyDocuments
	FrontmatterNotMapping
	FrontmatterAnchors
	FrontmatterKeyNotText
	FrontmatterDuplicateKey
)

// FrontmatterError is returned by ReadFrontmatter for a block that can't be used. It holds no text from
// the file.
type FrontmatterError struct {
	Problem FrontmatterProblem
	Line    int // in the file, counting from 1; 0 when unknown
}

func (p FrontmatterProblem) String() string {
	switch p {
	case FrontmatterTooLarge:
		return "too large"
	case FrontmatterSyntax:
		return "not valid YAML"
	case FrontmatterManyDocuments:
		return "more than one YAML document"
	case FrontmatterNotMapping:
		return "not a list of properties"
	case FrontmatterAnchors:
		return "anchors or aliases"
	case FrontmatterKeyNotText:
		return "a property name isn't plain text"
	case FrontmatterDuplicateKey:
		return "a key appears more than once"
	default:
		return "unknown problem"
	}
}

func (e *FrontmatterError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("frontmatter: %s on line %d", e.Problem, e.Line)
	}
	return "frontmatter: " + e.Problem.String()
}

// ReadFrontmatter decodes the frontmatter block of raw with the same parser and limits as Parse. It
// returns nil and no error when raw has no block, and a *FrontmatterError when the block can't be used.
func ReadFrontmatter(raw []byte) (*Frontmatter, error) {
	f, _, err := splitFrontmatter(raw)
	if err != nil { // the only error is the size limit
		return nil, &FrontmatterError{Problem: FrontmatterTooLarge}
	}
	if f == nil {
		return nil, nil
	}
	if f.problem != nil {
		return nil, f.problem
	}
	return &Frontmatter{Node: f.node, Size: len(f.content), Comments: hasComments(f.doc)}, nil
}

func hasComments(n *yaml.Node) bool {
	if n.HeadComment != "" || n.LineComment != "" || n.FootComment != "" {
		return true
	}
	return slices.ContainsFunc(n.Content, hasComments)
}

// yamlLine finds the line in a YAML error, counting from the block's first line.
var yamlLine = regexp.MustCompile(`^yaml: line (\d+):`)

// yamlErrorLine returns the file line a YAML error points at, or 0.
func yamlErrorLine(err error) int {
	m := yamlLine.FindStringSubmatch(err.Error())
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return fileLine(&yaml.Node{Line: n})
}

// fileLine is the line of n in the file: the block's content starts on the file's second line.
func fileLine(n *yaml.Node) int {
	return n.Line + 1
}
