package library

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/filemode"

	"github.com/xaroth/speki/library/gitsync"
	"github.com/xaroth/speki/library/skills"
	"github.com/xaroth/speki/vault"
)

// SkillVault is a vault the operator lets serve skills.
type SkillVault struct {
	Repo        string   // owner/repo, matched case-insensitively
	Frontmatter []string // keys its skills may use beyond the default ones
}

// catalog is a listed vault's skills at one commit. Kept in memory only: it's rebuilt from the git copy
// whenever the vault is opened.
type catalog struct {
	commit string
	tree   string // of the skills folder, "" without one
	config string // speki.yaml's blob SHA, "" without one
	off    bool   // speki.yaml doesn't turn skills on
	allow  []string
	result skills.Result
}

// Reasons recorded when a listed vault's speki.yaml doesn't turn skills on. Fixed text: never the YAML
// error, which can quote the file.
const (
	noSkillsBlock  = "no skills block, so no skills are served; add skills: {}"
	badSkillsBlock = "the skills block is invalid, so no skills are served; write skills: {}"
)

// listed returns the operator's entry for a vault name, by its index in Options.Skills.
func (l *Library) listed(name string) (int, bool) {
	for i, s := range l.opts.Skills {
		if strings.EqualFold(s.Repo, name) {
			return i, true
		}
	}
	return 0, false
}

// entry returns the operator's entry a vault serves skills under: the one its current name is listed
// as, if that name is bound to the vault's repository.
func (l *Library) entry(repoID int64, name string) (int, bool) {
	i, ok := l.listed(name)
	if !ok {
		return 0, false
	}
	l.skillsMu.Lock()
	defer l.skillsMu.Unlock()
	return i, l.skillIDs[i] == repoID
}

// bind ties a listed name to the repository found under it at start: restored from disk, or reported by
// the first discovery round. After FreezeSkills nothing is bound, so a repository that takes a listed
// name later, or a listed repository that appears later, serves no skills until a restart.
func (l *Library) bind(ctx context.Context, info vault.Vault) {
	i, ok := l.listed(info.Name)
	if !ok {
		return
	}
	l.skillsMu.Lock()
	bound := l.skillIDs[i]
	frozen := l.skillsFrozen
	if bound == 0 && !frozen {
		l.skillIDs[i] = info.RepoID
	}
	warn := !l.skillWarned[i] && (bound == 0 && frozen || bound != 0 && bound != info.RepoID)
	if warn {
		l.skillWarned[i] = true
	}
	l.skillsMu.Unlock()
	switch {
	case bound == 0 && !frozen:
		l.logger.InfoContext(ctx, "skills vault bound to its repository", "vault", info.Name, "repo_id", info.RepoID)
	case !warn:
	case bound == 0:
		l.logger.WarnContext(ctx, "a listed skills vault appeared after start; it serves no skills until a restart",
			"vault", info.Name, "repo_id", info.RepoID)
	default:
		l.logger.WarnContext(ctx, "a listed skills vault's name now belongs to another repository; it serves no skills",
			"vault", info.Name, "repo_id", info.RepoID, "bound_repo_id", bound)
	}
}

// FreezeSkills ends binding listed names to repositories. The service calls it after the first discovery
// round. Listed names with no repository by then serve no skills until a restart.
func (l *Library) FreezeSkills(ctx context.Context) {
	l.skillsMu.Lock()
	l.skillsFrozen = true
	var missing []string
	for i, id := range l.skillIDs {
		if id == 0 && !l.skillWarned[i] {
			l.skillWarned[i] = true
			missing = append(missing, l.opts.Skills[i].Repo)
		}
	}
	l.skillsMu.Unlock()
	for _, name := range missing {
		l.logger.WarnContext(ctx, "a listed skills vault wasn't found at start; it serves no skills until a restart", "vault", name)
	}
}

// SkillVaults returns the repository IDs of the vaults that serve skills, in the operator's order: listed,
// bound to that name, still under it, and served.
func (l *Library) SkillVaults() []int64 {
	l.skillsMu.Lock()
	ids := make([]int64, len(l.skillIDs))
	copy(ids, l.skillIDs)
	l.skillsMu.Unlock()
	var out []int64
	for i, id := range ids {
		if id == 0 {
			continue
		}
		v, ok := l.Vault(id)
		if !ok || !strings.EqualFold(v.Info().Name, l.opts.Skills[i].Repo) {
			continue
		}
		out = append(out, id)
	}
	return out
}

// Skills returns the vault's skills catalog at the index's commit: the valid skills and the problems with
// the rest. False until the catalog is built, and for vaults that aren't listed.
func (v *Vault) Skills() (skills.Result, bool) {
	c := v.skills.Load()
	if c == nil {
		return skills.Result{}, false
	}
	return c.result, true
}

// refreshSkills brings the vault's skills catalog to commit, the index's. It rebuilds only when the skills
// folder or speki.yaml changed since the last build. A failure leaves the vault with no catalog, so it
// serves no skills until a later sync builds one. Called with syncMu held.
func (l *Library) refreshSkills(ctx context.Context, v *Vault, commit string) error {
	info := v.Info()
	name := info.Name
	i, ok := l.entry(info.RepoID, name)
	if !ok {
		v.skills.Store(nil)
		v.setSkillCounts(0, 0)
		return nil
	}
	allow := l.opts.Skills[i].Frontmatter
	old := v.skills.Load()
	if old != nil && !slices.Equal(old.allow, allow) {
		old = nil // listed under another entry since: rebuild
	}
	if old != nil && old.commit == commit {
		return nil
	}

	v.gitMu.RLock()
	defer v.gitMu.RUnlock()
	fail := func(err error) error {
		v.skills.Store(nil)
		v.setSkillCounts(0, 0)
		if errors.Is(err, gitsync.ErrBroken) {
			v.broken.Store(true) // the next sync clones it again
		}
		return fmt.Errorf("skills catalog: %w", err)
	}
	tree, err := v.mirror.TreeAt(commit, skills.Dir)
	if err != nil {
		return fail(err)
	}
	config, err := v.mirror.BlobAt(commit, vault.ConfigFile)
	if err != nil {
		return fail(err)
	}
	if old != nil && old.tree == tree && old.config == config {
		next := *old
		next.commit = commit
		v.skills.Store(&next)
		return nil
	}

	err = l.skillBuilds.Acquire(ctx, 1)
	if err != nil {
		return fmt.Errorf("skills catalog: %w", err) // nothing failed: the catalog there stays
	}
	defer l.skillBuilds.Release(1)
	c, err := buildCatalog(v.mirror, l.skillBlob, commit, tree, config, allow)
	if err != nil {
		return fail(err)
	}
	v.skills.Store(c)
	v.setSkillCounts(len(c.result.Skills), len(c.result.Problems))
	if c.off {
		l.logger.WarnContext(ctx, "listed skills vault doesn't turn skills on in speki.yaml", "vault", name)
	}
	l.logger.InfoContext(ctx, "skills catalog built", "vault", name, "commit", commit,
		"skills", len(c.result.Skills), "problems", len(c.result.Problems))
	return nil
}

// buildCatalog reads a listed vault's skills at commit. Called with gitMu held.
func buildCatalog(
	m *gitsync.Mirror,
	blob func(*gitsync.Mirror, string) ([]byte, error),
	commit, tree, config string,
	allow []string,
) (*catalog, error) {
	c := &catalog{commit: commit, tree: tree, config: config, allow: allow}
	reason := noSkillsBlock
	if config != "" {
		raw, err := blob(m, config)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", vault.ConfigFile, err)
		}
		on, err := vault.ParseSkills(raw)
		switch {
		case err != nil:
			reason = badSkillsBlock
		case on:
			reason = ""
		}
	}
	if reason != "" {
		c.off = true
		c.result.Problems = []skills.Problem{{Folder: skills.Dir, File: vault.ConfigFile, Reason: reason}}
		return c, nil
	}
	if tree == "" {
		return c, nil
	}

	found, err := m.Entries(commit, skills.Dir)
	if err != nil {
		return nil, err
	}
	entries := make([]skills.Entry, 0, len(found))
	for _, e := range found {
		entries = append(entries, skills.Entry{Path: e.Path, Kind: kind(e.Mode), Size: e.Size, SHA: e.Blob})
	}
	c.result, err = skills.Validate(skills.Input{
		Entries: entries,
		Read:    func(e skills.Entry) ([]byte, error) { return blob(m, e.SHA) },
		Version: func(folder string) (string, error) { return m.TreeAt(commit, folder) },
		Allow:   allow,
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// kind maps a git file mode to what skills checks. Modes it doesn't know are left zero: not a file.
func kind(mode filemode.FileMode) skills.Kind {
	switch mode {
	case filemode.Regular:
		return skills.KindFile
	case filemode.Executable:
		return skills.KindExecutable
	case filemode.Symlink:
		return skills.KindSymlink
	case filemode.Submodule:
		return skills.KindSubmodule
	}
	return 0
}

// skillsStale reports whether a vault's catalog no longer fits its details: it serves skills under its
// name and has no catalog, or one built for another entry's frontmatter keys, or it doesn't and has one.
func (l *Library) skillsStale(v *Vault, info vault.Vault) bool {
	c := v.skills.Load()
	i, serves := l.entry(info.RepoID, info.Name)
	if !serves || c == nil {
		return serves != (c != nil)
	}
	return !slices.Equal(c.allow, l.opts.Skills[i].Frontmatter)
}

// refreshSkillsLater builds or drops a vault's catalog after a rename moved it onto or off the name it's
// bound to, outside the discovery round.
func (l *Library) refreshSkillsLater(ctx context.Context, v *Vault) {
	if v.syncMu.LockContext(ctx) != nil {
		return
	}
	defer v.syncMu.Unlock()
	if v.removed || v.mirror == nil || v.index == nil || v.index.Commit() == "" {
		return // the open that comes builds it
	}
	err := l.refreshSkills(ctx, v, v.index.Commit())
	if err != nil {
		l.logger.WarnContext(ctx, "building the skills catalog failed", "vault", v.Info().Name, "err", err)
	}
}

func (v *Vault) setSkillCounts(served, problems int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.status.Skills = served
	v.status.SkillProblems = problems
}
