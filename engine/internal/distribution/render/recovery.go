package render

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/manifest"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
)

// RecoveryTarget is a projection an install can touch. Tree includes its
// contents; ReplaceLink means the renderer does not write through a link.
type RecoveryTarget struct {
	Path         string
	Tree         bool
	ReplaceLink  bool
	MarkdownHome string // CLAUDE.md: only back up an in-home target with a planned write
	LinkIfAbsent string // instead of saving contents, watch for this exact new link
}

// RecoveryTargets locates generated state before switching current. The
// incoming binary may predate recovery, so the caller saves these entries
// itself rather than asking that binary to undo its writes.
func RecoveryTargets(root, source string) ([]RecoveryTarget, error) {
	e := &engine{root: root, home: profiles.HomeDir(), args: args{source: &source}}
	data, err := boundedfile.Read(filepath.Join(root, ProseDir, "agents.yaml"), boundedfile.FileLimit, boundedfile.NoFollow)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	e.m = manifest.Parse(jscompat.DecodeUTF8(data))
	var targets []RecoveryTarget
	add := func(link bool, paths ...string) {
		for _, p := range paths {
			targets = append(targets, RecoveryTarget{Path: p, ReplaceLink: link})
		}
	}
	add(true, e.cliLink())
	owned := func(dir, record, suffix string, tree bool) error {
		data, err := boundedfile.Read(record, boundedfile.FileLimit, boundedfile.NoFollow)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, name := range recordedNames(jscompat.DecodeUTF8(data)) {
			targets = append(targets, RecoveryTarget{Path: filepath.Join(dir, name+suffix), Tree: tree, ReplaceLink: true})
		}
		return nil
	}
	if err := owned(e.skillsRoot(), e.ownedRecord(), "", true); err != nil {
		return nil, err
	}
	add(true, e.ownedRecord())
	if on, _ := settings.RuntimeOn("claude-code"); on {
		targets = append(targets, RecoveryTarget{Path: e.claudeMd(), MarkdownHome: e.home})
		add(false, e.agentsRecord(), filepath.Join(root, ProseDir, filepath.Base(e.fullFile("claude-code"))))
		add(true, e.settings())
		add(true, e.obsoleteCommands()...)
		if err := owned(e.claudeAgents(), e.agentsRecord(), ".md", false); err != nil {
			return nil, err
		}
		for _, name := range e.m.AgentNames() {
			if namePattern.MatchString(name) {
				add(false, filepath.Join(e.claudeAgents(), name+".md"))
			}
		}
	}
	if on, _ := settings.RuntimeOn("pi"); on {
		add(false, e.piSettings(), e.piConfig(), e.piMcpFile(), e.piPromptFile(), e.piWriterFile(), e.piLeanFile(),
			e.piRecord(), e.piPromptsRecord(), e.piProviderWrapper(), filepath.Join(root, ProseDir, filepath.Base(e.fullFile("pi"))),
			filepath.Join(e.piHome(), "themes", themeName+".json"))
		add(true, e.piBridgeConfig(), filepath.Join(e.piHome(), "claude-code-provider.mjs"))
		for _, pair := range [][2]string{{e.piAgents(), e.piRecord()}, {e.piPrompts(), e.piPromptsRecord()}} {
			if err := owned(pair[0], pair[1], ".md", false); err != nil {
				return nil, err
			}
		}
		for _, a := range e.roles() {
			if namePattern.MatchString(a.Name) {
				add(false, filepath.Join(e.piAgents(), a.Name+".md"))
			}
		}
		// Save only the absence of links the renderer would add. Never copy
		// the owner's credentials or follow credential links.
		for _, name := range (pi{e}).piLinks() {
			targets = append(targets, RecoveryTarget{Path: filepath.Join(e.piHome(), name), LinkIfAbsent: filepath.Join(e.piOwner(), name)})
		}
	}
	return targets, nil
}
