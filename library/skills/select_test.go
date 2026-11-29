package skills_test

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/xaroth/speki/library/skills"
)

func vault(name string, skillNames ...string) skills.Vault {
	v := skills.Vault{Name: name}
	for _, s := range skillNames {
		v.Skills = append(v.Skills, skills.Skill{Name: s})
	}
	return v
}

// picked is a selection reduced to vault/name pairs.
type picked struct{ Vault, Name string }

func flatten(sel []skills.Selected) []picked {
	var out []picked
	for _, s := range sel {
		out = append(out, picked{s.Vault, s.Skill.Name})
	}
	return out
}

func readAll(string) bool { return true }

func readOnly(vaults ...string) func(string) bool {
	return func(v string) bool {
		for _, r := range vaults {
			if r == v {
				return true
			}
		}
		return false
	}
}

func dropped(vault, name, reason string) skills.Dropped {
	return skills.Dropped{Vault: vault, Problem: skills.Problem{Folder: ".skills/" + name, Reason: reason}}
}

func TestSelect(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name        string
		vaults      []skills.Vault
		readable    func(string) bool
		want        []picked
		wantDropped []skills.Dropped
	}{
		{
			name:     "list order, then name",
			vaults:   []skills.Vault{vault("acme/b", "zeta", "alpha"), vault("acme/a", "beta")},
			readable: readAll,
			want:     []picked{{"acme/b", "alpha"}, {"acme/b", "zeta"}, {"acme/a", "beta"}},
		},
		{
			name:        "earlier vault wins a clash",
			vaults:      []skills.Vault{vault("acme/first", "deploy"), vault("acme/second", "deploy", "review")},
			readable:    readAll,
			want:        []picked{{"acme/first", "deploy"}, {"acme/second", "review"}},
			wantDropped: []skills.Dropped{dropped("acme/second", "deploy", "name served by acme/first")},
		},
		{
			name:     "an unreadable winner is never named",
			vaults:   []skills.Vault{vault("acme/private", "deploy"), vault("acme/public", "deploy")},
			readable: readOnly("acme/public"),
			want:     []picked{{"acme/public", "deploy"}},
		},
		{
			name:     "nothing readable",
			vaults:   []skills.Vault{vault("acme/private", "deploy")},
			readable: readOnly(),
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			sel, drops := skills.Select(testCase.vaults, testCase.readable)
			if diff := cmp.Diff(testCase.want, flatten(sel)); diff != "" {
				t.Errorf("selected (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(testCase.wantDropped, drops); diff != "" {
				t.Errorf("dropped (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSelect_limit(t *testing.T) {
	t.Parallel()
	var first, second []string
	for i := range 60 {
		first = append(first, fmt.Sprintf("a%02d", i))
		second = append(second, fmt.Sprintf("b%02d", i))
	}
	second = append(second, "a00") // a clash is dropped before the limit is counted
	vaults := []skills.Vault{vault("acme/first", first...), vault("acme/second", second...)}

	sel, drops := skills.Select(vaults, readAll)
	var want []picked
	for _, n := range first {
		want = append(want, picked{"acme/first", n})
	}
	for _, n := range second[:40] {
		want = append(want, picked{"acme/second", n})
	}
	if diff := cmp.Diff(want, flatten(sel)); diff != "" {
		t.Errorf("selected (-want +got):\n%s", diff)
	}
	wantDropped := []skills.Dropped{dropped("acme/second", "a00", "name served by acme/first")}
	for _, n := range second[40:60] {
		wantDropped = append(wantDropped, dropped("acme/second", n, "over the host limit of 100"))
	}
	if diff := cmp.Diff(wantDropped, drops); diff != "" {
		t.Errorf("dropped (-want +got):\n%s", diff)
	}

	// Without the first vault, the second fits.
	sel, drops = skills.Select(vaults, readOnly("acme/second"))
	if len(sel) != 61 || len(drops) != 0 {
		t.Errorf("got %d selected and %d dropped, want 61 and 0", len(sel), len(drops))
	}
}
