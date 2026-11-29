package gitsync_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/google/go-cmp/cmp"
	"golang.org/x/text/unicode/norm"

	"github.com/xaroth/speki/library/gitsync"
)

// BlobAt finds names go-git's own lookup rejects, and tells an NFC name from its NFD twin: git compares bytes.
func TestBlobAt(t *testing.T) {
	t.Parallel()
	nfc, nfd := norm.NFC.String("café.md"), norm.NFD.String("café.md")
	src := newSource(t)
	head := src.rawCommit(map[string]string{
		"README.md":    "# Vault\n",
		"ops/fleet.md": "# Fleet\n",
		"a\tb.md":      "# Tab\n",
		"d\tx/a.md":    "# In a tab folder\n",
		nfc:            "# NFC\n",
		nfd:            "# NFD\n",
	})
	m := openCopy(t, src)
	testCases := []struct {
		name string
		path string
		want string
	}{
		{name: "top-level file", path: "README.md", want: blobOf("# Vault\n")},
		{name: "file in a folder", path: "ops/fleet.md", want: blobOf("# Fleet\n")},
		{name: "tab in the name", path: "a\tb.md", want: blobOf("# Tab\n")},
		{name: "tab in the folder name", path: "d\tx/a.md", want: blobOf("# In a tab folder\n")},
		{name: "NFC name", path: nfc, want: blobOf("# NFC\n")},
		{name: "NFD name", path: nfd, want: blobOf("# NFD\n")},
		{name: "missing file", path: "missing.md"},
		{name: "a folder", path: "ops"},
		{name: "missing file in a folder", path: "ops/missing.md"},
		{name: "file as a folder", path: "README.md/x.md"},
		{name: "missing folder", path: "nope/fleet.md"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got, err := m.BlobAt(head, testCase.path)
			if err != nil || got != testCase.want {
				t.Errorf("got BlobAt(%q) %q, %v; want %q", testCase.path, got, err, testCase.want)
			}
		})
	}
}

// A control character in a file or folder name skips that file, not the vault, in a diff too.
func TestControlCharacterInAName(t *testing.T) {
	t.Parallel()
	src := newSource(t)
	first := src.rawCommit(map[string]string{"a\tb.md": "# Tab\n", "d\tx/a.md": "# A\n", "ok.md": "# OK\n"})
	m := openCopy(t, src)
	files, err := m.Files(first)
	if diff := cmp.Diff([]gitsync.File{{Path: "ok.md", Blob: blobOf("# OK\n")}}, files); err != nil || diff != "" {
		t.Errorf("Files, error %v (-want +got):\n%s", err, diff)
	}

	second := src.rawCommit(map[string]string{"a\tb.md": "# Tab2\n", "d\tx/a.md": "# A2\n", "d\tx/b.md": "# B\n", "ok.md": "# OK2\n"})
	head, err := m.Fetch(t.Context(), nil)
	if err != nil || head != second {
		t.Fatalf("got Fetch %s, %v; want %s", head, err, second)
	}
	changes, err := m.Diff(first, second)
	if diff := cmp.Diff([]gitsync.File{{Path: "ok.md", Blob: blobOf("# OK2\n")}}, changes); err != nil || diff != "" {
		t.Errorf("Diff, error %v (-want +got):\n%s", err, diff)
	}
}

// A diff needs neither the old content of a deleted file nor the folders speki doesn't read, and skips a
// change of the executable bit alone.
func TestDiffNeedsOnlyWhatItReads(t *testing.T) {
	t.Parallel()
	src := newSource(t)
	first := src.commit(map[string]*string{"gone.md": new("# Gone\n"), ".obsidian/x.md": new("x"), "run.md": new("# Run\n")})
	src.makeExecutable("run.md")
	second := src.commit(map[string]*string{"gone.md": nil, ".obsidian/x.md": new("y")})
	if mode := src.entryOf(second, "run.md").Mode; mode != filemode.Executable {
		t.Fatalf("got run.md mode %v in the second commit, want %v", mode, filemode.Executable)
	}
	m, gitDir := openWorkingCopy(t, src)
	removeObject(t, gitDir, src.entryOf(first, "gone.md").Hash.String())
	removeObject(t, gitDir, src.entryOf(first, ".obsidian").Hash.String())
	removeObject(t, gitDir, src.entryOf(second, ".obsidian").Hash.String())

	changes, err := m.Diff(first, second)
	if diff := cmp.Diff([]gitsync.File{{Path: "gone.md"}}, changes); err != nil || diff != "" {
		t.Errorf("Diff, error %v (-want +got):\n%s", err, diff)
	}
}

// vaultWithEntries commits a folder with every kind of entry: nested and dot folders, a dot file, a
// symlink, a submodule, an executable, and two large files alike enough to be stored as a delta.
func vaultWithEntries(src *source) (head string, want []gitsync.Entry) {
	src.tb.Helper()
	big := strings.Repeat("a line of text\n", 2000)
	contents := map[string]string{
		"README.md":               "# Vault\n",
		"skills/.env":             "X=1\n",
		"skills/.hidden/x.md":     "# Hidden\n",
		"skills/a/SKILL.md":       "# A\n",
		"skills/a/link":           "SKILL.md",
		"skills/a/scripts/run.sh": "#!/bin/sh\n",
		"skills/big1.md":          big,
		"skills/big2.md":          big + "one more\n",
	}
	modes := map[string]filemode.FileMode{
		"skills/a/link":           filemode.Symlink,
		"skills/a/scripts/run.sh": filemode.Executable,
	}
	entries := map[string]object.TreeEntry{}
	for name, content := range contents {
		mode, ok := modes[name]
		if !ok {
			mode = filemode.Regular
		}
		entries[name] = object.TreeEntry{Mode: mode, Hash: src.putBlob(content)}
		want = append(want, gitsync.Entry{
			Path: name,
			Mode: mode,
			Blob: blobOf(content),
			Size: int64(len(content)),
		})
	}
	sub := strings.Repeat("1", 40)
	entries["skills/a/vendor"] = object.TreeEntry{Mode: filemode.Submodule, Hash: plumbing.NewHash(sub)}
	want = append(want, gitsync.Entry{Path: "skills/a/vendor", Mode: filemode.Submodule, Blob: sub})
	slices.SortFunc(want, func(a, b gitsync.Entry) int { return strings.Compare(a.Path, b.Path) })
	return src.rawCommitEntries(entries), want
}

// TreeAt finds dot folders, and nothing where there's no folder.
func TestTreeAt(t *testing.T) {
	t.Parallel()
	src := newSource(t)
	head, _ := vaultWithEntries(src)
	m := openCopy(t, src)
	c, err := src.repo.CommitObject(plumbing.NewHash(head))
	if err != nil {
		t.Fatal(err)
	}
	testCases := []struct {
		name string
		path string
		want string
	}{
		{name: "root", path: "", want: c.TreeHash.String()},
		{name: "folder", path: "skills", want: src.entryOf(head, "skills").Hash.String()},
		{name: "nested folder", path: "skills/a/scripts", want: src.entryOf(head, "skills/a/scripts").Hash.String()},
		{name: "dot folder", path: "skills/.hidden", want: src.entryOf(head, "skills/.hidden").Hash.String()},
		{name: "missing", path: "nope"},
		{name: "missing in a folder", path: "skills/nope"},
		{name: "a file", path: "README.md"},
		{name: "under a file", path: "README.md/x"},
		{name: "a symlink", path: "skills/a/link"},
		{name: "a submodule", path: "skills/a/vendor"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got, err := m.TreeAt(head, testCase.path)
			if err != nil || got != testCase.want {
				t.Errorf("got TreeAt(%q) %q, %v; want %q", testCase.path, got, err, testCase.want)
			}
		})
	}
}

// Entries gives every kind of entry with its size, dot names included, the same from a clone's pack as
// from loose objects.
func TestEntries(t *testing.T) {
	t.Parallel()
	src := newSource(t)
	head, all := vaultWithEntries(src)
	packed := openCopy(t, src)
	loose, _ := openWorkingCopy(t, src)
	under := func(prefix string) []gitsync.Entry {
		var out []gitsync.Entry
		for _, e := range all {
			if strings.HasPrefix(e.Path, prefix) {
				out = append(out, e)
			}
		}
		return out
	}
	testCases := []struct {
		name string
		path string
		want []gitsync.Entry
	}{
		{name: "root", path: "", want: all},
		{name: "folder", path: "skills", want: under("skills/")},
		{name: "nested folder", path: "skills/a", want: under("skills/a/")},
		{name: "dot folder", path: "skills/.hidden", want: under("skills/.hidden/")},
		{name: "missing", path: "nope"},
		{name: "a file", path: "README.md"},
		{name: "a submodule", path: "skills/a/vendor"},
	}
	for _, testCase := range testCases {
		for store, m := range map[string]*gitsync.Mirror{"packed": packed, "loose": loose} {
			t.Run(testCase.name+"/"+store, func(t *testing.T) {
				t.Parallel()
				got, err := m.Entries(head, testCase.path)
				if err != nil {
					t.Fatalf("Entries(%q): %v", testCase.path, err)
				}
				slices.SortFunc(got, func(a, b gitsync.Entry) int { return strings.Compare(a.Path, b.Path) })
				if diff := cmp.Diff(testCase.want, got); diff != "" {
					t.Errorf("Entries(%q) (-want +got):\n%s", testCase.path, diff)
				}
			})
		}
	}
}

// A missing blob breaks the copy: its size can't be known.
func TestEntriesMissingBlob(t *testing.T) {
	t.Parallel()
	src := newSource(t)
	head, _ := vaultWithEntries(src)
	m, gitDir := openWorkingCopy(t, src)
	removeObject(t, gitDir, blobOf("# A\n"))
	_, err := m.Entries(head, "skills")
	if !errors.Is(err, gitsync.ErrBroken) {
		t.Errorf("got Entries error %v, want %v", err, gitsync.ErrBroken)
	}
}
