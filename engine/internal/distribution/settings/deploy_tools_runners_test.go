package settings

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// T293 U4: sandbox.deploy_tools refuses every program Jhon's guard reads
// as running another program or a command line, read from the guard's own
// tables so the two cannot drift (settings cannot import the guard: the
// guard imports workspace, which imports settings). The tables, parsed
// from their source:
//   - engine/internal/safety/shellparse: Wrappers, Shells, runnerGrammars, and the names
//     runs, Unwrap and precommand read (the external runners, the builtins
//     that run a string later, git's command keys, socat, nc, pee, zsh's
//     precommand modifiers);
//   - engine/internal/safety/guard: runners (the package runners), paneMultiplexers
//     (herdr), and rtk, which modelled reads by name.
//
// A name added to one of them fails here until settings refuses it.
func TestDeployToolsRefusesEveryRunnerTheGuardsTablesName(t *testing.T) {
	var names []string
	names = append(names, mapKeys(t, "../../safety/shellparse/read.go", "Wrappers")...)
	names = append(names, setArgs(t, "../../safety/shellparse/read.go", "Shells")...)
	names = append(names, mapKeys(t, "../../safety/shellparse/runners.go", "runnerGrammars")...)
	names = append(names, switchCases(t, "../../safety/shellparse/runners.go", "runs")...)
	names = append(names, switchCases(t, "../../safety/shellparse/runners.go", "Unwrap")...)
	names = append(names, comparedNames(t, "../../safety/shellparse/zsh.go", "precommand")...)
	names = append(names, mapKeys(t, "../../safety/guard/safety_programs.go", "runners")...)
	names = append(names, setArgs(t, "../../safety/guard/safety_programs.go", "paneMultiplexers")...)
	if !slices.Contains(comparedNames(t, "../../safety/guard/classrule.go", "modelled"), "rtk") {
		t.Fatal("modelled no longer reads rtk by name: update this test's source of it")
	}
	names = append(names, "rtk", "jhon", "claude", "pi", "codex")
	for _, want := range []string{"env", "bash", "setsid", "git", "socat", "noglob", "npx", "pipenv", "herdr"} {
		if !slices.Contains(names, want) {
			t.Fatalf("the tables read here no longer hold %s: update this test's sources (%v)", want, names)
		}
	}
	slices.Sort(names)
	for _, n := range slices.Compact(names) {
		if n == "{" || n == "-" {
			continue // zsh's `{` block and `-` precommand: no program a line can name as a deploy tool
		}
		if deployTool(n) {
			t.Errorf("sandbox.deploy_tools takes %q, which Jhon's guard reads as running another program", n)
		}
	}
}

func parsed(t *testing.T, file string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.FromSlash(file), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// literal is the string a basic literal holds, or "".
func literal(e ast.Expr) string {
	if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
		if s, err := strconv.Unquote(b.Value); err == nil {
			return s
		}
	}
	return ""
}

// assignedTo is the expression assigned to the package variable name in file.
func assignedTo(t *testing.T, file, name string) ast.Expr {
	t.Helper()
	var found ast.Expr
	ast.Inspect(parsed(t, file), func(n ast.Node) bool {
		if v, ok := n.(*ast.ValueSpec); ok {
			for i, id := range v.Names {
				if id.Name == name && i < len(v.Values) {
					found = v.Values[i]
				}
			}
		}
		return found == nil
	})
	if found == nil {
		t.Fatalf("%s: no variable %s", file, name)
	}
	return found
}

// mapKeys are the string keys of the map literal assigned to name.
func mapKeys(t *testing.T, file, name string) []string {
	t.Helper()
	lit, ok := assignedTo(t, file, name).(*ast.CompositeLit)
	if !ok {
		t.Fatalf("%s: %s is not a literal", file, name)
	}
	var out []string
	for _, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok && literal(kv.Key) != "" {
			out = append(out, literal(kv.Key))
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s: %s holds no key", file, name)
	}
	return out
}

// setArgs are the string arguments of the set(...) call assigned to name.
func setArgs(t *testing.T, file, name string) []string {
	t.Helper()
	call, ok := assignedTo(t, file, name).(*ast.CallExpr)
	if !ok {
		t.Fatalf("%s: %s is not a call", file, name)
	}
	var out []string
	for _, a := range call.Args {
		if s := literal(a); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// function is the declaration of fn in file.
func function(t *testing.T, file, fn string) *ast.FuncDecl {
	t.Helper()
	for _, d := range parsed(t, file).Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == fn && f.Recv == nil {
			return f
		}
	}
	t.Fatalf("%s: no func %s", file, fn)
	return nil
}

// switchCases are the string cases of the switches on `name` in fn.
func switchCases(t *testing.T, file, fn string) []string {
	t.Helper()
	var out []string
	ast.Inspect(function(t, file, fn).Body, func(n ast.Node) bool {
		s, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		if id, ok := s.Tag.(*ast.Ident); !ok || id.Name != "name" {
			return true
		}
		for _, c := range s.Body.List {
			for _, e := range c.(*ast.CaseClause).List {
				if v := literal(e); v != "" {
					out = append(out, v)
				}
			}
		}
		return true
	})
	if len(out) == 0 {
		t.Fatalf("%s: %s switches on no name", file, fn)
	}
	return out
}

// comparedNames are the strings fn compares `name` with (name == "x").
func comparedNames(t *testing.T, file, fn string) []string {
	t.Helper()
	var out []string
	ast.Inspect(function(t, file, fn).Body, func(n ast.Node) bool {
		if b, ok := n.(*ast.BinaryExpr); ok && b.Op == token.EQL {
			if id, ok := b.X.(*ast.Ident); ok && id.Name == "name" && literal(b.Y) != "" {
				out = append(out, literal(b.Y))
			}
		}
		return true
	})
	return out
}
