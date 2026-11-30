package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/xaroth/speki/document"
)

// defaultKeys are the frontmatter keys every listed vault may use.
var defaultKeys = []string{
	"name",
	"description",
	"license",
	"compatibility",
	"metadata",
	"when_to_use",
	"disable-model-invocation",
	"user-invocable",
	"argument-hint",
	"arguments",
}

// reservedMetadata starts the metadata keys the MCP skills extension keeps for itself.
const reservedMetadata = "io.modelcontextprotocol/"

const maxDescription = 1024

// maxSafeInt is the largest integer a JSON number holds exactly in JavaScript.
const maxSafeInt = 1<<53 - 1

// decimal is the one integer form every YAML parser reads the same way.
var decimal = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

// safeKey is a key that may be named in a problem.
var safeKey = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,64}$`)

// boolWords are the plain words YAML 1.1 parsers read as booleans.
var boolWords = []string{"y", "n", "yes", "no", "on", "off", "true", "false"}

// notText matches the plain scalars that YAML 1.1 parsers, js-yaml or gray-matter read as something other
// than text, though this parser may read them as text: nulls, integers and floats in every base and in
// sexagesimal, timestamps, and the merge and value keys.
var notText = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`~|null|Null|NULL`,
	`[-+]?0b[01_]+`,
	`[-+]?0o?[0-7_]+`,
	`[-+]?(?:0|[1-9][0-9_]*)`,
	`[-+]?0x[0-9a-fA-F_]+`,
	`[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+`,
	`[-+]?[0-9][0-9_]*\.[0-9_]*(?:[eE][-+]?[0-9]+)?`,
	`[-+]?\.[0-9][0-9_]*(?:[eE][-+]?[0-9]+)?`,
	`[-+]?[0-9][0-9_]*[eE][-+]?[0-9]+`,
	`[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*`,
	`[-+]?\.(?:inf|Inf|INF)`,
	`\.(?:nan|NaN|NAN)`,
	`[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}`,
	`[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:[Tt]|[ \t]+)[0-9]{1,2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9]{1,2}(?::[0-9]{2})?))?`,
	`<<|=`,
}, "|") + `)$`)

// skillFrontmatter is what a valid SKILL.md frontmatter gives the catalog.
type skillFrontmatter struct {
	description string
	json        json.RawMessage
}

// readFrontmatter checks SKILL.md's frontmatter. It returns nil with the problems when there are any.
func readFrontmatter(raw []byte, folderName string, allow []string, lim limits) (*skillFrontmatter, []lineProblem) {
	if p := delimiters(raw); p != nil {
		return nil, []lineProblem{*p}
	}
	fm, err := document.ReadFrontmatter(raw)
	if err != nil {
		fe, ok := errors.AsType[*document.FrontmatterError](err)
		if !ok {
			return nil, []lineProblem{{reason: "the frontmatter can't be read"}}
		}
		return nil, []lineProblem{{line: fe.Line, reason: frontmatterReason(fe.Problem, lim)}}
	}
	if fm == nil {
		return nil, []lineProblem{{line: 1, reason: "no frontmatter; start the file with a --- block holding name and description"}}
	}
	if fm.Size > lim.frontmatter {
		return nil, []lineProblem{{reason: "the frontmatter is over the limit of " + size(int64(lim.frontmatter))}}
	}
	if fm.Comments {
		return nil, []lineProblem{{reason: "YAML comments aren't allowed in the frontmatter: GitHub doesn't show them"}}
	}

	c := &checker{}
	root := fm.Node
	var name, description *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		if !c.key("", key) {
			continue
		}
		k := key.Value
		if !slices.Contains(defaultKeys, k) && !slices.Contains(allow, k) {
			if safeKey.MatchString(k) {
				c.add(key, fmt.Sprintf("frontmatter key %s isn't allowed; the operator can allow it for this vault", k))
			} else {
				c.add(key, "a frontmatter key isn't allowed; the operator can allow keys for this vault")
			}
			continue
		}
		c.value(k, value)
		switch k {
		case "name":
			name = value
		case "description":
			description = value
		case "metadata":
			c.metadata(value)
		}
	}
	desc := c.nameAndDescription(root, folderName, name, description)
	if len(c.problems) > 0 {
		return nil, c.problems
	}
	out, err := toJSON(root)
	if err != nil { // the checks above leave only values JSON can hold
		return nil, []lineProblem{{reason: "the frontmatter can't be written as JSON"}}
	}
	return &skillFrontmatter{description: desc, json: out}, nil
}

// delimiters checks what document's parser accepts but a skill may not: a block closed by ... or not at
// all, a --- anywhere inside it, since some hosts end the block at the first --- they find, and lines
// starting with ..., even indented. It returns nil when raw has no block.
func delimiters(raw []byte) *lineProblem {
	lines := strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n")
	if strings.TrimSuffix(lines[0], "\r") != "---" {
		return nil
	}
	for i := 1; i < len(lines); i++ {
		l := strings.TrimSuffix(lines[i], "\r")
		switch {
		case l == "---":
			return nil
		case l == "...":
			return &lineProblem{line: i + 1, reason: "close the frontmatter with ---, not ..."}
		case strings.Contains(l, "---"):
			return &lineProblem{line: i + 1, reason: "--- isn't allowed inside the frontmatter: some hosts end the frontmatter at the first ---"}
		case strings.HasPrefix(strings.TrimLeft(l, " \t"), "..."):
			return &lineProblem{line: i + 1, reason: "a frontmatter line starts with ..., which some parsers read as the end of the frontmatter"}
		}
	}
	return &lineProblem{line: 1, reason: "the frontmatter has no closing --- line"}
}

func frontmatterReason(p document.FrontmatterProblem, lim limits) string {
	switch p {
	case document.FrontmatterTooLarge:
		return "the frontmatter is over the limit of " + size(int64(lim.frontmatter))
	case document.FrontmatterSyntax:
		return "the frontmatter isn't valid YAML"
	case document.FrontmatterManyDocuments:
		return "the frontmatter holds more than one YAML document; make sure the closing line is exactly ---"
	case document.FrontmatterNotMapping:
		return "the frontmatter must be a list of key: value lines"
	case document.FrontmatterAnchors:
		return "YAML anchors and aliases aren't allowed in the frontmatter"
	case document.FrontmatterKeyNotText:
		return "frontmatter keys must be text"
	case document.FrontmatterDuplicateKey:
		return "a frontmatter key appears more than once"
	default:
		return "the frontmatter can't be read"
	}
}

// checker collects frontmatter problems.
type checker struct {
	problems []lineProblem
}

func (c *checker) add(n *yaml.Node, reason string) {
	c.problems = append(c.problems, lineProblem{line: n.Line + 1, reason: reason})
}

func (c *checker) addf(n *yaml.Node, label, format string, args ...any) {
	c.add(n, "frontmatter "+label+": "+fmt.Sprintf(format, args...))
}

// key checks a mapping key under label and reports whether it's usable text.
func (c *checker) key(label string, n *yaml.Node) bool {
	where := "frontmatter: "
	if label != "" {
		where = "frontmatter " + label + ": "
	}
	switch {
	case n.Kind != yaml.ScalarNode || n.Style&yaml.TaggedStyle != 0 || n.ShortTag() != "!!str":
		c.add(n, where+"keys must be text")
		return false
	case boolWord(n):
		c.add(n, where+"a key is a word some YAML parsers read as a boolean; quote it")
		return false
	case plainNotText(n):
		c.add(n, where+"some YAML parsers read a key as a number, date or null, not text; quote it")
		return false
	case strings.ContainsFunc(n.Value, refused):
		c.add(n, where+"keys can't hold line breaks or hidden characters")
		return false
	}
	return true
}

// value checks a value at label against the types every YAML parser reads the same way.
func (c *checker) value(label string, n *yaml.Node) {
	if n.Style&yaml.TaggedStyle != 0 {
		c.addf(n, label, "YAML tags aren't allowed")
		return
	}
	switch n.Kind {
	case yaml.ScalarNode:
		c.scalar(label, n)
	case yaml.SequenceNode:
		for i, item := range n.Content {
			c.value(fmt.Sprintf("%s[%d]", label, i), item)
		}
	case yaml.MappingNode:
		seen := make(map[string]bool)
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if !c.key(label, key) {
				continue
			}
			if seen[key.Value] {
				c.addf(key, label, "a key appears more than once")
				continue
			}
			seen[key.Value] = true
			c.value(childLabel(label, key), value)
		}
	default:
		c.addf(n, label, "this kind of value isn't allowed")
	}
}

func (c *checker) scalar(label string, n *yaml.Node) {
	switch n.ShortTag() {
	case "!!str":
		switch {
		case boolWord(n):
			c.addf(n, label, "some YAML parsers read this word as a boolean; quote it, or write true or false")
		case plainNotText(n):
			c.addf(n, label, "some YAML parsers read this as a number, date or null, not text; quote it")
		case strings.ContainsFunc(n.Value, func(r rune) bool { return r != '\n' && refused(r) }):
			c.addf(n, label, "control, format and other hidden characters aren't allowed")
		}
	case "!!bool":
		if n.Value != "true" && n.Value != "false" {
			c.addf(n, label, "write booleans as lower-case true or false")
		}
	case "!!int":
		v, err := strconv.ParseInt(n.Value, 10, 64)
		if !decimal.MatchString(n.Value) || err != nil || v > maxSafeInt || v < -maxSafeInt {
			c.addf(n, label, "integers must be plain decimal within ±(2^53-1); quote the value to keep it as text")
		}
	case "!!float":
		c.addf(n, label, "floats aren't allowed; quote the value")
	case "!!null":
		c.addf(n, label, "empty and null values aren't allowed; give it a value or remove the key")
	case "!!timestamp":
		c.addf(n, label, "dates aren't allowed; quote the value")
	default:
		c.addf(n, label, "this kind of value isn't allowed; quote the value")
	}
}

// boolWord reports whether n is a plain word that YAML 1.1 parsers read as a boolean and this parser reads
// as text.
func boolWord(n *yaml.Node) bool {
	return n.Style == 0 && slices.Contains(boolWords, strings.ToLower(n.Value))
}

// plainNotText reports whether n is a plain scalar this parser reads as text and others read as another
// type.
func plainNotText(n *yaml.Node) bool {
	return n.Style == 0 && notText.MatchString(n.Value)
}

// metadata checks the metadata map's own rules; value types are checked by value.
func (c *checker) metadata(n *yaml.Node) {
	if n.Kind != yaml.MappingNode {
		c.addf(n, "metadata", "must be a map of keys to values")
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i]
		if strings.HasPrefix(key.Value, reservedMetadata) {
			c.addf(key, "metadata", "keys starting with %s are reserved by the MCP skills extension", reservedMetadata)
		}
	}
}

// nameAndDescription checks the two required keys and returns the description.
func (c *checker) nameAndDescription(root *yaml.Node, folderName string, name, description *yaml.Node) string {
	switch {
	case name == nil:
		c.add(root, "frontmatter has no name; set it to the folder's name")
	case name.Kind != yaml.ScalarNode || name.ShortTag() != "!!str":
		c.addf(name, "name", "must be text")
	case name.Value != folderName:
		c.addf(name, "name", "must match the folder's name")
	case !nameRule.MatchString(name.Value) || len(name.Value) > maxName:
		c.addf(name, "name", "must be lower-case letters and digits, in groups joined by single dashes, at most 64 characters")
	}
	switch {
	case description == nil:
		c.add(root, "frontmatter has no description; say what the skill is for")
	case description.Kind != yaml.ScalarNode || description.ShortTag() != "!!str":
		c.addf(description, "description", "must be text")
	case strings.TrimSpace(description.Value) == "":
		c.addf(description, "description", "is empty; say what the skill is for")
	case utf8.RuneCountInString(description.Value) > maxDescription:
		c.addf(description, "description", "longer than 1,024 characters")
	default:
		return description.Value
	}
	return ""
}

// childLabel names a key under label, or its line when the key can't be named.
func childLabel(label string, key *yaml.Node) string {
	if safeKey.MatchString(key.Value) {
		return label + "." + key.Value
	}
	return fmt.Sprintf("%s.(key on line %d)", label, key.Line+1)
}

// toJSON writes a checked node as JSON, keeping key order and the values as written.
func toJSON(root *yaml.Node) (json.RawMessage, error) {
	var buf bytes.Buffer
	err := writeJSON(&buf, root)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJSON(buf *bytes.Buffer, n *yaml.Node) error {
	switch n.Kind {
	case yaml.MappingNode:
		buf.WriteByte('{')
		for i := 0; i+1 < len(n.Content); i += 2 {
			if i > 0 {
				buf.WriteByte(',')
			}
			err := writeString(buf, n.Content[i].Value)
			if err != nil {
				return err
			}
			buf.WriteByte(':')
			err = writeJSON(buf, n.Content[i+1])
			if err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case yaml.SequenceNode:
		buf.WriteByte('[')
		for i, item := range n.Content {
			if i > 0 {
				buf.WriteByte(',')
			}
			err := writeJSON(buf, item)
			if err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str":
			return writeString(buf, n.Value)
		case "!!bool", "!!int":
			buf.WriteString(n.Value) // checked to be true, false or plain decimal
		default:
			return fmt.Errorf("unexpected %s", n.ShortTag())
		}
	default:
		return fmt.Errorf("unexpected node kind %d", n.Kind)
	}
	return nil
}

func writeString(buf *bytes.Buffer, s string) error {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(s)
	if err != nil {
		return err
	}
	buf.Truncate(buf.Len() - 1) // Encode ends with a newline
	return nil
}
