package grant

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type jsonlAppendCase struct {
	name string
	file func() string
	add  func() error
	line string
}

func targetJSONLAppends() []jsonlAppendCase {
	allowed := Allowed{At: "2026-01-01T00:00:00Z", Mode: "example", Root: "/example", Class: "example", What: "read <example>", Guard: "example"}
	noted := Noted{At: "2026-01-01T00:00:00Z", Root: "/example", Change: "example", Rule: "example", What: "example", Guard: "example"}
	history := Record{Class: "example", Root: "/example", GrantedAt: "2026-01-01T00:00:00Z", ExpiresAt: "2026-01-01T00:01:00Z"}
	return []jsonlAppendCase{
		{"allowed", AllowedFile, func() error { return RecordAllowed(allowed) },
			`{"at":"2026-01-01T00:00:00Z","mode":"example","root":"/example","class":"example","what":"read \u003cexample\u003e","guard":"example"}` + "\n"},
		{"noted", NotedFile, func() error { return RecordNoted(noted) },
			`{"at":"2026-01-01T00:00:00Z","root":"/example","change":"example","rule":"example","what":"example","guard":"example"}` + "\n"},
		{"grant-history", HistoryFile, func() error { return appendHistory(history) },
			`{"class":"example","root":"/example","granted_at":"2026-01-01T00:00:00Z","expires_at":"2026-01-01T00:01:00Z"}` + "\n"},
	}
}

func TestJSONLAppendCompatibility(t *testing.T) {
	for _, tc := range targetJSONLAppends() {
		t.Run(tc.name, func(t *testing.T) { checkJSONLAppend(t, tc) })
	}
}

func TestOtherJSONLAppendCompatibility(t *testing.T) {
	bridge := BridgeCall{At: "2026-01-01T00:00:00Z", Root: "/example", Run: 1, Tool: "example", Call: []string{"show"}, Cwd: "/example"}
	// Only a synthetic history line, not an active grant or a grant action.
	always := AlwaysRecord{Record: Record{Class: "example", Root: "/example"}, Scope: ScopeAlways}
	for _, tc := range []jsonlAppendCase{
		{"bridge", BridgeFile, func() error { return RecordBridgeCall(bridge) },
			`{"at":"2026-01-01T00:00:00Z","root":"/example","run":1,"tool":"example","call":["show"],"cwd":"/example","ran":false}` + "\n"},
		{"always-history", AlwaysHistoryFile, func() error { return appendLine(AlwaysHistoryFile(), always) },
			`{"class":"example","root":"/example","granted_at":"","expires_at":"","scope":"always"}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) { checkJSONLAppend(t, tc) })
	}
}

func checkJSONLAppend(t *testing.T, tc jsonlAppendCase) {
	t.Helper()
	t.Run("regular", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		file := tc.file()
		if err := tc.add(); err != nil {
			t.Fatal(err)
		}
		checkBytes := func(want string) {
			t.Helper()
			if got, err := os.ReadFile(file); err != nil || string(got) != want {
				t.Fatalf("log = %q, %v; want %q", got, err, want)
			}
		}
		mode := func(path string) os.FileMode {
			t.Helper()
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			return fi.Mode().Perm()
		}
		checkBytes(tc.line)
		if runtime.GOOS != "windows" {
			if got := mode(file); got != 0o600 {
				t.Errorf("new file permissions = %04o; want 0600", got)
			}
			if got := mode(filepath.Dir(file)); got != 0o700 {
				t.Errorf("new directory permissions = %04o; want 0700", got)
			}
		}
		if err := os.Chmod(file, 0o640); err != nil {
			t.Fatal(err)
		}
		before := mode(file)
		if err := tc.add(); err != nil {
			t.Fatal(err)
		}
		checkBytes(tc.line + tc.line)
		if got := mode(file); got != before {
			t.Errorf("existing file permissions changed from %04o to %04o", before, got)
		}
	})
	t.Run("directory collision", func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		file := tc.file()
		if err := os.MkdirAll(file, 0o700); err != nil {
			t.Fatal(err)
		}
		// The existing directory is a benign name collision. Compare the
		// append error with the platform's ordinary OS open diagnostic.
		f, want := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if want == nil {
			f.Close()
			t.Fatal("expected opening a directory for writing to fail")
		}
		got := tc.add()
		if _, ok := got.(*os.PathError); !ok || got.Error() != want.Error() {
			t.Errorf("append error = %T %v; want %T %v", got, got, want, want)
		}
		if entries, err := os.ReadDir(file); err != nil || len(entries) != 0 {
			t.Errorf("existing directory changed: %v, %v", entries, err)
		}
	})
}

// Inspect the append wiring without exercising a hook or creating a mode or
// grant record. The public histories must go through the bounded writer even
// though ordinary fixtures work with either writer.
func TestJSONLAppendUsesBoundedWriter(t *testing.T) {
	for _, tc := range []struct{ file, caller, callee, path string }{
		{"mode.go", "SetMode", "appendBoundedLine", "ModeHistoryFile()"},
		{"mode.go", "RecordAllowed", "appendBoundedLine", "AllowedFile()"},
		{"mode.go", "RecordNoted", "appendBoundedLine", "NotedFile()"},
		{"mode.go", "appendBoundedLine", "boundedfile.Append", "file"},
		{"grant.go", "appendHistory", "appendBoundedLine", "HistoryFile()"},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			source, err := parser.ParseFile(token.NewFileSet(), tc.file, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, decl := range source.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name.Name != tc.caller {
					continue
				}
				for n := range ast.Preorder(fn.Body) {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						continue
					}
					switch name := types.ExprString(call.Fun); name {
					case "appendLine", "os.OpenFile":
						t.Errorf("%s bypasses bounded append via %s", tc.caller, name)
					case tc.callee:
						if len(call.Args) > 0 && types.ExprString(call.Args[0]) == tc.path {
							count++
						}
					}
				}
			}
			if count != 1 {
				t.Errorf("%s: %s calls %s on %s %d times; want 1", tc.file, tc.caller, tc.callee, tc.path, count)
			}
		})
	}
}

func BenchmarkJSONLAppend(b *testing.B) {
	for _, tc := range targetJSONLAppends() {
		b.Run(tc.name, func(b *testing.B) {
			b.Setenv("XDG_STATE_HOME", b.TempDir())
			// Time appends to an existing regular file, not initial creation.
			if err := tc.add(); err != nil {
				b.Fatal(err)
			}
			initial, err := os.Stat(tc.file())
			if err != nil || initial.Size() == 0 {
				b.Fatalf("initial append: %v, %v", initial, err)
			}
			for b.Loop() {
				if err := tc.add(); err != nil {
					b.Fatal(err)
				}
			}
			end, err := os.Stat(tc.file())
			if err != nil || end.Size() != int64(b.N+1)*initial.Size() {
				b.Fatalf("size after %d appends: %v, %v", b.N+1, end, err)
			}
		})
	}
}
