package skills_test

import (
	"crypto/sha1" //nolint:gosec // git blob names
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/xaroth/speki/library/skills"
)

// loadVault returns the Input for the .skills folder in testdata/<name>, the way a lint run sees a local
// folder. Blob SHAs are git's, so they match what a mirror reports.
func loadVault(tb testing.TB, name string, allow ...string) skills.Input {
	tb.Helper()
	root := filepath.Join("testdata", name)
	var entries []skills.Entry
	err := filepath.WalkDir(filepath.Join(root, skills.Dir), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		entries = append(entries, skills.Entry{
			Path: filepath.ToSlash(rel),
			Kind: skills.KindFile,
			Size: info.Size(),
			SHA:  blobSHA(raw),
		})
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return skills.Input{
		Entries: entries,
		Read: func(e skills.Entry) ([]byte, error) {
			return os.ReadFile(filepath.Join(root, filepath.FromSlash(e.Path)))
		},
		Version: func(folder string) (string, error) { return "tree:" + folder, nil },
		Allow:   allow,
	}
}

func blobSHA(raw []byte) string {
	h := sha1.New() //nolint:gosec // git blob names
	fmt.Fprintf(h, "blob %d\x00", len(raw))
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}

// noRead is a Read for inputs whose checks must fail before any bytes are read.
func noRead(tb testing.TB) func(skills.Entry) ([]byte, error) {
	tb.Helper()
	return func(e skills.Entry) ([]byte, error) {
		tb.Errorf("read %s, want no reads", e.Path)
		return nil, fs.ErrNotExist
	}
}
