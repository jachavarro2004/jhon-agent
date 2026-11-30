package sandbox

import (
	"os"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// Lines S5 does not take: base against candidate, output compared.
func TestT286S5VSameAsBase(t *testing.T) {
	base, cand := os.Getenv("V_BASE"), os.Getenv("V_CAND")
	if base == "" || cand == "" {
		t.Skip("set V_BASE and V_CAND")
	}
	report := `trap "{ command pwd -P >| /tmp/jhon-cwd-0123456789abcdef0123456789abcdef; } 2>/dev/null" EXIT; __jhon_sandbox_command=$1; set --; eval " $__jhon_sandbox_command"`
	for _, c := range [][]string{
		{"sh", "-c", "aws s3 ls --profile prod"},
		{"sh", "-c", "sam deploy --profile prod"},
		{"sh", "-c", "cdk deploy --profile prod; cdk synth"},
		{"bash", "-c", report, "bash", "cdk deploy --profile prod"},
		{"bash", "-c", report, "bash", "aws s3 ls --profile prod"},
		{"sh", "-c", "npx cdk deploy --profile staging"},
		{"bash", "-c", report, "bash", "npx cdk deploy --profile staging"},
		{"sh", "-c", "echo npx cdk deploy"},
	} {
		var outs []support.Result
		for _, bin := range []string{base, cand} {
			b := s5Box(t, `"default", "prod"`)
			r := support.Run(t, support.Cmd{Args: append([]string{bin, "sandbox", "run", "--"}, c...), Dir: b.proj, Env: b.env})
			r.Stderr = strings.ReplaceAll(r.Stderr, b.base, "<B>")
			r.Stdout = strings.ReplaceAll(r.Stdout, b.base, "<B>")
			outs = append(outs, r)
		}
		same := outs[0].Code == outs[1].Code && outs[0].Stdout == outs[1].Stdout && outs[0].Stderr == outs[1].Stderr
		t.Logf("%q identical=%v", c[len(c)-1], same)
		if !same {
			t.Logf("  base %d %q\n  cand %d %q", outs[0].Code, outs[0].Stderr, outs[1].Code, outs[1].Stderr)
		}
	}
}
