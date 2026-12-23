package release

import "fmt"

// RollbackPreflight is the retained renderer's successful read-only check.
// Activation reuses it only after the caller revalidates under the lock.
type RollbackPreflight struct {
	kept   Kept
	source string
	output string
}

// PreflightRollback checks the retained release before taking any lock that
// would create installation metadata. Its child must neither flush queued
// work nor migrate a legacy install record while resolving roots.
func (r Roots) PreflightRollback(o *Out, k Kept) *RollbackPreflight {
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
			return &RollbackPreflight{kept: k, source: source, output: output}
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
// renderer's preflight. Use the same source that preflight checked.
func (p *RollbackPreflight) Reactivate(r Roots, o *Out) int {
	r.Source = p.source
	return reactivate(r, o, p.kept, &p.output)
}
