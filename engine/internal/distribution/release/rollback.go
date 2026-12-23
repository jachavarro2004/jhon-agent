package release

import (
	"bytes"
	"fmt"
	"io"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/render"
)

// RollbackPreflight is the retained renderer's successful read-only check.
// Activation reuses it only after the caller revalidates under the lock.
type RollbackPreflight struct {
	kept     Kept
	source   string
	output   string
	settings *RollbackSettings
}

// PreflightRollback checks the retained release before taking any lock that
// would create installation metadata. Its child must neither flush queued
// work nor migrate a legacy install record while resolving roots.
func (r Roots) PreflightRollback(o *Out, k Kept, settings *RollbackSettings) *RollbackPreflight {
	source := sourceOf(k.Dir, r.Source)
	var output string
	if err := checkClaudeMarkdownPreflight(); err != nil {
		output = err.Error()
	} else {
		cmd := releaseRenderer(k.Dir, "--preflight", "--source", source)
		cmd.Env = append(releaseProbeEnv(), "JHON_ROOT="+k.Dir, "JHON_SOURCE="+source, "JHON_IN_SANDBOX=1")
		out, err := cmd.CombinedOutput()
		output = Substituted(out)
		if err == nil {
			return &RollbackPreflight{kept: k, source: source, output: output, settings: settings}
		}
	}
	fmt.Fprintf(o.W, "release %s:\n", Tilde(k.Dir))
	fmt.Fprintln(o.E, output)
	o.Die(fmt.Sprintf("release %s failed the preflight; nothing was activated", k.Commit))
	return nil
}

// CheckSource rejects changes to source discovery after preflight.
func (p *RollbackPreflight) CheckSource(r Roots) error {
	if sourceOf(p.kept.Dir, r.Source) != p.source {
		return fmt.Errorf("the source changed while preparing rollback; retry")
	}
	return checkClaudeMarkdownPreflight()
}

// Reactivate runs the normal activation and recovery without rerunning the
// renderer's preflight. Revalidate at the last point before publishing current.
func (p *RollbackPreflight) Reactivate(r Roots, o *Out, check func() error) int {
	r.Source = p.source
	return reactivate(r, o, p.kept, p, check)
}

// The parent flushes the queue only after settlement. A retained installer
// still sees the owner's live settings and real install paths.
func (p *RollbackPreflight) install(current string, o *Out) bool {
	args := []string{"--install", "--source", p.source}
	env := append(releaseProbeEnv(), "JHON_ROOT="+current)
	if only := p.settings.only; only != "" {
		// A settings check immediately before exec cannot close the race
		// with an external editor. --only makes the approved write set an
		// upper bound, even when the child reads changed settings.
		args = append(args, "--only", only)
		env = append(env, render.RollbackScopedInstallEnv+"=1")
	}
	cmd := releaseRenderer(current, args...)
	cmd.Env = env
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = io.MultiWriter(o.W, &output), o.E
	if o.E == o.W {
		// One writer for both streams keeps exec from writing o.W from two
		// goroutines at once.
		cmd.Stderr = cmd.Stdout
	}
	if statusTo(cmd.Run(), o.E) != 0 {
		return false
	}
	if only := p.settings.only; only != "" {
		for _, line := range render.MissingRollbackNotices(only, output.String()) {
			fmt.Fprintln(o.W, line)
		}
	}
	return true
}
