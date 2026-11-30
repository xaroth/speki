# Skills

Speki can serve skills kept in vaults over MCP, through the MCP Skills extension
(`io.modelcontextprotocol/skills`). Hosts that support it, such as Claude Code, show them as
`<server>:<skill>` next to the user's own skills. This page covers turning it on, writing skills, what
speki checks, and what clients need.

Skills are experimental: the extension's spec and Claude Code's support for it are both in beta, and may
change in ways speki has to follow.

## Why

A team gets shared, versioned skills in every member's agent without installing anything per machine.
GitHub access decides who gets them: a user is served the skills of the listed vaults they can read. Any
MCP host with the extension works, not only one vendor's.

A Claude Code plugin marketplace backed by the same repository needs setup by every user, and has no
per-user access control: everyone who can add the marketplace gets every skill in it.

Skills are instructions by design, unlike documents ([security.md](security.md#skills-in-listed-vaults)).
That's why the operator, not a vault, decides which vaults may serve them.

## Turning it on

Both are needed:

1. The operator lists the vault in `skills.vaults` in speki's configuration and restarts speki
   ([running.md](running.md#configuration)).
2. The vault turns skills on with `skills: {}` in its `speki.yaml` ([vaults.md](vaults.md#spekiyaml)).

Whoever can push to a listed repository can give instructions to every user's agent. Only list
repositories whose writers you trust. Where that trust isn't there, a code-owner review ruleset adds
review, at the cost of speki's document writes to that vault ([vaults.md](vaults.md#skills)).

```yaml
skills:
  vaults:
    - repo: acme/platform-skills
    - repo: acme/speki-infra
      frontmatter: [allowed-tools]
```

- `repo` is `owner/repo`, in any letter case, each listed once.
- Order decides name clashes: when two vaults have a skill of the same name, a user who can read both is
  served the one from the vault listed first, and the other is reported as not served. Within a vault,
  skills go by name.
- `frontmatter` lists the frontmatter keys this vault's skills may use beyond the default ones
  ([Frontmatter](#frontmatter)). Keys are lower-case letters, digits and dashes. Only the operator can
  allow keys, since keys such as `allowed-tools` can grant permissions in some hosts, and `speki.yaml` is
  written by the same people as the skills.
- The list can only be set in the file. `SPEKI_SKILLS_VAULTS` set to an empty value clears it; any other
  value is an error.

Each listed name is bound to a repository ID at start: the vault restored from disk under that name, or
the repository the first discovery round finds under it. Speki logs the pair and serves skills only from
that repository ([operating.md](operating.md#logs)). It fails closed:

- A listed repository that appears after start, or a repository renamed onto a listed name, serves no
  skills until a restart.
- A vault the first discovery round missed because a request to GitHub failed serves no skills until a
  restart.
- A bound repository renamed off its listed name serves no skills while it has another name.
- Two vault copies on disk under one listed name, possible after a rename, bind in whichever order they're
  restored. When the wrong one wins, the name serves no skills until a restart.

Speki serves no skills from a vault until it has built the vault's skills catalog from its git copy, at
open and after each sync that changed `.skills` or `speki.yaml`. A listed vault without a valid `skills`
block serves none and reports it as a problem. Turning skills on in a vault that already has a `.skills`
folder serves whatever is in it.

## Turning it off

Empty `skills.vaults`, or remove the key, and restart. Speki then declares no extension, no `resources`
capability, no `speki:skills` scope and no checkbox, and tokens that carry the scope get no skills. To stop
one vault serving skills, remove it from the list and restart, or remove `skills` from its `speki.yaml`,
which takes effect at the next sync.

## Layout

```text
.skills/
  deploy/
    SKILL.md
    checklists/rollback.md
  review/
    SKILL.md
```

A skill is a folder directly under `.skills` holding a `SKILL.md`. Every other file in the folder, at any
depth, is a supporting file the skill can point to, a deeper `SKILL.md` included. A `SKILL.md` directly in
`.skills` is reported: it needs its own folder. Other files directly in `.skills`, such as a README, are
ignored.

`SKILL.md` starts with frontmatter:

```markdown
---
name: deploy
description: Deploy a service to production with our pipeline. Use when asked to ship, release or roll back a service.
---

# Deploying a service

1. ...
```

Skill files aren't documents: search, `list`, `read` and the other document tools never return them, and
the write tools refuse paths under `.skills`. Skills change through a pull request to the vault.

## What speki checks

A skill with any problem isn't served at all. Problems are reported per folder with the file and line
where possible. Speki writes every reason itself and never quotes the file.

### Files and limits

| Rule | Reason shown |
|---|---|
| The folder name is lower-case letters and digits, in groups joined by single dashes, at most 64 characters | `the folder name must be lower-case letters and digits, in groups joined by single dashes, at most 64 characters` |
| The folder has a `SKILL.md` directly in it | `no SKILL.md directly in the folder` |
| A `SKILL.md` sits in a skill's folder, not directly in `.skills` | `a skill needs its own folder: move it to .skills/<name>/SKILL.md` |
| Skill folders are plain folders | `skill folders must be plain folders; symlinks and submodules aren't followed` |
| Every file is a `.md` file | `only .md files are allowed in a skill` |
| No symlinks | `symlinks aren't allowed; commit the file itself` |
| No submodules | `submodules aren't allowed` |
| No Git LFS files | `a Git LFS pointer; commit the file itself, outside LFS` |
| Paths hold only `A-Z`, `a-z`, `0-9`, `.`, `_`, `-` and `/`, with no `.` or `..` segments | `the path may hold only letters A-Z and a-z, digits, '.', '_', '-' and '/'; rename it` |
| No two paths that differ only in letter case | `differs from another path in the skill only in letter case; rename one` |
| At most 1 MiB per file | `over the limit of 1 MiB per file` |
| At most 512 files per skill | `over the limit of 512 files per skill` |
| At most 16 MiB per skill | `over the limit of 16 MiB of files per skill` |
| At most 64 MiB of skill files per vault, counted in name order | `over the limit of 64 MiB of skill files per vault; skills are counted in name order` |
| Files are UTF-8 | `not UTF-8 text` |
| Every entry is a file | `not a file` |

### Text

Speki scans every file line by line, without a markdown parser, so its parsing is never what decides
whether text is hidden. These rules keep out text that GitHub's diff or rendered view doesn't show, and
text some hosts run as commands. Each rule is reported once per file, at its first line. The first four
rows share one report: a file gets one hidden-character problem, for the first such character.

| Rule | Reason shown |
|---|---|
| No control or format characters other than tab, and `\r` only in a `\r\n` line ending. That covers bidi controls, zero-width and Unicode tag characters | `control or format character U+XXXX; these can hide or reorder text, remove it` |
| No variation selectors | `variation selector U+XXXX; these can hide text, remove it` |
| No unassigned code points | `unassigned code point U+XXXX; remove it` |
| No byte order mark | `starts with a byte order mark; save the file without one` |
| No `<!` or `<?` anywhere: HTML comments, declarations and processing instructions render as nothing | `<! and <? aren't allowed: HTML comments and declarations don't render; rephrase, or outside code write &lt;` |
| No `]:` anywhere | `]: isn't allowed: it can end a link reference or footnote definition, which doesn't render; use inline links` |
| No `!` directly followed by a backtick | `! followed by a backtick runs a command on some hosts; put a space between them` |
| No code fence whose info string starts with `!` | `a code fence starting with ! runs a command on some hosts; remove the !` |

The scan doesn't skip code blocks. Write links inline, `[text](url)`: link reference and footnote
definitions are refused, and so is any other `]:`, since telling them apart needs a markdown parser. In
examples outside code, write `&lt;!--` for `<!--`; inside code, rephrase.

### Frontmatter

`SKILL.md` must start with a `---` line and close the frontmatter with a `---` line, at most 8 KiB between
them. Speki serves the frontmatter as JSON exactly as written, as the spec requires, so a host's YAML
parser has to read the same values speki does. The rules make sure it can.

- `name` is required, is text and matches the folder's name.
- `description` is required, non-empty text of at most 1,024 characters.
- Default keys: `name`, `description`, `license`, `compatibility`, `metadata`, `when_to_use`,
  `disable-model-invocation`, `user-invocable`, `argument-hint` and `arguments`. Any other key needs the
  operator's `frontmatter` list for the vault.
- Values are text, `true` or `false`, plain decimal integers within ±(2^53-1), and lists and maps of those.
- Quote any value or key that some YAML parser reads as something other than text: `yes`, `no`, `on`,
  `off`, `y`, `n`, numbers, versions such as `1.0`, dates, times such as `1:30`, `null`, `~`, `<<` and `=`. Write
  `version: "1.0"`, not `version: 1.0`.
- Folded `>` and literal `|` block values work.
- No YAML comments, anchors, aliases, tags or duplicate keys.
- `metadata` is a map, and its keys can't start with `io.modelcontextprotocol/`, which the spec reserves.

The reasons:

| Reason shown | Fix |
|---|---|
| `no frontmatter; start the file with a --- block holding name and description` | Add the block on line 1 |
| `the frontmatter has no closing --- line` | Close it |
| `close the frontmatter with ---, not ...` | Use `---` |
| `--- isn't allowed inside the frontmatter: some hosts end the frontmatter at the first ---` | Rephrase the value |
| `a frontmatter line starts with ..., which YAML reads as a document marker` | Indent or quote it |
| `the frontmatter is over the limit of 8 KiB` | Shorten it |
| `the frontmatter isn't valid YAML` | Fix the syntax |
| `the frontmatter holds more than one YAML document; make sure the closing line is exactly ---` | Fix the closing line |
| `the frontmatter must be a list of key: value lines` | Use a mapping at the top |
| `YAML comments aren't allowed in the frontmatter: GitHub doesn't show them` | Remove `#` comments |
| `YAML anchors and aliases aren't allowed in the frontmatter` | Write values out |
| `frontmatter keys must be text`, `frontmatter: keys must be text` or `frontmatter <key>: keys must be text` | Use text keys |
| `a frontmatter key appears more than once` | Remove the duplicate |
| `frontmatter key <key> isn't allowed; the operator can allow it for this vault` | Remove it, or ask the operator |
| `a frontmatter key isn't allowed; the operator can allow keys for this vault` | The same, for a key speki can't name |
| `frontmatter: a key is a word some YAML parsers read as a boolean; quote it` | Quote the key |
| `frontmatter: some YAML parsers read a key as a number, date or null, not text; quote it` | Quote the key |
| `frontmatter: keys can't hold line breaks or hidden characters` | Rename the key |
| `frontmatter <key>: some YAML parsers read this word as a boolean; quote it, or write true or false` | Quote it, or use `true`/`false` |
| `frontmatter <key>: some YAML parsers read this as a number, date or null, not text; quote it` | Quote it |
| `frontmatter <key>: control, format and other hidden characters aren't allowed` | Remove them |
| `frontmatter <key>: write booleans as lower-case true or false` | Lower-case it |
| `frontmatter <key>: integers must be plain decimal within ±(2^53-1); quote the value to keep it as text` | Quote it |
| `frontmatter <key>: floats aren't allowed; quote the value` | Quote it |
| `frontmatter <key>: dates aren't allowed; quote the value` | Quote it |
| `frontmatter <key>: empty and null values aren't allowed; give it a value or remove the key` | Set a value |
| `frontmatter <key>: YAML tags aren't allowed` | Remove the tag |
| `frontmatter <key>: a key appears more than once` | Remove the duplicate |
| `frontmatter <key>: this kind of value isn't allowed` | Use one of the value types above |
| `frontmatter <key>: this kind of value isn't allowed; quote the value` | Quote it |
| `frontmatter metadata: must be a map of keys to values` | Make it a map |
| `frontmatter metadata: keys starting with io.modelcontextprotocol/ are reserved by the MCP skills extension` | Rename the key |
| `frontmatter has no name; set it to the folder's name` | Add `name` |
| `frontmatter name: must be text` or `frontmatter name: must match the folder's name` | Set it to the folder's name |
| `frontmatter has no description; say what the skill is for` | Add `description` |
| `frontmatter description: must be text`, `frontmatter description: is empty; say what the skill is for` or `frontmatter description: longer than 1,024 characters` | Fix it |

`<key>` is the path to the value, such as `metadata.version` or `arguments[0]`.

### speki.yaml

| Reason shown, on `.skills` with file `speki.yaml` | Fix |
|---|---|
| `no skills block, so no skills are served; add skills: {}` | Add `skills: {}` |
| `the skills block is invalid, so no skills are served; write skills: {}` | Write exactly `skills: {}` |

### Per user

Two reasons depend on which listed vaults the user can read, so speki works them out per request and only
shows them to that user. They never name a vault the user can't read.

| Reason shown | Meaning |
|---|---|
| `name served by <vault>` | A vault earlier in `skills.vaults` has a valid skill of the same name. That skill keeps the name even when it's over the limit and not served itself |
| `over the host limit of 100` | The user is already served 100 skills |

Claude Code shows at most 100 skills per server. Speki applies that limit itself: it serves at most 100 per
user, taking skills in `skills.vaults` order and by name within a vault, and reports the rest.

## Checking skills before merging

`speki skills lint [--allow <keys>] <dir>` runs the same checks on a local checkout, for authors and CI.
Pass the vault's operator `frontmatter` list as `--allow`. It can't check name clashes or the 100 limit,
which depend on other vaults ([running.md](running.md#linting-skills)).

## Where problems show

`list` and `guide` show skills lines only in sessions with the `speki:skills` scope.

- [`list`](tools/list.md#skills): per vault, the skills the user is served and every problem, including
  that user's clash and limit reasons.
- [`guide`](tools/guide.md): the count and the problems.
- The status page: `skills` and `skill_problems` per vault, without the per-user reasons
  ([operating.md](operating.md#status-page)).
- The startup log: a line per listed vault with the skills served and problems, and warnings about
  bindings ([operating.md](operating.md#logs)).

## URIs

Every skill file has the URI `skill://<owner>/<repo>/<skill>/<file>`, each segment percent-encoded, such as
`skill://acme/platform-skills/deploy/SKILL.md` and
`skill://acme/platform-skills/deploy/checklists/rollback.md`. Owner and repository match in any letter
case; skill and file names match exactly. A skill's version is its folder's git tree hash. The MCP methods
are described in [tools/overview.md](tools/overview.md#skills).

## Signing in

When `skills.vaults` isn't empty, the consent page has a "Load skills from vaults" checkbox, ticked by
default. Left ticked, the token gets the `speki:skills` scope; unticked, the session gets no skills
([access.md](access.md#scopes)). The checkbox is the only explicit consent: Claude Code's default mode
loads skills without asking.

Tokens issued before skills were turned on lack the scope, and their users see no skills until they
reconnect. Only `guide` says so, and only agents read it, so announce the rollout to users and tell them
to reconnect.

## Clients

Claude Code, from v2.1.331, on MCP protocol `2026-07-28`.

- On Team and Enterprise logins, Claude Code loads MCP skills only after an admin sets
  `disableDirectMcpSkills: false`.
- Not every Claude Code surface or setup loads MCP skills. See
  [Where MCP skills are supported](https://code.claude.com/docs/en/mcp#where-mcp-skills-are-supported).
- Claude Code ignores `!` commands, `@` file references, `allowed-tools`, `hooks` and similar keys in MCP
  skills. Speki refuses `!` commands anyway, for other hosts and local copies.
- The skill listing gets about 1% of the context, and Claude Code drops the descriptions of the least-used
  skills first. Lead each description with when to use the skill, in around 200 characters.

Approval in Claude Code:

- In auto mode, the default, skills are approved by a classifier, without a prompt.
- A permission rule `ask Skill(mcp__<server>__*)` makes Claude Code ask every time.
- In the manual modes, approval is tied to a skill's set of files, so a changed skill is asked about again.
- A user hides one skill with `deny Skill(<your name for this server>:<skill>)`, using the name they gave
  the server in their client.
