// Internal: package main can't be imported, so its tests live inside it.
package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const basicSkill = "---\nname: basic\ndescription: Use when you need a basic example.\n---\n\n# Basic\n"

const hooksSkill = "---\nname: hooks\ndescription: Uses a key outside the default set.\nhooks: run\n---\n"

// writeVault writes files, by slash-separated path, under a new vault root and returns the root.
func writeVault(tb testing.TB, files map[string]string) string {
	tb.Helper()
	root := tb.TempDir()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		err := os.MkdirAll(filepath.Dir(p), 0o750)
		if err != nil {
			tb.Fatal(err)
		}
		err = os.WriteFile(p, []byte(content), 0o600)
		if err != nil {
			tb.Fatal(err)
		}
	}
	return root
}

func TestRunSkills(t *testing.T) {
	t.Parallel()
	clean := writeVault(t, map[string]string{
		".skills/basic/SKILL.md":     basicSkill,
		".skills/basic/refs/more.md": "More.\n",
		".skills/README.md":          "Not a skill.\n",
		"docs/index.md":              "Not under .skills.\n",
	})
	hooks := writeVault(t, map[string]string{
		".skills/basic/SKILL.md": basicSkill,
		".skills/hooks/SKILL.md": hooksSkill,
	})
	symlink := writeVault(t, map[string]string{".skills/basic/SKILL.md": basicSkill})
	err := os.Symlink("SKILL.md", filepath.Join(symlink, ".skills", "basic", "link.md"))
	if err != nil {
		t.Fatal(err)
	}
	executable := writeVault(t, map[string]string{".skills/basic/SKILL.md": basicSkill})
	err = os.Chmod(filepath.Join(executable, ".skills", "basic", "SKILL.md"), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	linkedTop := t.TempDir()
	err = os.Symlink(filepath.Join(clean, ".skills"), filepath.Join(linkedTop, ".skills"))
	if err != nil {
		t.Fatal(err)
	}
	noSkills := writeVault(t, map[string]string{"docs/index.md": "No skills.\n"})

	testCases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{
			name:       "clean vault",
			args:       []string{"lint", clean},
			wantStdout: "1 valid skill, 0 problems\n",
		},
		{
			name:       "the .skills folder itself",
			args:       []string{"lint", filepath.Join(clean, ".skills")},
			wantStdout: "1 valid skill, 0 problems\n",
		},
		{
			name:       "executable file",
			args:       []string{"lint", executable},
			wantStdout: "1 valid skill, 0 problems\n",
		},
		{
			name:       "problems",
			args:       []string{"lint", hooks},
			wantCode:   exitProblems,
			wantStdout: ".skills/hooks/SKILL.md:4: frontmatter key hooks isn't allowed; the operator can allow it for this vault\n1 valid skill, 1 problem\n",
		},
		{
			name:       "allowed key",
			args:       []string{"lint", "--allow", "allowed-tools, hooks", hooks},
			wantStdout: "2 valid skills, 0 problems\n",
		},
		{
			name:       "symlink",
			args:       []string{"lint", symlink},
			wantCode:   exitProblems,
			wantStdout: ".skills/basic/link.md: symlinks aren't allowed; commit the file itself\n0 valid skills, 1 problem\n",
		},
		{
			name:       "symlinked .skills",
			args:       []string{"lint", linkedTop},
			wantCode:   exitUsage,
			wantStderr: "symlinks aren't followed",
		},
		{
			name:       "missing dir",
			args:       []string{"lint", filepath.Join(t.TempDir(), "absent")},
			wantCode:   exitUsage,
			wantStderr: "has no .skills folder",
		},
		{
			name:       "no .skills",
			args:       []string{"lint", noSkills},
			wantCode:   exitUsage,
			wantStderr: "has no .skills folder",
		},
		{
			name:       "bad allowed key",
			args:       []string{"lint", "--allow", "Hooks", hooks},
			wantCode:   exitUsage,
			wantStderr: `key "Hooks" isn't lower-case`,
		},
		{
			name:       "no directory",
			args:       []string{"lint"},
			wantCode:   exitUsage,
			wantStderr: "takes one directory",
		},
		{
			name:       "two directories",
			args:       []string{"lint", clean, hooks},
			wantCode:   exitUsage,
			wantStderr: "takes one directory",
		},
		{
			name:       "unknown flag",
			args:       []string{"lint", "--strict", clean},
			wantCode:   exitUsage,
			wantStderr: "flag provided but not defined",
		},
		{
			name:       "no subcommand",
			args:       nil,
			wantCode:   exitUsage,
			wantStderr: "Usage: speki skills lint",
		},
		{
			name:       "unknown subcommand",
			args:       []string{"check", clean},
			wantCode:   exitUsage,
			wantStderr: "Usage: speki skills lint",
		},
		{
			name:       "help",
			args:       []string{"lint", "-h"},
			wantStderr: "can't check name clashes",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer

			code := runSkills(testCase.args, &stdout, &stderr)

			if code != testCase.wantCode {
				t.Errorf("got exit code %d, want %d; stderr %q", code, testCase.wantCode, stderr.String())
			}
			if got := stdout.String(); got != testCase.wantStdout {
				t.Errorf("got stdout %q, want %q", got, testCase.wantStdout)
			}
			if got := stderr.String(); testCase.wantStderr == "" && got != "" || !strings.Contains(got, testCase.wantStderr) {
				t.Errorf("got stderr %q, want it to contain %q", got, testCase.wantStderr)
			}
		})
	}
}
