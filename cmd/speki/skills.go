package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/xaroth/speki/library/skills"
)

// Exit codes of the skills command.
const (
	exitClean    = 0
	exitProblems = 1
	exitUsage    = 2
)

const skillsUsage = `Usage: speki skills lint [--allow <keys>] <dir>

Checks the skills in <dir>/.skills with the rules speki applies when it serves them, prints
each problem on its own line and a summary. <dir> is a vault root; a path to the .skills folder
itself is read as its parent. Exit status: 0 when clean, 1 on any problem, 2 on usage or read
errors.

Lint reads the files on disk, including ones git ignores or that aren't committed. It doesn't
follow symlinks: a symlinked skill folder or file is a problem, a symlinked .skills folder an
error. It can't detect submodules, which speki refuses when serving. It can't check name clashes
or the limit of 100 skills per user, which depend on other vaults.
`

// allowKey is what an operator's frontmatter key looks like (service.SkillVault.Frontmatter).
var allowKey = regexp.MustCompile(`^[a-z0-9-]+$`)

// runSkills runs "speki skills <args>" and returns the exit code.
func runSkills(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "-help") {
		fmt.Fprint(stderr, skillsUsage)
		return exitClean
	}
	if len(args) == 0 || args[0] != "lint" {
		fmt.Fprint(stderr, skillsUsage)
		return exitUsage
	}
	flags := flag.NewFlagSet("speki skills lint", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, skillsUsage+"\nFlags:\n")
		flags.PrintDefaults()
	}
	allow := flags.String("allow", "", "comma-separated frontmatter keys allowed beyond the default ones, as the operator's frontmatter list for the vault")
	err := flags.Parse(args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return exitClean
	}
	if err != nil {
		return exitUsage
	}
	if flags.NArg() != 1 {
		fmt.Fprintln(stderr, "speki: skills lint takes one directory")
		flags.Usage()
		return exitUsage
	}
	keys, err := allowList(*allow)
	if err != nil {
		fmt.Fprintln(stderr, "speki:", err)
		return exitUsage
	}

	in, err := localInput(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "speki:", err)
		return exitUsage
	}
	in.Allow = keys
	return lint(in, stdout, stderr)
}

// lint validates in, prints the problems and a summary, and returns the exit code.
func lint(in skills.Input, stdout, stderr io.Writer) int {
	res, err := skills.Validate(in)
	if err != nil {
		fmt.Fprintln(stderr, "speki:", err)
		return exitUsage
	}
	for _, p := range res.Problems {
		fmt.Fprintln(stdout, p.String())
	}
	fmt.Fprintf(stdout, "%s, %s\n", count(len(res.Skills), "valid skill"), count(len(res.Problems), "problem"))
	if len(res.Problems) > 0 {
		return exitProblems
	}
	return exitClean
}

func allowList(s string) ([]string, error) {
	var keys []string
	for k := range strings.SplitSeq(s, ",") {
		k = strings.TrimSpace(k)
		switch {
		case k == "":
			continue
		case !allowKey.MatchString(k):
			return nil, fmt.Errorf("--allow: key %q isn't lower-case letters, digits and dashes", k)
		case slices.Contains(keys, k):
			return nil, fmt.Errorf("--allow: key %s is listed twice", k)
		}
		keys = append(keys, k)
	}
	return keys, nil
}

// localInput lists the entries under dir's .skills folder without following symlinks. Bytes are read
// only when Validate asks.
func localInput(dir string) (skills.Input, error) {
	root := filepath.Clean(dir)
	if filepath.Base(root) == skills.Dir {
		root = filepath.Dir(root)
	}
	top := filepath.Join(root, skills.Dir)
	info, err := os.Lstat(top)
	if errors.Is(err, fs.ErrNotExist) {
		return skills.Input{}, fmt.Errorf("%s has no %s folder", root, skills.Dir)
	}
	if err != nil {
		return skills.Input{}, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return skills.Input{}, fmt.Errorf("%s is a symlink; symlinks aren't followed", top)
	}
	if !info.IsDir() {
		return skills.Input{}, fmt.Errorf("%s isn't a folder", top)
	}

	var entries []skills.Entry
	err = filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		entries = append(entries, skills.Entry{
			Path: filepath.ToSlash(rel),
			Kind: kind(info.Mode()),
			Size: info.Size(),
		})
		return nil
	})
	if err != nil {
		return skills.Input{}, fmt.Errorf("list %s: %w", top, err)
	}
	return skills.Input{
		Entries: entries,
		Read: func(e skills.Entry) ([]byte, error) {
			return os.ReadFile(filepath.Join(root, filepath.FromSlash(e.Path)))
		},
	}, nil
}

// kind maps a file mode to git's entry kinds. Other kinds (sockets, devices) get no kind, which Validate
// reports as not a file.
func kind(m fs.FileMode) skills.Kind {
	switch {
	case m&fs.ModeSymlink != 0:
		return skills.KindSymlink
	case !m.IsRegular():
		return 0
	case m&0o111 != 0:
		return skills.KindExecutable
	default:
		return skills.KindFile
	}
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
