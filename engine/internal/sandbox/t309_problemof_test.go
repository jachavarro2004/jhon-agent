package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// T309's adversarial round: the sandbox's wording keeps the system's error
// with its path, whatever the name holds, and a limit in whole KiB.
func TestT309ProblemOfKeepsTheSystemErrorWithItsPath(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads a mode 000 file")
	}
	dir := t.TempDir()
	for _, name := range []string{"w (a)", "w)\n(b", "f )"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x\n"), 0o000); err != nil {
			t.Fatal(err)
		}
		_, real, present, problem := readBounded(p, 1<<20)
		if want := "a file that cannot be opened (open " + p + ": permission denied)"; !present || real != "" || problem != want {
			t.Errorf("%q: present=%v real=%q problem=%q, want %q", name, present, real, problem, want)
		}
	}
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, make([]byte, 1501), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, problem := readBounded(big, 1500); problem != "a file of more than 1 KiB" {
		t.Errorf("over: %q", problem)
	}
}

// A negative limit admits no file, as before the readers were one (the
// round's A1): no caller passes one, and none gets a file by passing it.
func TestT309ANegativeLimitAdmitsNoFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f, present, problem := openBounded(p, -1)
	if f != nil {
		f.Close()
	}
	if f != nil || !present || problem != "a file of more than -1 KiB" {
		t.Errorf("openBounded: f=%v present=%v problem=%q", f != nil, present, problem)
	}
	if data, real, _, problem := readBounded(p, -1); data != nil || real != "" || problem != "a file of more than -1 KiB" {
		t.Errorf("readBounded: data=%v real=%q problem=%q", data, real, problem)
	}
}
