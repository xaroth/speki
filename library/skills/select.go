package skills

import (
	"fmt"
	"slices"
	"strings"
)

// MaxSelected is the most skills one user is served. Claude Code shows at most this many per server and
// drops the rest without saying so.
const MaxSelected = 100

// Vault is one listed vault's valid skills.
type Vault struct {
	Name   string
	Skills []Skill
}

// Selected is a skill a user is served.
type Selected struct {
	Vault string
	Skill *Skill
}

// Dropped is a valid skill a user isn't served, and why. It depends on which vaults the user can read, so
// it's computed per request and never stored.
type Dropped struct {
	Vault string
	Problem
}

// Select picks the skills a user is served from vaults, given in the operator's order. Only vaults
// readable reports true for count. Within a vault skills go by name; a name an earlier vault serves is
// dropped, and so is everything after the first MaxSelected.
func Select(vaults []Vault, readable func(vault string) bool) ([]Selected, []Dropped) {
	var selected []Selected
	var dropped []Dropped
	servedBy := make(map[string]string)
	for _, v := range vaults {
		if !readable(v.Name) {
			continue
		}
		skills := make([]*Skill, len(v.Skills))
		for i := range v.Skills {
			skills[i] = &v.Skills[i]
		}
		slices.SortFunc(skills, func(a, b *Skill) int { return strings.Compare(a.Name, b.Name) })
		for _, s := range skills {
			drop := func(reason string) {
				dropped = append(dropped, Dropped{
					Vault:   v.Name,
					Problem: Problem{Folder: folderPath(s.Name), Reason: reason},
				})
			}
			if winner, ok := servedBy[s.Name]; ok {
				drop("name served by " + winner)
				continue
			}
			servedBy[s.Name] = v.Name
			if len(selected) >= MaxSelected {
				drop(fmt.Sprintf("over the host limit of %d", MaxSelected))
				continue
			}
			selected = append(selected, Selected{Vault: v.Name, Skill: s})
		}
	}
	return selected, dropped
}
