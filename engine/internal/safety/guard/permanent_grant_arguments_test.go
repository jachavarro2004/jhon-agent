package guard

// T274a verify (S10, L222): an agent never creates an always grant. The
// owner's-act reader reads arguments, not the program's name, so a copied
// or linked jhon binary and `go run …/cmd/jhon` are refused whatever order
// --always and --folder take. Target: engine/internal/safety/guard/permanent_grant_arguments_test.go.

import "testing"

func TestOwnerActReadsAlwaysAndFolderInAnyOrder(t *testing.T) {
	for _, words := range [][]string{
		{"grant", "--always", "push"},
		{"grant", "--always", "--root", "/r", "gh-write", "remote"},
		{"grant", "--root", "/r", "--always", "push"},
		{"grant", "--folder", "/x", "--always", "outside-write"},
		{"grant", "--always", "--folder", "/x", "outside-write"},
		{"grant", "--folder", "/x", "--folder", "/y", "--always", "outside-write"},
		{"run", "./engine/cmd/jhon", "grant", "--always", "push"},
		{"grant", "--always"}, // xargs supplies the class
	} {
		if got := ownerAct(words); got != "grant" {
			t.Errorf("ownerAct(%q) = %q, want grant", words, got)
		}
	}
}
