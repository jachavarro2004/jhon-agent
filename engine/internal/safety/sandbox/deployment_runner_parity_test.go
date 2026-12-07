package sandbox

import (
	"slices"
	"testing"
)

// T286 S5 verifier, blocker 1: WrittenCalls reads every runner spelling the
// safety guard unwraps (engine/internal/safety/guard runners and runnerTarget,
// which looks a runner up by the base name of its program word, and lists
// pnpx as npx): the owner's yes to such a line covers the call the trusted
// cdk makes in the copy's place.
func TestS5VWrittenCallsReadEveryRunnerTheGuardUnwraps(t *testing.T) {
	for _, c := range []struct {
		line string
		want [][]string
	}{
		{"pnpx cdk deploy --profile prod", [][]string{{"cdk", "deploy", "--profile", "prod"}}},
		{"pnpx --yes cdk deploy", [][]string{{"cdk", "deploy"}}},
		{"/usr/bin/npx cdk deploy --profile prod", [][]string{{"cdk", "deploy", "--profile", "prod"}}},
		{"/usr/local/bin/pnpm exec cdk deploy", [][]string{{"cdk", "deploy"}}},
	} {
		if got := WrittenCalls(c.line, []string{"aws", "cdk"}); !slices.EqualFunc(got, c.want, slices.Equal) {
			t.Errorf("WrittenCalls(%q) = %q; want %q (the guard judges this line as the call)", c.line, got, c.want)
		}
	}
}
