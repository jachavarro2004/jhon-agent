package cli

import "testing"

// T286 S3b (L92): doctor says, in one line, that sandbox.deploy_profiles is
// empty while sandbox.deploy_tools is set, and how to list a profile;
// nothing otherwise.
func TestDoctorSaysNoDeployProfileIsListed(t *testing.T) {
	want := "sandbox.deploy_tools is set and sandbox.deploy_profiles lists no AWS profile, so a script's deploy tool gets no credentials through the bridge; the owner lists one with `jhon settings set sandbox.deploy_profiles <profile>`"
	if got := deployProfilesLine([]string{"aws"}, nil); got != want {
		t.Errorf("deploy_tools set, no profile:\n%q\nwant\n%q", got, want)
	}
	if got := deployProfilesLine(nil, nil); got != "" {
		t.Errorf("no deploy tool: %q; want none", got)
	}
	if got := deployProfilesLine([]string{"aws"}, []string{"prod"}); got != "" {
		t.Errorf("a profile listed: %q; want none", got)
	}
}
