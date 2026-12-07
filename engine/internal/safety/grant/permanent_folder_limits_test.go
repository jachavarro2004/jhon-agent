package grant

// T274a verify (S6, S10): an outside-write always never names a system
// folder, nor a folder that holds one the fence refuses (the runtime
// directory under /run/user). Target: engine/internal/safety/grant/permanent_folder_limits_test.go.

import "testing"

func TestAlwaysFolderRefusesRunAndParentsOfARefusedFolder(t *testing.T) {
	old := AlwaysFence
	t.Cleanup(func() { AlwaysFence = old })
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt+"/run")
	AlwaysFence = func(f string) string {
		if f == rt+"/run" {
			return "the sandbox hides it"
		}
		return ""
	}
	for _, f := range []string{"/run", "/run/user"} {
		if why := hardLine(f); why == "" {
			t.Errorf("hardLine(%s) admits a system folder", f)
		}
	}
	if why := hardLine(rt); why == "" {
		t.Errorf("hardLine(%s) admits the folder that holds XDG_RUNTIME_DIR", rt)
	}
}
