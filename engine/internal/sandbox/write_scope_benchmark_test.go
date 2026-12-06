package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// T273b, S9: what the fence costs a run. The checks `jhon sandbox run`
// makes before it starts bubblewrap, on a real disk, with two
// sandbox.allow_write folders (a repository's top and a plain folder) and
// with none: `go test -run '^$' -bench T273bRunChecks -cpuprofile`.
func BenchmarkWriteScopeRunChecks(b *testing.B) {
	base, err := os.MkdirTemp("/var/tmp", "jhon-bench-")
	if err != nil {
		b.Skip(err)
	}
	b.Cleanup(func() { os.RemoveAll(base) })
	home := filepath.Join(base, "home")
	proj, repo, plain := filepath.Join(home, "proj"), filepath.Join(home, "Projects", "site"), filepath.Join(home, "Media")
	for _, d := range []string{proj, repo, plain, filepath.Join(home, ".cache")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			b.Fatal(err)
		}
	}
	for _, d := range []string{proj, repo} {
		if out, err := exec.Command("git", "init", "-q", d).CombinedOutput(); err != nil {
			b.Fatalf("git init: %v: %s", err, out)
		}
	}
	for name, allow := range map[string][]string{"none": nil, "two": {repo, plain}} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				in := Here()
				in.Home, in.Cwd, in.Roots, in.CommonDir = home, proj, []string{proj}, filepath.Join(proj, ".git")
				in.Env["HOME"] = home
				in.AllowWrite = allow
				in.Protected = []string{filepath.Join(home, ".config", "jhon", "settings.toml"), filepath.Join(home, ".local", "state", "jhon")}
				_ = KeptProblem(in, nil)
				_ = HookProblem(in)
				_ = SocketLinkProblem(in)
				_ = MissingAllowWrite(in)
				_, _ = Check(ThisHost(), in)
				_ = WritableAreas(in)
				_ = MadeMountPoints(in)
				_ = Args(in)
				_ = DockerNote(in)
			}
		})
	}
}
