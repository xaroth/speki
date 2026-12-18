# list

Lists the user's vaults, the vaults that cover a code repository, or the folders and documents in a vault.
Agents use it to browse when they don't know what to search for, and to find the vaults about the
repository they're working in.

## Input

| Input | Type | Default |
|---|---|---|
| `vault` | vault name | |
| `repositories` | up to 10 of: git remote URL, `host/owner/repo`, or `owner/repo` on github.com | |
| `path` | folder in the vault | the root |
| `recursive` | bool | false |
| `cursor` | the cursor the previous call ended with | |

All inputs are optional. Which ones are given picks one of three modes. Passing both `vault` and
`repositories` is `invalid`: `repositories` filters the list of vaults, so it has no meaning inside one.

## Without `vault`: the user's vaults

```text
acme/kb
Title: Infrastructure knowledge
Description: How our services are deployed and operated.
Repositories: github.com/acme/infra, github.com/acme/svc-*
Access: read and write. Documents: 412

acme/new
Title: New team notes
Not available: still building its index; try again shortly
```

The same vaults as [`guide`](guide.md), sorted by name: per vault its name, then the same title,
description, repositories and access or "Not available" lines, the skills lines below when they apply,
then a blank line. Frontmatter keys and guidelines are left out. When no vault is served yet, it starts
with "No vault is ready yet. Try again in a minute."

### Skills

A served vault in `skills.vaults`, in a session with the `speki:skills` scope, gets these lines after
`Access`. Speki writes every one of them; none quotes vault text.

```text
Skills: 2 served as MCP skills, not searchable
  skill://acme/skills/deploy/SKILL.md  version 4b825dc642cb6eb9a060e54bf8d69288fbee4904  description 112 characters
  skill://acme/skills/review/SKILL.md  version 9c1185a5c5e9fc54612808977ee8f548b2258d31  description 87 characters
Skills not served:
  .skills/lint/SKILL.md:5: frontmatter metadata.version: floats aren't allowed; quote the value
  .skills/oncall: name served by acme/platform-skills
Hide one skill: deny Skill(<your name for this server>:<skill>)
Skills change through a pull request to the vault's .skills folder, not the document tools.
```

- Each skill this user is served: its `SKILL.md` URI, version (the skill folder's tree hash) and the
  length of its description.
- "Skills not served": first the folders that aren't valid, with the file, line and reason; then the
  valid skills this user isn't served: "name served by <vault>" when a vault earlier in `skills.vaults`
  has a skill of that name, and "over the host limit of 100" past the first 100. Those two depend on which
  vaults the user can read, and only ever name a vault they can read.
- How to hide one skill in Claude Code, shown when the vault serves any. Speki doesn't know the name the
  user gave the server.
- Where skills change.

## With `repositories`: the vaults that cover them

Only the vaults whose `repositories` cover any of the given repositories, in the same form, unserved ones
included with their "Not available" line. No match isn't an error: speki lists every vault instead, as
without `repositories`, sets `uncovered`, and the text starts with "None of your vaults covers
<host/owner/repo> or <host/owner/repo>; these are all of them." The agent sees what else it can search
without a second call.

Taking several is for forks: a fork's `origin` is the fork, while vaults name the upstream repository. An
agent passes every remote of its checkout (`git remote -v`), and a vault covering any of them matches.

Each repository is normalized the same way `speki.yaml` entries are ([vaults.md](../vaults.md#repositories)):
scheme, user, port and `.git` are dropped, `ssh.github.com` becomes `github.com`, and ASCII letters are
lowercased; a query string or fragment is dropped, and a local path is refused with a hint to pass the
remote instead. So an agent can pass remote URLs as is; duplicates after normalizing are dropped. Error
messages never quote the input, because an HTTPS remote can carry a token: they name it by index,
`repositories[1]`.

## With `vault`: folders and documents

```text
runbooks/
services/
<results boundary="9f3c1a7e5b2d8c40">
README.md  About this vault  updated 2026-10-09
  What this vault holds and how it's organized.
</results boundary="9f3c1a7e5b2d8c40">
<guidelines boundary="9f3c1a7e5b2d8c40">
One page per service. ...
</guidelines boundary="9f3c1a7e5b2d8c40">
```

Folders come first, one per line. Documents go in one `results` fence: per document its path, title,
status in brackets when it isn't `active` and the day it was last updated, then its description on an
indented line when it has one. There's no version: `read` gives it, and an agent reads a document before
changing it.

- Entries are sorted by path, at most 200 per call, folders included. Without `recursive`, each subfolder
  is one entry ending in `/`. With it, every document under `path` is listed and there are no folder
  entries.
- When more entries follow, the documents are followed by "More entries follow: call list again with
  cursor "..."." The agent passes that as `cursor` with the same `vault` and `path`. Paging is by path
  rather than by offset, so the cursor stays valid when documents are added or removed in between. The
  cursor is the last path shown, base64url-encoded, so a path can't carry text into the result.
- The vault's guidelines come last, in a `guidelines` fence, when listing the vault's root without a
  cursor, so an agent that starts browsing a vault sees its rules.
- A document whose file can't be parsed is listed as `[broken]`, with its path as title.
- Titles are cut to 200 bytes and descriptions to 500.
- With nothing to show, the text says "This vault has no documents yet."

## Errors

| Code | When |
|---|---|
| `invalid` | Both `vault` and `repositories`; a malformed repository or more than 10; a cursor `list` didn't return, or from another listing |
| `not_found` | No such vault the user can read; a folder other than the root with nothing under it |
| `unavailable` | The vault is building, failed or gone |
