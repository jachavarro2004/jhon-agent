package version

import (
	"reflect"
	"testing"
)

func TestString(t *testing.T) {
	defer func(v, c, d string) { Version, Commit, Date = v, c, d }(Version, Commit, Date)
	for _, c := range []struct{ v, c, d, want string }{
		{"0.0.0-dev", "", "", "0.0.0-dev"},
		{"0.1.0", "0123456789abcdef", "2026-11-06T23:40:39-05:00", "0.1.0 (0123456789ab, 2026-11-06T23:40:39-05:00)"},
		{"0.1.0", "abc", "", "0.1.0 (abc)"},
	} {
		Version, Commit, Date = c.v, c.c, c.d
		if got := String(); got != c.want {
			t.Errorf("String() = %q, want %q", got, c.want)
		}
	}
}

func TestLDFlags(t *testing.T) {
	want := "-X " + Package + ".Version=0.1.0 -X " + Package + ".Commit=c -X " + Package + ".Date=d"
	if got := LDFlags("0.1.0", "c", "d"); got != want {
		t.Errorf("LDFlags = %q, want %q", got, want)
	}
}

// probe is a type of this package: its import path is the one every -X
// stamp must name.
type probe struct{}

// A Package that is not this package's import path builds fine and stamps
// nothing: the binary prints 0.0.0-dev.
func TestPackageIsThisPackagesImportPath(t *testing.T) {
	if got := reflect.TypeOf(probe{}).PkgPath(); got != Package {
		t.Errorf("Package = %q, but this package is %q", Package, got)
	}
}
