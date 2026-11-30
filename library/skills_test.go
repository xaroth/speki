package library_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/xaroth/speki/library"
	"github.com/xaroth/speki/library/gitsync"
	"github.com/xaroth/speki/library/skills"
	"github.com/xaroth/speki/vault"
)

const skillsOn = "title: KB\ndescription: Test vault.\nskills: {}\n"

func skillMD(name string) string {
	return fmt.Sprintf("---\nname: %s\ndescription: The %s skill.\n---\n# %s\n", name, name, name)
}

// messages records log messages.
type messages struct {
	mu   sync.Mutex
	msgs []string
}

func (m *messages) Enabled(context.Context, slog.Level) bool { return true }
func (m *messages) WithAttrs([]slog.Attr) slog.Handler       { return m }
func (m *messages) WithGroup(string) slog.Handler            { return m }

func (m *messages) Handle(_ context.Context, r slog.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msgs = append(m.msgs, r.Message)
	return nil
}

func (m *messages) count(msg string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.msgs {
		if s == msg {
			n++
		}
	}
	return n
}

const built = "skills catalog built"

// skillsLibrary returns a library that lists kb, spelled in another case, as a skills vault.
func skillsLibrary(tb testing.TB, r *remote, dataDir string) (*library.Library, *messages) {
	tb.Helper()
	logs := &messages{}
	l := library.New(r, library.Options{
		DataDir: dataDir,
		GitURL:  r.root,
		Skills:  []library.SkillVault{{Repo: "Ours/KB"}},
	}, slog.New(logs))
	tb.Cleanup(l.Close)
	return l, logs
}

// served returns the names of the vault's valid skills and its problems.
func served(tb testing.TB, v *library.Vault) ([]string, []string) {
	tb.Helper()
	res, ok := v.Skills()
	if !ok {
		tb.Fatal("got no skills catalog, want one")
	}
	var names, problems []string
	for _, s := range res.Skills {
		names = append(names, s.Name)
	}
	for _, p := range res.Problems {
		problems = append(problems, p.String())
	}
	return names, problems
}

func wantServed(tb testing.TB, v *library.Vault, names, problems []string) {
	tb.Helper()
	gotNames, gotProblems := served(tb, v)
	if diff := cmp.Diff(names, gotNames); diff != "" {
		tb.Errorf("skills (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(problems, gotProblems); diff != "" {
		tb.Errorf("problems (-want +got):\n%s", diff)
	}
	st := v.Status()
	if st.Skills != len(names) || st.SkillProblems != len(problems) {
		tb.Errorf("got status skills %d, problems %d, want %d and %d", st.Skills, st.SkillProblems, len(names), len(problems))
	}
}

func syncNow(tb testing.TB, l *library.Library, v *library.Vault) {
	tb.Helper()
	err := l.Sync(tb.Context(), v)
	if err != nil {
		tb.Fatal(err)
	}
}

const noBlock = "speki.yaml: no skills block, so no skills are served; add skills: {}"

func TestSkillsCatalog(t *testing.T) {
	t.Parallel()
	r := newRemote(t)
	r.push(t, map[string]string{
		"speki.yaml":              skillsOn,
		"a.md":                    "# A\n",
		".skills/deploy/SKILL.md": skillMD("deploy"),
		".skills/deploy/ref.md":   "# Ref\n",
	})
	l, logs := skillsLibrary(t, r, t.TempDir())
	v := serving(t, l)
	wantServed(t, v, []string{"deploy"}, nil)
	if got := l.SkillVaults(); !slices.Equal(got, []int64{kb.RepoID}) {
		t.Errorf("got skill vaults %v, want kb", got)
	}

	// The digests are of the bytes the copy serves.
	res, _ := v.Skills()
	for _, f := range res.Skills[0].Files {
		raw, err := v.Blob(f.SHA)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if got := "sha256:" + hex.EncodeToString(sum[:]); got != f.Digest || int64(len(raw)) != f.Size {
			t.Errorf("%s: got %s, %d bytes, want %s, %d", f.Path, got, len(raw), f.Digest, f.Size)
		}
	}
	if res.Skills[0].Version == "" {
		t.Error("got no version, want the folder's tree hash")
	}

	testCases := []struct {
		name     string
		files    map[string]string
		skills   []string
		problems []string
		rebuilt  bool
	}{
		{
			name:    "a document changes",
			files:   map[string]string{"a.md": "# A\n\nmore\n"},
			skills:  []string{"deploy"},
			rebuilt: false,
		},
		{
			name:    "only the skills folder changes",
			files:   map[string]string{".skills/lint/SKILL.md": skillMD("lint")},
			skills:  []string{"deploy", "lint"},
			rebuilt: true,
		},
		{
			name:     "only speki.yaml changes",
			files:    map[string]string{"speki.yaml": "title: KB\ndescription: Test vault.\n"},
			problems: []string{noBlock},
			rebuilt:  true,
		},
		{
			name:    "skills turned on again",
			files:   map[string]string{"speki.yaml": skillsOn},
			skills:  []string{"deploy", "lint"},
			rebuilt: true,
		},
		{
			name: "a skill folder is renamed",
			files: map[string]string{
				".skills/deploy/SKILL.md": "",
				".skills/deploy/ref.md":   "",
				".skills/ship/SKILL.md":   skillMD("ship"),
				".skills/ship/ref.md":     "# Ref\n",
			},
			skills:  []string{"lint", "ship"},
			rebuilt: true,
		},
		{
			name:    "a skill folder is deleted",
			files:   map[string]string{".skills/ship/SKILL.md": "", ".skills/ship/ref.md": ""},
			skills:  []string{"lint"},
			rebuilt: true,
		},
		{
			name:     "the skills block breaks",
			files:    map[string]string{"speki.yaml": "title: KB\ndescription: Test vault.\nskills:\n"},
			problems: []string{"speki.yaml: the skills block is invalid, so no skills are served; write skills: {}"},
			rebuilt:  true,
		},
	}
	for _, testCase := range testCases { // in order: each builds on the last
		before := logs.count(built)
		r.push(t, testCase.files)
		syncNow(t, l, v)
		wantServed(t, v, testCase.skills, testCase.problems)
		if got := logs.count(built) > before; got != testCase.rebuilt {
			t.Errorf("%s: got rebuilt %v, want %v", testCase.name, got, testCase.rebuilt)
		}
	}
	// A broken skills block leaves the documents served.
	if got := search(t, v, "more"); len(got) != 1 {
		t.Errorf("got %v, want a.md still searchable", got)
	}
	// Skill files are never indexed.
	if got := search(t, v, "lint"); len(got) != 0 {
		t.Errorf("got %v, want no skill files in the index", got)
	}
}

// The skills block is read at the commit the catalog is built from, so a push that adds the block and a
// skill together serves the skill.
func TestSkillsBlockAndSkillInOnePush(t *testing.T) {
	t.Parallel()
	r := newRemote(t)
	r.push(t, map[string]string{"speki.yaml": "title: KB\ndescription: Test vault.\n", "a.md": "# A\n"})
	l, logs := skillsLibrary(t, r, t.TempDir())
	v := serving(t, l)
	wantServed(t, v, nil, []string{noBlock})
	if got := logs.count("listed skills vault doesn't turn skills on in speki.yaml"); got != 1 {
		t.Errorf("got %d warnings, want one for a listed vault without a skills block", got)
	}

	r.push(t, map[string]string{"speki.yaml": skillsOn, ".skills/deploy/SKILL.md": skillMD("deploy")})
	syncNow(t, l, v)
	wantServed(t, v, []string{"deploy"}, nil)
}

func TestSkillsUnlistedVault(t *testing.T) {
	t.Parallel()
	r := newRemote(t)
	r.push(t, map[string]string{"speki.yaml": skillsOn, ".skills/deploy/SKILL.md": skillMD("deploy")})
	l := newLibrary(t, r, library.Options{Skills: []library.SkillVault{{Repo: "ours/other"}}})
	v := serving(t, l)
	if _, ok := v.Skills(); ok {
		t.Error("got a skills catalog for a vault that isn't listed")
	}
	if got := l.SkillVaults(); len(got) != 0 {
		t.Errorf("got skill vaults %v, want none", got)
	}
	if st := v.Status(); st.Skills != 0 || st.SkillProblems != 0 {
		t.Errorf("got status %+v, want no skills", st)
	}
}

// A restored vault is bound to its name at restore and serves skills before discovery runs.
func TestSkillsRestore(t *testing.T) {
	t.Parallel()
	r := newRemote(t)
	r.push(t, map[string]string{"speki.yaml": skillsOn, ".skills/deploy/SKILL.md": skillMD("deploy")})
	dataDir := t.TempDir()
	first, _ := skillsLibrary(t, r, dataDir)
	serving(t, first)
	first.Close()

	l, _ := skillsLibrary(t, r, dataDir)
	err := l.Restore(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	v, ok := l.Vault(kb.RepoID)
	if !ok {
		t.Fatal("vault not restored")
	}
	wantServed(t, v, []string{"deploy"}, nil)
	if got := l.SkillVaults(); !slices.Equal(got, []int64{kb.RepoID}) {
		t.Errorf("got skill vaults %v, want kb", got)
	}
}

// A listed name serves skills only from the repository found under it at start: not after that
// repository is renamed, and not from another repository that takes the name.
func TestSkillsBoundToRepository(t *testing.T) {
	t.Parallel()
	r := newRemote(t)
	r.push(t, map[string]string{"speki.yaml": skillsOn, ".skills/deploy/SKILL.md": skillMD("deploy")})
	l, logs := skillsLibrary(t, r, t.TempDir())
	serving(t, l)
	l.FreezeSkills(t.Context())

	renamed := kb
	renamed.Name = "ours/kb-old"
	l.Update(t.Context(), vault.Changes{Changed: []vault.Vault{renamed}})
	l.WaitIdle()
	if got := l.SkillVaults(); len(got) != 0 {
		t.Errorf("got skill vaults %v after the rename, want none", got)
	}
	old, _ := l.Vault(kb.RepoID)
	if _, ok := old.Skills(); ok {
		t.Error("got a catalog for a vault renamed off the list, want it dropped")
	}

	imposter := vault.Vault{RepoID: 200, Name: kb.Name, InstallationID: 1, DefaultBranch: kb.DefaultBranch}
	r.setID(kb.Name, imposter.RepoID)
	l.Update(t.Context(), vault.Changes{Added: []vault.Vault{imposter}})
	l.WaitIdle()
	l.Update(t.Context(), vault.Changes{Changed: []vault.Vault{imposter}})
	l.WaitIdle()
	v, ok := l.Vault(imposter.RepoID)
	if !ok {
		t.Fatalf("imposter not served: %+v", l.Status())
	}
	if _, ok := v.Skills(); ok {
		t.Error("got a catalog for another repository under the listed name")
	}
	if st := v.Status(); st.Skills != 0 || st.SkillProblems != 0 {
		t.Errorf("got status %+v, want nothing counted for another repository under the name", st)
	}
	if got := l.SkillVaults(); len(got) != 0 {
		t.Errorf("got skill vaults %v, want none from another repository under the name", got)
	}
	if got := logs.count("a listed skills vault's name now belongs to another repository; it serves no skills"); got != 1 {
		t.Errorf("got %d warnings about the name, want 1", got)
	}
}

// A repository that takes a listed name after the first discovery round serves no skills until a restart.
func TestSkillsRenamedOntoTheList(t *testing.T) {
	t.Parallel()
	r := newRemote(t)
	r.push(t, map[string]string{"speki.yaml": skillsOn, ".skills/deploy/SKILL.md": skillMD("deploy")})
	logs := &messages{}
	l := library.New(r, library.Options{
		DataDir: t.TempDir(),
		GitURL:  r.root,
		Skills:  []library.SkillVault{{Repo: "ours/kb-new"}},
	}, slog.New(logs))
	t.Cleanup(l.Close)
	v := serving(t, l)
	l.FreezeSkills(t.Context())

	renamed := kb
	renamed.Name = "ours/kb-new"
	l.Update(t.Context(), vault.Changes{Changed: []vault.Vault{renamed}})
	l.WaitIdle()
	if _, ok := v.Skills(); ok {
		t.Error("got a catalog for a vault renamed onto the list after start")
	}
	if got := l.SkillVaults(); len(got) != 0 {
		t.Errorf("got skill vaults %v, want none until a restart", got)
	}
	if got := logs.count("a listed skills vault wasn't found at start; it serves no skills until a restart"); got != 1 {
		t.Errorf("got %d warnings, want 1", got)
	}
}

// A vault renamed between two listed names during the first discovery round is rebuilt with the second
// entry's frontmatter keys.
func TestSkillsRenamedBetweenListedNames(t *testing.T) {
	t.Parallel()
	r := newRemote(t)
	r.push(t, map[string]string{
		"speki.yaml":              skillsOn,
		".skills/deploy/SKILL.md": "---\nname: deploy\ndescription: Deploy.\nallowed-tools: Bash\n---\n# deploy\n",
	})
	l := newLibrary(t, r, library.Options{Skills: []library.SkillVault{
		{Repo: kb.Name},
		{Repo: "ours/kb-new", Frontmatter: []string{"allowed-tools"}},
	}})
	v := serving(t, l)
	if res, _ := v.Skills(); len(res.Skills) != 0 {
		t.Fatalf("got %+v, want deploy refused under the first entry", res)
	}
	renamed := kb
	renamed.Name = "ours/kb-new"
	l.Update(t.Context(), vault.Changes{Changed: []vault.Vault{renamed}})
	l.WaitIdle()
	wantServed(t, v, []string{"deploy"}, nil)
}

// A failed catalog build fails the sync and leaves no catalog; the next sync builds it. A broken copy is
// marked for a fresh clone.
func TestSkillsBuildFails(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name   string
		err    error
		broken bool
	}{
		{name: "read error", err: errors.New("disk on fire")},
		{name: "broken copy", err: fmt.Errorf("blob: %w", gitsync.ErrBroken), broken: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			r := newRemote(t)
			r.push(t, map[string]string{"speki.yaml": skillsOn, ".skills/deploy/SKILL.md": skillMD("deploy")})
			l, _ := skillsLibrary(t, r, t.TempDir())
			v := serving(t, l)

			l.SetSkillBlob(func(*gitsync.Mirror, string) ([]byte, error) { return nil, testCase.err })
			r.push(t, map[string]string{".skills/lint/SKILL.md": skillMD("lint")})
			err := l.Sync(t.Context(), v)
			if !errors.Is(err, testCase.err) {
				t.Errorf("got %v, want the read error", err)
			}
			if _, ok := v.Skills(); ok {
				t.Error("got a catalog after a failed build, want none")
			}
			if st := v.Status(); st.Skills != 0 {
				t.Errorf("got %d skills in the status, want 0", st.Skills)
			}
			if got := v.Broken(); got != testCase.broken {
				t.Errorf("got broken %v, want %v", got, testCase.broken)
			}

			l.SetSkillBlob((*gitsync.Mirror).Blob)
			syncNow(t, l, v)
			wantServed(t, v, []string{"deploy", "lint"}, nil)
		})
	}
}

// Operator frontmatter keys reach validation.
func TestSkillsFrontmatterAllow(t *testing.T) {
	t.Parallel()
	r := newRemote(t)
	r.push(t, map[string]string{
		"speki.yaml":              skillsOn,
		".skills/deploy/SKILL.md": "---\nname: deploy\ndescription: Deploy.\nallowed-tools: Bash\n---\n# deploy\n",
	})
	l := newLibrary(t, r, library.Options{Skills: []library.SkillVault{{Repo: kb.Name, Frontmatter: []string{"allowed-tools"}}}})
	v := serving(t, l)
	wantServed(t, v, []string{"deploy"}, nil)

	denied := newRemote(t)
	denied.push(t, map[string]string{
		"speki.yaml":              skillsOn,
		".skills/deploy/SKILL.md": "---\nname: deploy\ndescription: Deploy.\nallowed-tools: Bash\n---\n# deploy\n",
	})
	l = newLibrary(t, denied, library.Options{Skills: []library.SkillVault{{Repo: kb.Name}}})
	v = serving(t, l)
	res, _ := v.Skills()
	if len(res.Skills) != 0 || len(res.Problems) != 1 || res.Problems[0].Folder != skills.Dir+"/deploy" {
		t.Errorf("got %+v, want deploy refused for a key the operator didn't allow", res)
	}
}
