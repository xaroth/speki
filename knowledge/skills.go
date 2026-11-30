package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/xaroth/speki/auth/access"
	"github.com/xaroth/speki/library/skills"
)

// skillsPage is how many skills one Skills call returns at most.
const skillsPage = 50

// skillScheme starts every skill URI: skill://<owner>/<repo>/<name>/<file>.
const skillScheme = "skill://"

// skillMain is the file that makes a folder a skill.
const skillMain = "SKILL.md"

// Skill is a skill a user is served.
type Skill struct {
	URI         string // of its SKILL.md
	Vault       string
	Name        string
	Description string
	Version     string // the skill folder's tree hash
	// Frontmatter is SKILL.md's frontmatter as JSON, as stored: hosts must get it unchanged.
	Frontmatter json.RawMessage
	Resources   []SkillResource // every file of the skill, SKILL.md included, by path
}

// SkillResource is one file of a skill.
type SkillResource struct {
	URI    string
	Digest string // "sha256:" and the hex digest of the bytes
	Size   int64
}

// SkillPage is one page of the skills a user is served.
type SkillPage struct {
	Skills []Skill
	// Next is the cursor for the next page; empty on the last one.
	Next string
}

// SkillContent is a skill file's bytes.
type SkillContent struct {
	URI     string
	Vault   string
	Skill   string
	Path    string // relative to the skill's folder
	Digest  string
	Content []byte
}

// VaultSkills is what one listed vault serves a user, and why the rest isn't served.
type VaultSkills struct {
	Vault  string
	Skills []Skill
	// Problems are the skill folders that aren't valid, the same for every user.
	Problems []skills.Problem
	// Dropped are valid skills this user isn't served: a name an earlier vault serves, or over the host's
	// limit. They depend on which vaults the user can read.
	Dropped []skills.Problem
}

// skillSet is one call's selection with the copies to read files from.
type skillSet struct {
	vaults   []string // listed vaults the user can read, in the operator's order
	results  map[string]skills.Result
	copies   map[string]Copy
	selected []skills.Selected
	dropped  []skills.Dropped
}

// selection computes the skills g is served: from the listed vaults it can read, in the operator's
// order. Without a skills session it's empty, as if no vault served skills.
func (b *Base) selection(g *access.Grant) skillSet {
	set := skillSet{results: map[string]skills.Result{}, copies: map[string]Copy{}}
	if !g.SkillsSession() {
		return set
	}
	readable := map[int64]string{}
	for _, v := range g.Readable() {
		readable[v.RepoID] = v.Name
	}
	var listed []skills.Vault
	for _, id := range b.vaults.SkillVaults() {
		name, ok := readable[id]
		if !ok {
			continue
		}
		c, ok := b.vaults.Copy(id)
		if !ok {
			continue
		}
		res, ok := c.Skills()
		if !ok {
			continue // not built yet: nothing served
		}
		set.vaults = append(set.vaults, name)
		set.results[name] = res
		set.copies[name] = c
		listed = append(listed, skills.Vault{Name: name, Skills: res.Skills})
	}
	set.selected, set.dropped = skills.Select(listed, func(string) bool { return true })
	return set
}

// Skills returns a page of the skills g is served, in the operator's order of vaults, then by name.
// cursor is empty for the first page, or a SkillPage.Next.
func (b *Base) Skills(_ context.Context, g *access.Grant, cursor string) (SkillPage, error) {
	set := b.selection(g)
	start := 0
	if cursor != "" {
		after, err := decodeCursor(cursor)
		if err != nil {
			return SkillPage{}, errorf(CodeInvalid, "the cursor isn't one speki gave out. Start again without it")
		}
		pos := -1
		for i, v := range set.vaults {
			if strings.EqualFold(v, after.Vault) {
				pos = i
			}
		}
		if pos < 0 {
			// The vault serves this user no skills any more, so the order the cursor counts on is gone.
			return SkillPage{}, errorf(CodeInvalid, "the cursor isn't valid any more. Start again without it")
		}
		start = len(set.selected)
		for i, s := range set.selected {
			vp := set.position(s.Vault)
			if vp > pos || vp == pos && s.Skill.Name > after.Name {
				start = i
				break
			}
		}
	}
	end := min(start+skillsPage, len(set.selected))
	page := SkillPage{}
	for _, s := range set.selected[start:end] {
		page.Skills = append(page.Skills, entry(s))
	}
	if end < len(set.selected) {
		last := set.selected[end-1]
		page.Next = encodeCursor(skillCursor{Vault: last.Vault, Name: last.Skill.Name})
	}
	return page, nil
}

func (s skillSet) position(vault string) int {
	for i, v := range s.vaults {
		if v == vault {
			return i
		}
	}
	return -1
}

// Skill returns the skill whose SKILL.md is at uri, if g is served it.
func (b *Base) Skill(_ context.Context, g *access.Grant, uri string) (Skill, error) {
	set := b.selection(g)
	s, file, ok := set.find(uri)
	if !ok || file.Path != skillMain {
		return Skill{}, skillNotFound(uri)
	}
	return entry(s), nil
}

// SkillFile returns the bytes of the skill file at uri, if g is served its skill. The bytes are checked
// against the catalog's size and digest, so they are what Skills announced.
func (b *Base) SkillFile(_ context.Context, g *access.Grant, uri string) (SkillContent, error) {
	set := b.selection(g)
	s, file, ok := set.find(uri)
	if !ok {
		return SkillContent{}, skillNotFound(uri)
	}
	raw, err := set.copies[s.Vault].Blob(file.SHA)
	if err != nil {
		return SkillContent{}, fmt.Errorf("%s: read skill file %s/%s: %w", s.Vault, s.Skill.Name, file.Path, err)
	}
	sum := sha256.Sum256(raw)
	if int64(len(raw)) != file.Size || "sha256:"+hex.EncodeToString(sum[:]) != file.Digest {
		return SkillContent{}, fmt.Errorf("%s: skill file %s/%s doesn't match its catalog entry", s.Vault, s.Skill.Name, file.Path)
	}
	return SkillContent{
		URI:     skillURI(s.Vault, s.Skill.Name, file.Path),
		Vault:   s.Vault,
		Skill:   s.Skill.Name,
		Path:    file.Path,
		Digest:  file.Digest,
		Content: raw,
	}, nil
}

// SkillReport returns, per listed vault g can read, the skills served, the folders that aren't valid and
// the skills this user isn't served. For the list tool's vault details.
func (b *Base) SkillReport(_ context.Context, g *access.Grant) []VaultSkills {
	set := b.selection(g)
	out := make([]VaultSkills, 0, len(set.vaults))
	byVault := map[string]*VaultSkills{}
	for _, v := range set.vaults {
		out = append(out, VaultSkills{Vault: v, Problems: set.results[v].Problems})
	}
	for i := range out {
		byVault[out[i].Vault] = &out[i]
	}
	for _, s := range set.selected {
		r := byVault[s.Vault]
		r.Skills = append(r.Skills, entry(s))
	}
	for _, d := range set.dropped {
		r := byVault[d.Vault]
		r.Dropped = append(r.Dropped, d.Problem)
	}
	return out
}

// find looks up a skill file by URI among the selected skills. Owner and repository match without regard
// to letter case, as GitHub's do; the skill's name and the file's path match exactly.
func (s skillSet) find(uri string) (skills.Selected, skills.File, bool) {
	vault, name, file, ok := parseSkillURI(uri)
	if !ok {
		return skills.Selected{}, skills.File{}, false
	}
	for _, sel := range s.selected {
		if !strings.EqualFold(sel.Vault, vault) || sel.Skill.Name != name {
			continue
		}
		for _, f := range sel.Skill.Files {
			if f.Path == file {
				return sel, f, true
			}
		}
		return skills.Selected{}, skills.File{}, false
	}
	return skills.Selected{}, skills.File{}, false
}

// parseSkillURI splits skill://<owner>/<repo>/<name>/<file> into the vault, the skill's name and the file's
// path in the skill folder, decoding each segment.
func parseSkillURI(uri string) (vault, name, file string, ok bool) {
	rest, ok := strings.CutPrefix(uri, skillScheme)
	if !ok {
		return "", "", "", false
	}
	segs := strings.Split(rest, "/")
	if len(segs) < 4 {
		return "", "", "", false
	}
	for i, seg := range segs {
		dec, err := url.PathUnescape(seg)
		if err != nil || dec == "" || strings.Contains(dec, "/") {
			return "", "", "", false
		}
		segs[i] = dec
	}
	return segs[0] + "/" + segs[1], segs[2], strings.Join(segs[3:], "/"), true
}

// skillURI builds the URI of a skill file, each segment percent-encoded.
func skillURI(vault, name, file string) string {
	parts := strings.Split(vault, "/")
	parts = append(parts, name)
	parts = append(parts, strings.Split(file, "/")...)
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return skillScheme + strings.Join(parts, "/")
}

func entry(s skills.Selected) Skill {
	out := Skill{
		URI:         skillURI(s.Vault, s.Skill.Name, skillMain),
		Vault:       s.Vault,
		Name:        s.Skill.Name,
		Description: s.Skill.Description,
		Version:     s.Skill.Version,
		Frontmatter: s.Skill.Frontmatter,
	}
	for _, f := range s.Skill.Files {
		out.Resources = append(out.Resources, SkillResource{
			URI:    skillURI(s.Vault, s.Skill.Name, f.Path),
			Digest: f.Digest,
			Size:   f.Size,
		})
	}
	return out
}

// skillNotFound is the one answer for every skill or file a user isn't served, whatever the reason, so
// the answer doesn't tell which skills exist in vaults they can't see.
func skillNotFound(uri string) *Error {
	return errorf(CodeNotFound, "there's no skill file at %s that you're served", uri)
}

// skillCursor is where a page of skills ended.
type skillCursor struct {
	Vault string `json:"v"`
	Name  string `json:"n"`
}

func encodeCursor(c skillCursor) string {
	raw, _ := json.Marshal(c) //nolint:errchkjson // two strings always marshal
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(s string) (skillCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return skillCursor{}, err
	}
	var c skillCursor
	err = json.Unmarshal(raw, &c)
	if err != nil {
		return skillCursor{}, err
	}
	if c.Vault == "" || c.Name == "" {
		return skillCursor{}, fmt.Errorf("cursor without a position")
	}
	return c, nil
}
