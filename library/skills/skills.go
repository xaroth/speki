// Package skills validates the skill folders under a vault's .skills folder and selects the skills a
// user is served. It does no I/O of its own: callers pass the folder's entries and a way to read them,
// so a git mirror and a local folder are checked the same way.
package skills

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Dir is the folder, at a vault's root, that holds its skills.
const Dir = ".skills"

// skillFile is the file that makes a folder under Dir a skill.
const skillFile = "SKILL.md"

// Kind is what a folder entry is.
type Kind int

// The kinds of entries a folder can hold.
const (
	KindFile Kind = iota + 1
	KindExecutable
	KindSymlink
	KindSubmodule
)

// Entry is one entry under Dir, from a git tree or a local folder.
type Entry struct {
	Path string // relative to the vault root, slash-separated, starting with ".skills/"
	Kind Kind
	Size int64
	SHA  string // the git blob SHA; empty when the source has none
}

// Input is everything Validate needs about one vault's skills.
type Input struct {
	Entries []Entry
	// Read returns an entry's bytes. Validate calls it only for entries that passed the kind, path and size
	// checks.
	Read func(Entry) ([]byte, error)
	// Version returns the version of a valid skill's folder (".skills/<name>"), the folder's tree hash for
	// a git source. Nil leaves versions empty.
	Version func(folder string) (string, error)
	// Allow lists the frontmatter keys this vault may use beyond the default set.
	Allow []string
}

// Skill is a valid skill.
type Skill struct {
	Name        string
	Description string
	// Frontmatter is SKILL.md's frontmatter as JSON, with keys in the order written. Served as is.
	Frontmatter json.RawMessage
	Version     string
	Files       []File // every file in the folder, SKILL.md included, by path
}

// File is one file of a skill.
type File struct {
	Path   string // relative to the skill's folder
	Size   int64
	Digest string // "sha256:" and the hex digest of the raw bytes
	SHA    string // the git blob SHA, as given in the Entry
}

// Problem is why a skill folder isn't served. Folder and File hold only characters allowed in skill
// paths, others percent-encoded, and Reason is written by speki, never quoting file content.
type Problem struct {
	Folder string // ".skills/<name>"
	File   string // relative to the vault root; empty when the problem is the folder's
	Line   int    // counting from 1; 0 when the problem isn't on one line
	Reason string
}

func (p Problem) String() string {
	where := p.Folder
	if p.File != "" {
		where = p.File
	}
	if p.Line > 0 {
		where = fmt.Sprintf("%s:%d", where, p.Line)
	}
	return where + ": " + p.Reason
}

// Result is what Validate found.
type Result struct {
	Skills   []Skill   // by name
	Problems []Problem // by folder
}

// limits are the caps on skill files.
type limits struct {
	fileSize    int64
	skillFiles  int
	skillSize   int64
	vaultSize   int64
	frontmatter int
}

func defaultLimits() limits {
	return limits{
		fileSize:    1 << 20,
		skillFiles:  512,
		skillSize:   16 << 20,
		vaultSize:   64 << 20,
		frontmatter: 8 << 10,
	}
}

// ErrSize is returned when Read gives a different number of bytes than the entry's Size.
var ErrSize = errors.New("entry size doesn't match its bytes")

// Validate checks every folder under Dir and returns the valid skills and the problems with the rest.
// Kinds, paths and sizes are checked before any bytes are read. It fails only on an entry outside Dir or
// an error from Read or Version.
func Validate(in Input) (Result, error) {
	return validate(in, defaultLimits())
}

// folder is a skill folder's entries before checking.
type folder struct {
	name    string
	entries []Entry
	size    int64
}

func validate(in Input, lim limits) (Result, error) {
	folders, problems, err := group(in.Entries)
	if err != nil {
		return Result{}, err
	}
	res := Result{Problems: problems}

	var ready []*folder
	for _, f := range folders {
		ps := precheck(f, lim)
		if len(ps) > 0 {
			res.Problems = append(res.Problems, ps...)
			continue
		}
		ready = append(ready, f)
	}

	var total int64
	for _, f := range ready {
		total += f.size
		if total > lim.vaultSize {
			res.Problems = append(res.Problems, Problem{
				Folder: folderPath(f.name),
				Reason: fmt.Sprintf("over the limit of %s of skill files per vault; skills are counted in name order", size(lim.vaultSize)),
			})
			continue
		}
		s, ps, err := check(in, f, lim)
		if err != nil {
			return Result{}, err
		}
		if len(ps) > 0 {
			res.Problems = append(res.Problems, ps...)
			continue
		}
		res.Skills = append(res.Skills, *s)
	}
	slices.SortStableFunc(res.Problems, func(a, b Problem) int { return strings.Compare(a.Folder, b.Folder) })
	return res, nil
}

// group sorts entries into skill folders, by name. Files directly in Dir belong to no skill and are
// ignored, except a SKILL.md, which is reported. Symlinks and submodules directly in Dir are reported too:
// they may be meant as skill folders, and would otherwise vanish silently.
func group(entries []Entry) ([]*folder, []Problem, error) {
	byName := make(map[string]*folder)
	var problems []Problem
	for _, e := range entries {
		rel, ok := strings.CutPrefix(e.Path, Dir+"/")
		if !ok || rel == "" {
			return nil, nil, fmt.Errorf("entry %s: not under %s", safe(e.Path), Dir)
		}
		name, _, inFolder := strings.Cut(rel, "/")
		if !inFolder {
			if e.Kind != KindFile && e.Kind != KindExecutable {
				problems = append(problems, Problem{
					Folder: safe(e.Path),
					Reason: "skill folders must be plain folders; symlinks and submodules aren't followed",
				})
				continue
			}
			if rel == skillFile {
				problems = append(problems, Problem{
					Folder: Dir,
					File:   safe(e.Path),
					Reason: "a skill needs its own folder: move it to .skills/<name>/SKILL.md",
				})
			}
			continue
		}
		f := byName[name]
		if f == nil {
			f = &folder{name: name}
			byName[name] = f
		}
		f.entries = append(f.entries, e)
		f.size += e.Size
	}
	folders := make([]*folder, 0, len(byName))
	for _, f := range byName {
		slices.SortFunc(f.entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
		folders = append(folders, f)
	}
	slices.SortFunc(folders, func(a, b *folder) int { return strings.Compare(a.name, b.name) })
	return folders, problems, nil
}

// nameRule is what a skill's name, and so its folder's, must look like.
var nameRule = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

const maxName = 64

// pathRule is the characters allowed in a skill file's path.
var pathRule = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// precheck checks a folder without reading any file.
func precheck(f *folder, lim limits) []Problem {
	fp := folderPath(f.name)
	var problems []Problem
	add := func(file string, reason string) {
		problems = append(problems, Problem{Folder: fp, File: file, Reason: reason})
	}
	if !nameRule.MatchString(f.name) || len(f.name) > maxName {
		add("", "the folder name must be lower-case letters and digits, in groups joined by single dashes, at most 64 characters")
	}
	hasSkill := false
	// byFold maps each path and folder, in lower case, to how the first entry spells it: case-insensitive
	// file systems and hosts would merge paths that differ only in case.
	byFold := make(map[string]string)
	for _, e := range f.entries {
		file := safe(e.Path)
		if e.Path == fp+"/"+skillFile {
			hasSkill = true
		}
		if !validPath(e.Path) {
			add(file, "the path may hold only letters A-Z and a-z, digits, '.', '_', '-' and '/'; rename it")
		}
		if caseClash(byFold, e.Path) {
			add(file, "differs from another path in the skill only in letter case; rename one")
		}
		switch e.Kind {
		case KindSymlink:
			add(file, "symlinks aren't allowed; commit the file itself")
			continue
		case KindSubmodule:
			add(file, "submodules aren't allowed")
			continue
		case KindFile, KindExecutable:
		default:
			add(file, "not a file")
			continue
		}
		if path.Ext(e.Path) != ".md" {
			add(file, "only .md files are allowed in a skill")
		}
		if e.Size > lim.fileSize {
			add(file, fmt.Sprintf("over the limit of %s per file", size(lim.fileSize)))
		}
	}
	if !hasSkill {
		add("", "no SKILL.md directly in the folder")
	}
	if len(f.entries) > lim.skillFiles {
		add("", fmt.Sprintf("over the limit of %d files per skill", lim.skillFiles))
	}
	if f.size > lim.skillSize {
		add("", fmt.Sprintf("over the limit of %s of files per skill", size(lim.skillSize)))
	}
	return problems
}

// caseClash records p and its parent folders in byFold and reports whether any of them is spelled
// differently, in letter case only, from one recorded before.
func caseClash(byFold map[string]string, p string) bool {
	clash := false
	for i := range len(p) + 1 {
		if i < len(p) && p[i] != '/' {
			continue
		}
		prefix := p[:i]
		fold := strings.ToLower(prefix)
		seen, ok := byFold[fold]
		if !ok {
			byFold[fold] = prefix
			continue
		}
		if seen != prefix {
			clash = true
		}
	}
	return clash
}

func validPath(p string) bool {
	if !pathRule.MatchString(p) {
		return false
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// lfsPointer starts every Git LFS pointer file.
var lfsPointer = []byte("version https://git-lfs.github.com/spec/")

// check reads and checks a folder that passed precheck.
func check(in Input, f *folder, lim limits) (*Skill, []Problem, error) {
	fp := folderPath(f.name)
	var problems []Problem
	s := &Skill{Name: f.name}
	for _, e := range f.entries {
		raw, err := in.Read(e)
		if err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", e.Path, err)
		}
		if int64(len(raw)) != e.Size {
			return nil, nil, fmt.Errorf("read %s: %w", e.Path, ErrSize)
		}
		file := safe(e.Path)
		add := func(line int, reason string) {
			problems = append(problems, Problem{Folder: fp, File: file, Line: line, Reason: reason})
		}
		sum := sha256.Sum256(raw)
		s.Files = append(s.Files, File{
			Path:   strings.TrimPrefix(e.Path, fp+"/"),
			Size:   e.Size,
			Digest: "sha256:" + hex.EncodeToString(sum[:]),
			SHA:    e.SHA,
		})
		switch {
		case bytes.HasPrefix(raw, lfsPointer):
			add(0, "a Git LFS pointer; commit the file itself, outside LFS")
			continue
		case !utf8.Valid(raw):
			add(0, "not UTF-8 text")
			continue
		}
		for _, p := range scan(raw) {
			add(p.line, p.reason)
		}
		if e.Path == fp+"/"+skillFile {
			fm, ps := readFrontmatter(raw, f.name, in.Allow, lim)
			for _, p := range ps {
				add(p.line, p.reason)
			}
			if fm != nil {
				s.Description = fm.description
				s.Frontmatter = fm.json
			}
		}
	}
	if len(problems) > 0 {
		return nil, problems, nil
	}
	if in.Version != nil {
		v, err := in.Version(fp)
		if err != nil {
			return nil, nil, fmt.Errorf("version of %s: %w", fp, err)
		}
		s.Version = v
	}
	return s, nil, nil
}

// lineProblem is a problem within one file.
type lineProblem struct {
	line   int
	reason string
}

func folderPath(name string) string {
	return safe(Dir + "/" + name)
}

// safe percent-encodes every byte outside the characters allowed in skill paths, so a path can be shown
// without carrying text from the vault beyond those characters.
func safe(p string) string {
	if pathRule.MatchString(p) {
		return p
	}
	var b strings.Builder
	for _, c := range []byte(p) {
		if pathRule.Match([]byte{c}) {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func size(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}
