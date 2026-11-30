package knowledge_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/xaroth/speki/auth/access"
	"github.com/xaroth/speki/knowledge"
	"github.com/xaroth/speki/library/skills"
	"github.com/xaroth/speki/vault"
)

func skillMD(name, description string) string {
	return fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n# %s\n\nSteps.\n", name, description, name)
}

func digest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// skillsGrant is a grant for the fixture's user that reads vaults, signed in with skills or not.
func skillsGrant(withSkills bool, readable ...vault.Vault) *access.Grant {
	return access.NewGrant(access.User{ID: 7, Login: "octocat", Token: "ghu_x", Client: "Claude Code", Skills: withSkills}, readable, nil)
}

const deployRef = "# Reference\n\nMore steps.\n"

// skillsFixture lists shared, then ours: both serve deploy, so shared's wins. ours also serves lint and a
// supporting file; secret, listed first, serves deploy and hidden, but the user can't read it.
func skillsFixture(tb testing.TB) *fixture {
	tb.Helper()
	f := newFixture(tb)
	f.copy(secret.RepoID).setSkills(tb, map[string]string{
		".skills/deploy/SKILL.md": skillMD("deploy", "Secret deploy."),
		".skills/hidden/SKILL.md": skillMD("hidden", "Hidden."),
	})
	f.copy(shared.RepoID).setSkills(tb, map[string]string{
		".skills/deploy/SKILL.md": skillMD("deploy", "Shared deploy."),
	})
	f.copy(ours.RepoID).setSkills(tb, map[string]string{
		".skills/deploy/SKILL.md":     skillMD("deploy", "Our deploy."),
		".skills/lint/SKILL.md":       skillMD("lint", "Lint the docs."),
		".skills/lint/refs/how-to.md": deployRef,
		".skills/broken/SKILL.md":     "# No frontmatter\n",
	})
	f.vaults.setListed(secret.RepoID, shared.RepoID, ours.RepoID)
	return f
}

func TestSkills(t *testing.T) {
	t.Parallel()
	f := skillsFixture(t)
	g := skillsGrant(true, ours, shared)

	page, err := f.base.Skills(t.Context(), g, "")
	if err != nil {
		t.Fatal(err)
	}
	lint := skillMD("lint", "Lint the docs.")
	want := knowledge.SkillPage{Skills: []knowledge.Skill{
		{
			URI:         "skill://ours/shared/deploy/SKILL.md",
			Vault:       shared.Name,
			Name:        "deploy",
			Description: "Shared deploy.",
			Version:     "tree:.skills/deploy",
			Frontmatter: json.RawMessage(`{"name":"deploy","description":"Shared deploy."}`),
			Resources: []knowledge.SkillResource{
				{URI: "skill://ours/shared/deploy/SKILL.md", Digest: digest(skillMD("deploy", "Shared deploy.")), Size: int64(len(skillMD("deploy", "Shared deploy.")))},
			},
		},
		{
			URI:         "skill://ours/kb/lint/SKILL.md",
			Vault:       ours.Name,
			Name:        "lint",
			Description: "Lint the docs.",
			Version:     "tree:.skills/lint",
			Frontmatter: json.RawMessage(`{"name":"lint","description":"Lint the docs."}`),
			Resources: []knowledge.SkillResource{
				{URI: "skill://ours/kb/lint/SKILL.md", Digest: digest(lint), Size: int64(len(lint))},
				{URI: "skill://ours/kb/lint/refs/how-to.md", Digest: digest(deployRef), Size: int64(len(deployRef))},
			},
		},
	}}
	if diff := cmp.Diff(want, page); diff != "" {
		t.Errorf("Skills (-want +got):\n%s", diff)
	}

	report := f.base.SkillReport(t.Context(), g)
	gotReport := map[string][]string{}
	for _, r := range report {
		for _, p := range r.Problems {
			gotReport[r.Vault] = append(gotReport[r.Vault], "problem "+p.Folder)
		}
		for _, p := range r.Dropped {
			gotReport[r.Vault] = append(gotReport[r.Vault], "dropped "+p.String())
		}
	}
	wantReport := map[string][]string{
		ours.Name: {"problem .skills/broken", "dropped .skills/deploy: name served by ours/shared"},
	}
	if diff := cmp.Diff(wantReport, gotReport); diff != "" {
		t.Errorf("SkillReport (-want +got):\n%s", diff)
	}
	if len(report) != 2 || report[0].Vault != shared.Name || report[1].Vault != ours.Name {
		t.Errorf("got report for %+v, want shared then ours", report)
	}
}

// A user who can't read the vault that would win a name clash is served the next one's skill, and
// nothing names the vault they can't read.
func TestSkillsUnreadableWinner(t *testing.T) {
	t.Parallel()
	f := skillsFixture(t)
	f.vaults.setListed(secret.RepoID, ours.RepoID)
	g := skillsGrant(true, ours)

	page, err := f.base.Skills(t.Context(), g, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range page.Skills {
		got = append(got, s.URI)
	}
	want := []string{"skill://ours/kb/deploy/SKILL.md", "skill://ours/kb/lint/SKILL.md"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Skills (-want +got):\n%s", diff)
	}
	for _, r := range f.base.SkillReport(t.Context(), g) {
		if strings.Contains(fmt.Sprintf("%+v", r), secret.Name) {
			t.Errorf("got report %+v, want nothing about %s", r, secret.Name)
		}
	}
}

func TestSkillsOverTheLimitAndPaging(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	files := map[string]string{}
	for i := range 70 {
		name := fmt.Sprintf("s%03d", i)
		files[".skills/"+name+"/SKILL.md"] = skillMD(name, "A skill.")
	}
	f.copy(shared.RepoID).setSkills(t, files)
	files = map[string]string{}
	for i := 70; i < 120; i++ {
		name := fmt.Sprintf("s%03d", i)
		files[".skills/"+name+"/SKILL.md"] = skillMD(name, "A skill.")
	}
	f.copy(ours.RepoID).setSkills(t, files)
	f.vaults.setListed(shared.RepoID, ours.RepoID)
	g := skillsGrant(true, ours, shared)

	var got []string
	cursor := ""
	pages := 0
	for {
		page, err := f.base.Skills(t.Context(), g, cursor)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, s := range page.Skills {
			got = append(got, s.Name)
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	if len(got) != skills.MaxSelected || got[0] != "s000" || got[99] != "s099" || pages != 2 {
		t.Errorf("got %d skills, %v to %v, in %d pages, want s000 to s099 in 2", len(got), got[0], got[len(got)-1], pages)
	}

	var dropped []string
	for _, r := range f.base.SkillReport(t.Context(), g) {
		for _, d := range r.Dropped {
			dropped = append(dropped, d.String())
		}
	}
	if len(dropped) != 20 || dropped[0] != ".skills/s100: over the host limit of 100" {
		t.Errorf("got dropped %v, want s100 to s119 over the limit", dropped)
	}

	_, err := f.base.Skill(t.Context(), g, "skill://ours/kb/s100/SKILL.md")
	wantCode(t, err, knowledge.CodeNotFound)
}

func TestSkillsCursor(t *testing.T) {
	t.Parallel()
	f := skillsFixture(t)
	g := skillsGrant(true, ours, shared)
	testCases := []struct {
		name   string
		cursor string
	}{
		{name: "not base64", cursor: "!!"},
		{name: "not JSON", cursor: "bm9wZQ"},
		{name: "no position", cursor: "e30"},                                 // {}
		{name: "vault not served", cursor: "eyJ2Ijoib3Vycy94IiwibiI6ImEifQ"}, // {"v":"ours/x","n":"a"}
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, err := f.base.Skills(t.Context(), g, testCase.cursor)
			wantCode(t, err, knowledge.CodeInvalid)
		})
	}
}

func TestSkillAndSkillFile(t *testing.T) {
	t.Parallel()
	f := skillsFixture(t)
	g := skillsGrant(true, ours, shared)

	s, err := f.base.Skill(t.Context(), g, "skill://OURS/KB/lint/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if s.URI != "skill://ours/kb/lint/SKILL.md" || len(s.Resources) != 2 {
		t.Errorf("got %+v, want ours/kb's lint with two files", s)
	}

	c, err := f.base.SkillFile(t.Context(), g, "skill://ours/kb/lint/refs/how-to.md")
	if err != nil {
		t.Fatal(err)
	}
	want := knowledge.SkillContent{
		URI:     "skill://ours/kb/lint/refs/how-to.md",
		Vault:   ours.Name,
		Skill:   "lint",
		Path:    "refs/how-to.md",
		Digest:  digest(deployRef),
		Content: []byte(deployRef),
	}
	if diff := cmp.Diff(want, c); diff != "" {
		t.Errorf("SkillFile (-want +got):\n%s", diff)
	}
	// Each segment may be percent-encoded.
	_, err = f.base.SkillFile(t.Context(), g, "skill://ours/kb/l%69nt/refs/how-to.md")
	if err != nil {
		t.Errorf("got %v for an encoded URI, want the file", err)
	}
}

// Every skill or file a user isn't served gets the same answer, whatever the reason.
func TestSkillNotFound(t *testing.T) {
	t.Parallel()
	f := skillsFixture(t)
	g := skillsGrant(true, ours, shared)
	testCases := []struct {
		name string
		uri  string
	}{
		{name: "unknown skill", uri: "skill://ours/kb/nope/SKILL.md"},
		{name: "unreadable vault", uri: "skill://ours/secret/hidden/SKILL.md"},
		{name: "invalid skill", uri: "skill://ours/kb/broken/SKILL.md"},
		{name: "lost a name clash", uri: "skill://ours/kb/deploy/SKILL.md"},
		{name: "file not in the manifest", uri: "skill://ours/kb/lint/other.md"},
		{name: "name in another case", uri: "skill://ours/kb/LINT/SKILL.md"},
		{name: "no file", uri: "skill://ours/kb/lint"},
		{name: "empty segment", uri: "skill://ours/kb/lint//SKILL.md"},
		{name: "encoded slash", uri: "skill://ours/kb/lint/refs%2Fhow-to.md"},
		{name: "bad escape", uri: "skill://ours/kb/lint/%zz"},
		{name: "other scheme", uri: "file://ours/kb/lint/SKILL.md"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, err := f.base.Skill(t.Context(), g, testCase.uri)
			wantCode(t, err, knowledge.CodeNotFound)
			_, err = f.base.SkillFile(t.Context(), g, testCase.uri)
			kerr := wantError(t, err, knowledge.CodeNotFound)
			if want := "there's no skill file at " + testCase.uri + " that you're served"; kerr.Message != want {
				t.Errorf("got %q, want %q", kerr.Message, want)
			}
		})
	}
	// A supporting file isn't a skill.
	_, err := f.base.Skill(t.Context(), g, "skill://ours/kb/lint/refs/how-to.md")
	wantCode(t, err, knowledge.CodeNotFound)
}

// A session without the skills scope is served nothing, as if no vault served skills.
func TestSkillsWithoutSession(t *testing.T) {
	t.Parallel()
	f := skillsFixture(t)
	g := skillsGrant(false, ours, shared)

	page, err := f.base.Skills(t.Context(), g, "")
	if err != nil || len(page.Skills) != 0 || page.Next != "" {
		t.Errorf("got %+v, %v, want no skills", page, err)
	}
	_, err = f.base.Skill(t.Context(), g, "skill://ours/kb/lint/SKILL.md")
	wantCode(t, err, knowledge.CodeNotFound)
	_, err = f.base.SkillFile(t.Context(), g, "skill://ours/kb/lint/SKILL.md")
	wantCode(t, err, knowledge.CodeNotFound)
	if r := f.base.SkillReport(t.Context(), g); len(r) != 0 {
		t.Errorf("got report %+v, want none", r)
	}
}

// A listed vault whose catalog isn't built yet serves nothing.
func TestSkillsCatalogNotBuilt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.vaults.setListed(ours.RepoID)
	page, err := f.base.Skills(t.Context(), skillsGrant(true, ours), "")
	if err != nil || len(page.Skills) != 0 {
		t.Errorf("got %+v, %v, want no skills", page, err)
	}
}

// A file whose bytes no longer match the catalog isn't served.
func TestSkillFileMismatch(t *testing.T) {
	t.Parallel()
	f := skillsFixture(t)
	f.copy(ours.RepoID).setBlob(blobID(deployRef), []byte("# Reference\n\nOther steps.\n"))
	_, err := f.base.SkillFile(t.Context(), skillsGrant(true, ours, shared), "skill://ours/kb/lint/refs/how-to.md")
	if err == nil {
		t.Fatal("got no error, want one for bytes that don't match the digest")
	}
	if _, ok := errors.AsType[*knowledge.Error](err); ok {
		t.Errorf("got %v, want an internal error", err)
	}
}
