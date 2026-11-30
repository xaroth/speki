package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/xaroth/speki/auth/access"
)

// GuideInput takes nothing.
type GuideInput struct{}

// GuideOutput is how to use speki, and the user's vaults.
type GuideOutput struct {
	Guide  string         `json:"guide"`
	Vaults []VaultSummary `json:"vaults"`
}

func (s *Server) guide(ctx context.Context, g *access.Grant, _ GuideInput) (GuideOutput, string, error) {
	vaults, err := s.kb.Vaults(ctx, g)
	if err != nil {
		return GuideOutput{}, "", err
	}
	guide := guideText
	if strings.TrimSpace(s.id.Title) != "" || s.id.description() != "" {
		// Which speki this is comes first, for agents connected to more than one.
		head := "# " + oneLine(s.id.title()) + "\n\n"
		if desc := s.id.description(); desc != "" {
			head += desc + "\n\n"
		}
		guide = head + guideText
	}
	out := GuideOutput{Guide: guide, Vaults: vaultSummaries(vaults, true)}

	var b strings.Builder
	b.WriteString(guide)
	b.WriteString("\n## Your vaults\n")
	if served(vaults) == 0 {
		b.WriteString("\nNone is ready yet. Try again in a minute.\n")
	}
	if s.skills && !g.SkillsSession() {
		b.WriteString("\nSkills: this speki serves skills from vaults, but this session was connected without them. To get them, the user reconnects speki and keeps \"Load skills from vaults\" ticked.\n")
	}
	reports := s.skillReports(ctx, g)
	for i, v := range out.Vaults {
		fmt.Fprintf(&b, "\n### %s\n\n", oneLine(v.Vault))
		writeVaultDetails(&b, v)
		if r, ok := reports[strings.ToLower(v.Vault)]; ok && v.State == "" {
			writeSkills(&b, r, false)
		}
		if v.Format == "okf" {
			b.WriteString("Format: Open Knowledge Format (OKF), see below\n")
		}
		if len(v.Frontmatter) > 0 {
			fmt.Fprintf(&b, "Frontmatter keys you may also set: %s\n", oneLine(strings.Join(v.Frontmatter, ", ")))
		}
		if guidelines := vaults[i].Guidelines; guidelines != "" && v.State == "" {
			b.WriteString(fence("guidelines", guidelines))
		}
	}
	if slices.ContainsFunc(out.Vaults, func(v VaultSummary) bool { return v.Format == "okf" }) {
		b.WriteString("\n" + okfText)
	}
	return out, b.String(), nil
}
