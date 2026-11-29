package settings

import (
	"os"
	"testing"
)

// deployProfilesAccepted is what sandbox.deploy_profiles accepts, as a
// refusal names it.
const deployProfilesAccepted = `a list of AWS profile names, each of letters, digits, '.', '_', '@' or '-', such as default,prod; jhon settings set takes them separated by commas, and "" for none`

// T286 S3b (odd/tasks/phase2-guards.md L92): sandbox.deploy_profiles is
// the owner's list of the AWS profiles the bridge may hand a script's
// deploy tool credentials for; empty by default; `jhon settings` lists,
// sets and resets it as it does sandbox.deploy_tools, and refuses a name
// that could not be a profile's.
func TestSettingsListsSetsAndResetsDeployProfiles(t *testing.T) {
	h := newHome(t)
	if got, ok := find(list(t, h, h.dir), "sandbox.deploy_profiles"); !ok || !same(got.Value, []any{}) || got.Source != "default" {
		t.Errorf("sandbox.deploy_profiles by default = %#v; want an empty list from the default", got)
	}
	r := h.jhon(t, "set", "sandbox.deploy_profiles", "default,prod")
	if r.Code != 0 || r.Stdout != "sandbox.deploy_profiles = default; prod in ~/xdg-config/jhon/settings.toml\n" || r.Stderr != "" {
		t.Fatalf("set sandbox.deploy_profiles default,prod: exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if got, ok := find(list(t, h, h.dir), "sandbox.deploy_profiles"); !ok || !same(got.Value, []any{"default", "prod"}) || got.Source != "file" {
		t.Errorf("list --json after set: %#v; want [default prod] from the file", got)
	}
	saved, err := os.ReadFile(h.file())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"a b", "x;y", "pro/d", "$P"} {
		r := h.jhon(t, "set", "sandbox.deploy_profiles", bad)
		want := "jhon settings: sandbox.deploy_profiles: \"" + bad + "\" is not accepted (accepted: " + deployProfilesAccepted + ")\n"
		if r.Code != 2 || r.Stdout != "" || r.Stderr != want {
			t.Errorf("set sandbox.deploy_profiles %q: exit %d, stdout %q, stderr %q; want 2 and %q", bad, r.Code, r.Stdout, r.Stderr, want)
		}
		if now, _ := os.ReadFile(h.file()); string(now) != string(saved) {
			t.Errorf("set %q changed the settings:\n%s", bad, now)
		}
	}
	if r := h.jhon(t, "set", "sandbox.deploy_profiles", ""); r.Code != 0 || r.Stderr != "" {
		t.Fatalf("reset: exit %d, stderr %q", r.Code, r.Stderr)
	}
	if got, ok := find(list(t, h, h.dir), "sandbox.deploy_profiles"); !ok || !same(got.Value, []any{}) {
		t.Errorf("list --json after the reset: %#v; want an empty list", got)
	}
}
