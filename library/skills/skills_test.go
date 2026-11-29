package skills_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/xaroth/speki/library/skills"
)

func TestValidate_fixtures(t *testing.T) {
	t.Parallel()
	res, err := skills.Validate(loadVault(t, "vault", "allowed-tools"))
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, s := range res.Skills {
		names = append(names, s.Name)
	}
	if diff := cmp.Diff([]string{"all-keys", "basic", "crlf"}, names); diff != "" {
		t.Errorf("valid skills (-want +got):\n%s", diff)
	}

	frontmatter := func(folder string, line int, reason string) skills.Problem {
		return skills.Problem{
			Folder: ".skills/" + folder,
			File:   ".skills/" + folder + "/SKILL.md",
			Line:   line,
			Reason: reason,
		}
	}
	const boolWord = "some YAML parsers read this word as a boolean; quote it, or write true or false"
	const lowerBool = "write booleans as lower-case true or false"
	const badInt = "integers must be plain decimal within ±(2^53-1); quote the value to keep it as text"
	const null = "empty and null values aren't allowed; give it a value or remove the key"
	const float = "floats aren't allowed; quote the value"
	const hidden = "line breaks, control and format characters aren't allowed"
	want := []skills.Problem{
		{Folder: ".skills", File: ".skills/SKILL.md", Reason: "a skill needs its own folder: move it to .skills/<name>/SKILL.md"},
		{Folder: ".skills/Bad_Name", Reason: "the folder name must be lower-case letters and digits, in groups joined by single dashes, at most 64 characters"},
		frontmatter("anchors", 0, "YAML anchors and aliases aren't allowed in the frontmatter"),
		{Folder: ".skills/bad-path", File: ".skills/bad-path/my%20notes.md", Reason: "the path may hold only letters A-Z and a-z, digits, '.', '_', '-' and '/'; rename it"},
		frontmatter("bad-values", 5, "frontmatter metadata.empty: "+null),
		frontmatter("bad-values", 6, "frontmatter metadata.null-word: "+null),
		frontmatter("bad-values", 7, "frontmatter metadata.tilde: "+null),
		frontmatter("bad-values", 8, "frontmatter metadata.float: "+float),
		frontmatter("bad-values", 9, "frontmatter metadata.exponent: "+float),
		frontmatter("bad-values", 10, "frontmatter metadata.infinity: "+float),
		frontmatter("bad-values", 11, "frontmatter metadata.date: dates aren't allowed; quote the value"),
		frontmatter("bad-values", 12, "frontmatter metadata.tagged: YAML tags aren't allowed"),
		frontmatter("bad-values", 13, "frontmatter metadata.hex: "+badInt),
		frontmatter("bad-values", 14, "frontmatter metadata.octal: "+badInt),
		frontmatter("bad-values", 15, "frontmatter metadata.underscore: "+badInt),
		frontmatter("bad-values", 16, "frontmatter metadata.plus: "+badInt),
		frontmatter("bad-values", 17, "frontmatter metadata.big: "+badInt),
		frontmatter("bad-values", 18, "frontmatter metadata.hidden: "+hidden),
		frontmatter("bad-values", 19, "frontmatter metadata.newline: "+hidden),
		frontmatter("bad-values", 20, "frontmatter metadata: keys must be text"),
		frontmatter("bad-values", 21, "frontmatter metadata: a key is a word some YAML parsers read as a boolean; quote it"),
		frontmatter("bad-values", 24, "frontmatter metadata.nested: a key appears more than once"),
		frontmatter("bad-yaml", 3, "the frontmatter isn't valid YAML"),
		frontmatter("bang-command", 6, "! followed by a backtick runs a command on some hosts; put a space between them"),
		frontmatter("bang-fence", 6, "a code fence starting with ! runs a command on some hosts; remove the !"),
		{Folder: ".skills/binary", File: ".skills/binary/data.md", Reason: "not UTF-8 text"},
		frontmatter("bom", 1, "starts with a byte order mark; save the file without one"),
		frontmatter("booleans", 9, "frontmatter metadata.plain-y: "+boolWord),
		frontmatter("booleans", 10, "frontmatter metadata.upper-y: "+boolWord),
		frontmatter("booleans", 11, "frontmatter metadata.plain-n: "+boolWord),
		frontmatter("booleans", 12, "frontmatter metadata.plain-yes: "+boolWord),
		frontmatter("booleans", 13, "frontmatter metadata.title-yes: "+boolWord),
		frontmatter("booleans", 14, "frontmatter metadata.upper-no: "+boolWord),
		frontmatter("booleans", 15, "frontmatter metadata.plain-on: "+boolWord),
		frontmatter("booleans", 16, "frontmatter metadata.title-off: "+boolWord),
		frontmatter("booleans", 17, "frontmatter metadata.title-true: "+lowerBool),
		frontmatter("booleans", 18, "frontmatter metadata.upper-false: "+lowerBool),
		frontmatter("booleans", 19, "frontmatter metadata.mixed-true: "+boolWord),
		frontmatter("denied-key", 4, "frontmatter key hooks isn't allowed; the operator can allow it for this vault"),
		frontmatter("empty-description", 3, "frontmatter description: is empty; say what the skill is for"),
		frontmatter("footnote", 8, "footnote definitions aren't allowed; use inline links"),
		frontmatter("hidden-char", 7, "control or format character U+202E; these can hide or reorder text, remove it"),
		{Folder: ".skills/html-comment", File: ".skills/html-comment/notes.md", Line: 4, Reason: "HTML comments (<!--) aren't allowed; write &lt;!-- in examples"},
		frontmatter("large-frontmatter", 0, "the frontmatter is over the limit of 8 KiB"),
		{Folder: ".skills/lfs", File: ".skills/lfs/big.md", Reason: "a Git LFS pointer; commit the file itself, outside LFS"},
		frontmatter("link-definition", 8, "link reference definitions aren't allowed; use inline links"),
		frontmatter("lone-cr", 6, "control or format character U+000D; these can hide or reorder text, remove it"),
		frontmatter("long-description", 3, "frontmatter description: longer than 1,024 characters"),
		frontmatter("metadata-list", 5, "frontmatter metadata: must be a map of keys to values"),
		frontmatter("name-mismatch", 2, "frontmatter name: must match the folder's name"),
		frontmatter("no-description", 2, "frontmatter has no description; say what the skill is for"),
		frontmatter("no-frontmatter", 1, "no frontmatter; start the file with a --- block holding name and description"),
		{Folder: ".skills/no-skill", Reason: "no SKILL.md directly in the folder"},
		{Folder: ".skills/not-md", File: ".skills/not-md/run.sh", Reason: "only .md files are allowed in a skill"},
		frontmatter("reserved-metadata", 5, "frontmatter metadata: keys starting with io.modelcontextprotocol/ are reserved by the MCP skills extension"),
		frontmatter("tag-char", 6, "control or format character U+E0041; these can hide or reorder text, remove it"),
	}
	if diff := cmp.Diff(want, res.Problems); diff != "" {
		t.Errorf("problems (-want +got):\n%s", diff)
	}
}

func TestValidate_manifest(t *testing.T) {
	t.Parallel()
	in := loadVault(t, "vault")
	var basic []skills.Entry
	for _, e := range in.Entries {
		if strings.HasPrefix(e.Path, ".skills/basic/") {
			basic = append(basic, e)
		}
	}
	in.Entries = basic
	res, err := skills.Validate(in)
	if err != nil {
		t.Fatal(err)
	}
	want := skills.Result{Skills: []skills.Skill{{
		Name:        "basic",
		Description: "Use when you need a basic example.",
		Frontmatter: json.RawMessage(`{"name":"basic","description":"Use when you need a basic example."}`),
		Version:     "tree:.skills/basic",
		Files: []skills.File{
			{
				Path:   "SKILL.md",
				Size:   111,
				Digest: "sha256:095b41cf08404afe37188c7a30e2fc89381bf37feaa5b16884991fda46c3c093",
				SHA:    "6a4ea51099ddf6970a8195a573013f8deb3dcd2b",
			},
			{
				Path:   "deep/SKILL.md",
				Size:   86,
				Digest: "sha256:4daacf8f0ba2ea2da106db98b2295e430c052247f461befe0bd85c3e3b158323",
				SHA:    "30d183007c3860bbcea2390b6e1cb0910d517425",
			},
			{
				Path:   "refs/guide.md",
				Size:   19,
				Digest: "sha256:6cd3dbf68dd4a6304cd21e6cc2cd1659c55d813f05e0691b8a8dd56fd0b6e88d",
				SHA:    "82f618c1e2e9ed830f1deae76381a59cfce28ff7",
			},
		},
	}}}
	if diff := cmp.Diff(want, res); diff != "" {
		t.Errorf("Validate (-want +got):\n%s", diff)
	}
}

// TestValidate_values checks the frontmatter JSON against what a JavaScript YAML parser reads from the
// same file, checked in as values.json.
func TestValidate_values(t *testing.T) {
	t.Parallel()
	res, err := skills.Validate(loadVault(t, "values"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Problems) > 0 || len(res.Skills) != 1 {
		t.Fatalf("got %d skills and problems %v, want one skill", len(res.Skills), res.Problems)
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "values", "values.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	err = json.Compact(&want, raw)
	if err != nil {
		t.Fatal(err)
	}
	// Byte for byte, so key order and number forms are kept too.
	if diff := cmp.Diff(want.String(), string(res.Skills[0].Frontmatter)); diff != "" {
		t.Errorf("frontmatter JSON (-want +got):\n%s", diff)
	}
}

func TestValidate_beforeRead(t *testing.T) {
	t.Parallel()
	skill := skills.Entry{Path: ".skills/a/SKILL.md", Kind: skills.KindFile, Size: 10}
	many := []skills.Entry{skill}
	for i := range 512 {
		many = append(many, skills.Entry{Path: fmt.Sprintf(".skills/a/f%03d.md", i), Kind: skills.KindFile, Size: 1})
	}
	testCases := []struct {
		name    string
		entries []skills.Entry
		want    []skills.Problem
	}{
		{
			name:    "symlink",
			entries: []skills.Entry{skill, {Path: ".skills/a/link.md", Kind: skills.KindSymlink, Size: 5}},
			want:    []skills.Problem{{Folder: ".skills/a", File: ".skills/a/link.md", Reason: "symlinks aren't allowed; commit the file itself"}},
		},
		{
			name:    "submodule",
			entries: []skills.Entry{skill, {Path: ".skills/a/sub", Kind: skills.KindSubmodule}},
			want:    []skills.Problem{{Folder: ".skills/a", File: ".skills/a/sub", Reason: "submodules aren't allowed"}},
		},
		{
			name:    "file over 1 MiB",
			entries: []skills.Entry{skill, {Path: ".skills/a/big.md", Kind: skills.KindFile, Size: 1<<20 + 1}},
			want:    []skills.Problem{{Folder: ".skills/a", File: ".skills/a/big.md", Reason: "over the limit of 1 MiB per file"}},
		},
		{
			name:    "more than 512 files",
			entries: many,
			want:    []skills.Problem{{Folder: ".skills/a", Reason: "over the limit of 512 files per skill"}},
		},
		{
			name: "skill over 16 MiB",
			entries: func() []skills.Entry {
				out := []skills.Entry{skill}
				for i := range 17 {
					out = append(out, skills.Entry{Path: fmt.Sprintf(".skills/a/f%d.md", i), Kind: skills.KindFile, Size: 1 << 20})
				}
				return out
			}(),
			want: []skills.Problem{{Folder: ".skills/a", Reason: "over the limit of 16 MiB of files per skill"}},
		},
		{
			name:    "folder name over 64 characters",
			entries: []skills.Entry{{Path: ".skills/" + strings.Repeat("a", 65) + "/SKILL.md", Kind: skills.KindFile, Size: 10}},
			want: []skills.Problem{{
				Folder: ".skills/" + strings.Repeat("a", 65),
				Reason: "the folder name must be lower-case letters and digits, in groups joined by single dashes, at most 64 characters",
			}},
		},
		{
			name:    "path outside the charset is shown encoded",
			entries: []skills.Entry{skill, {Path: ".skills/a/café\n.md", Kind: skills.KindFile, Size: 5}},
			want: []skills.Problem{{
				Folder: ".skills/a",
				File:   ".skills/a/caf%C3%A9%0A.md",
				Reason: "the path may hold only letters A-Z and a-z, digits, '.', '_', '-' and '/'; rename it",
			}},
		},
		{
			name:    "dot-dot segment",
			entries: []skills.Entry{skill, {Path: ".skills/a/../b.md", Kind: skills.KindFile, Size: 5}},
			want: []skills.Problem{{
				Folder: ".skills/a",
				File:   ".skills/a/../b.md",
				Reason: "the path may hold only letters A-Z and a-z, digits, '.', '_', '-' and '/'; rename it",
			}},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			res, err := skills.Validate(skills.Input{Entries: testCase.entries, Read: noRead(t)})
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(skills.Result{Problems: testCase.want}, res); diff != "" {
				t.Errorf("Validate (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidate_errors(t *testing.T) {
	t.Parallel()
	errRead := errors.New("read failed")
	errVersion := errors.New("no tree")
	skill := []byte("---\nname: a\ndescription: A.\n---\n")
	entry := skills.Entry{Path: ".skills/a/SKILL.md", Kind: skills.KindFile, Size: int64(len(skill))}
	testCases := []struct {
		name    string
		in      skills.Input
		want    error
		wantMsg string
	}{
		{
			name:    "entry outside .skills",
			in:      skills.Input{Entries: []skills.Entry{{Path: "docs/a.md", Kind: skills.KindFile}}, Read: noRead(t)},
			wantMsg: "entry docs/a.md: not under .skills",
		},
		{
			name: "read fails",
			in: skills.Input{
				Entries: []skills.Entry{entry},
				Read:    func(skills.Entry) ([]byte, error) { return nil, errRead },
			},
			want: errRead,
		},
		{
			name: "size differs from the bytes",
			in: skills.Input{
				Entries: []skills.Entry{entry},
				Read:    func(skills.Entry) ([]byte, error) { return skill[1:], nil },
			},
			want: skills.ErrSize,
		},
		{
			name: "version fails",
			in: skills.Input{
				Entries: []skills.Entry{entry},
				Read:    func(skills.Entry) ([]byte, error) { return skill, nil },
				Version: func(string) (string, error) { return "", errVersion },
			},
			want: errVersion,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, err := skills.Validate(testCase.in)
			if err == nil {
				t.Fatal("got no error")
			}
			if testCase.want != nil && !errors.Is(err, testCase.want) {
				t.Errorf("got %v, want %v", err, testCase.want)
			}
			if testCase.wantMsg != "" && err.Error() != testCase.wantMsg {
				t.Errorf("got %q, want %q", err, testCase.wantMsg)
			}
		})
	}
}

func TestValidate_noVersion(t *testing.T) {
	t.Parallel()
	raw := []byte("---\nname: a\ndescription: A.\n---\n")
	res, err := skills.Validate(skills.Input{
		Entries: []skills.Entry{{Path: ".skills/a/SKILL.md", Kind: skills.KindExecutable, Size: int64(len(raw))}},
		Read:    func(skills.Entry) ([]byte, error) { return raw, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skills) != 1 || res.Skills[0].Version != "" {
		t.Errorf("got %+v, want one skill without a version", res)
	}
}

func TestProblem_String(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name string
		p    skills.Problem
		want string
	}{
		{name: "folder", p: skills.Problem{Folder: ".skills/a", Reason: "r"}, want: ".skills/a: r"},
		{name: "file", p: skills.Problem{Folder: ".skills/a", File: ".skills/a/b.md", Reason: "r"}, want: ".skills/a/b.md: r"},
		{name: "line", p: skills.Problem{Folder: ".skills/a", File: ".skills/a/b.md", Line: 3, Reason: "r"}, want: ".skills/a/b.md:3: r"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if got := testCase.p.String(); got != testCase.want {
				t.Errorf("got %q, want %q", got, testCase.want)
			}
		})
	}
}
