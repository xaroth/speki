package skills

// Internal so the vault limit can be lowered: reaching 64 MiB would mean reading and hashing 64 MiB.

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestValidate_vaultLimit(t *testing.T) {
	t.Parallel()
	files := make(map[string][]byte)
	var entries []Entry
	for _, name := range []string{"c", "a", "b", "d"} {
		raw := fmt.Appendf(nil, "---\nname: %s\ndescription: Skill %s.\n---\n", name, name)
		p := ".skills/" + name + "/SKILL.md"
		files[p] = raw
		entries = append(entries, Entry{Path: p, Kind: KindFile, Size: int64(len(raw))})
	}
	lim := defaultLimits()
	lim.vaultSize = 2*int64(len(files[".skills/a/SKILL.md"])) + 1 // a and b fit, c doesn't

	res, err := validate(Input{
		Entries: entries,
		Read:    func(e Entry) ([]byte, error) { return files[e.Path], nil },
	}, lim)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range res.Skills {
		names = append(names, s.Name)
	}
	if diff := cmp.Diff([]string{"a", "b"}, names); diff != "" {
		t.Errorf("skills (-want +got):\n%s", diff)
	}
	reason := fmt.Sprintf("over the limit of %d bytes of skill files per vault; skills are counted in name order", lim.vaultSize)
	want := []Problem{
		{Folder: ".skills/c", Reason: reason},
		{Folder: ".skills/d", Reason: reason},
	}
	if diff := cmp.Diff(want, res.Problems); diff != "" {
		t.Errorf("problems (-want +got):\n%s", diff)
	}
}
