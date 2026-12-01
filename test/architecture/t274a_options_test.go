package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// T274a (A4 of the second verify round): `jhon grant` and `jhon mode` reach
// an option only through its table (grant.GrantOptions, grant.ModeOptions),
// which guard.ownerAct reads too, and the handler map keyed by it: their
// sources compare no word with a literal option of their own. A `case a ==
// "--perm"` ahead of the table check would let the command take an option
// the guard does not read.
func TestT274aOptionParsersHoldNoLiteralOption(t *testing.T) {
	for _, rel := range []string{"engine/internal/cli/cmd_grant.go", "engine/internal/cli/cmd_mode.go"} {
		for _, at := range literalOptions(t, filepath.Join(support.Root(), rel)) {
			t.Errorf("%s compares a word with a literal option; reach it through its table and handler map instead", at)
		}
	}
}

// literalOptions are the places in file that compare with a string
// literal that is an option (a dash and more): an == or != operand, a case
// value, or an argument of a string or slice search.
func literalOptions(t *testing.T, file string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	option := func(e ast.Expr) bool {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return false
		}
		s, err := strconv.Unquote(lit.Value)
		return err == nil && len(s) > 1 && strings.HasPrefix(s, "-") && !strings.ContainsAny(s, " \t")
	}
	searches := map[string]bool{"HasPrefix": true, "HasSuffix": true, "EqualFold": true, "Contains": true, "Index": true, "Cut": true, "TrimPrefix": true, "CutPrefix": true}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if (x.Op == token.EQL || x.Op == token.NEQ) && (option(x.X) || option(x.Y)) {
				out = append(out, fset.Position(x.Pos()).String())
			}
		case *ast.CaseClause:
			for _, e := range x.List {
				if option(e) {
					out = append(out, fset.Position(e.Pos()).String())
				}
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && searches[sel.Sel.Name] {
				for _, a := range x.Args {
					if option(a) {
						out = append(out, fset.Position(a.Pos()).String())
					}
				}
			}
		}
		return true
	})
	return out
}
