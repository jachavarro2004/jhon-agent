package guard

import (
	"slices"
	"testing"
)

// RunnerTarget (T286 S5): the words the guard judges a runner's line by,
// which the sandbox's bridge reads with it; nil for a shell string or no
// program.
func TestRunnerTargetIsTheGuardsReading(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want []string
	}{
		{"npx", []string{"--yes", "-p", "aws-cdk", "cdk", "deploy"}, []string{"cdk", "deploy"}},
		{"pnpx", []string{"cdk", "deploy"}, []string{"cdk", "deploy"}},
		{"pnpm", []string{"--filter", "infra", "exec", "cdk", "deploy"}, []string{"cdk", "deploy"}},
		{"pnpm", []string{"cdk", "deploy"}, nil},
		{"npx", []string{"-c", "cdk deploy"}, nil},
		{"npm", []string{"run", "deploy"}, nil},
		{"cdk", []string{"deploy"}, nil},
	} {
		if got := RunnerTarget(c.name, c.args); !slices.Equal(got, c.want) {
			t.Errorf("RunnerTarget(%s, %q) = %q; want %q", c.name, c.args, got, c.want)
		}
	}
}
