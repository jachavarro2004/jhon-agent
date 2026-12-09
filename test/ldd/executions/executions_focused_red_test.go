package executions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestExecutionsFocusedRed(t *testing.T) {
	const node = "tests/test_util.py::test_x[it's $(touch INJECTED)]"
	for _, tc := range []struct {
		name, output, exit string
		red                bool
	}{
		{"passed", "1 passed in 0.01s", "0", false},
		{"matched", "FAILED " + node + " - assert False\n1 failed in 0.01s", "1", true},
		{"unrelated", "FAILED tests/test_util.py::test_other - assert False\n1 failed in 0.01s", "1", false},
		{"service", "FAILED " + node + " - Connection refused\n1 failed in 0.01s", "1", false},
		{"service timeout", "FAILED " + node + " - requests.exceptions.ReadTimeout: backend timed out\n1 failed in 0.01s", "1", false},
		{"fixture", "ERROR " + node + " - fixture setup\n1 error in 0.01s", "1", false},
		{"usage", "FAILED " + node + "\n1 failed in 0.01s", "4", false},
		{"collection", "ERROR collecting tests/test_util.py\n1 error in 0.01s", "2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := lddtest.NewPytestProject(t)
			// Keep a real complete last-run record; its testmon history is still cold.
			lddtest.Equal(t, p.Jhon(t, nil, "executions", "run", "c1").Code, 0)
			original := support.Read(t, filepath.Join(p.Root, lddtest.Record))
			bin := lddtest.Temp(t)
			support.Write(t, bin, map[string]string{"uv": `#!/bin/sh
case " $* " in *' --collect-only '*) printf '%s\n1 test collected in 0.01s\n' "$NODE"; exit 0;; esac
printf '%s\n' "$@" >> "$FOCUSED_ARGS"
printf '= short test summary info =\n%s\n' "$OUT"
exit "$CODE"
`})
			if err := os.Chmod(filepath.Join(bin, "uv"), 0755); err != nil {
				t.Fatal(err)
			}
			log := filepath.Join(bin, "args")
			env := []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "FOCUSED_ARGS=" + log, "JHON_EXECUTIONS_REPORT=" + filepath.Join(bin, "reports"), "NODE=" + node, "OUT=" + tc.output, "CODE=" + tc.exit}
			r := p.Jhon(t, env, "executions", "run", "c1", "--affected", "base", "--red-case", "lib/"+node)
			wantCode := 1
			if tc.exit == "0" {
				wantCode = 0
			}
			lddtest.Equal(t, r.Code, wantCode, r.Out())
			lddtest.Equal(t, strings.Contains(r.Out(), "focused RED recorded"), tc.red, r.Out())
			args := support.Read(t, log)
			lddtest.Equal(t, strings.HasSuffix(args, "\n"+node+"\n"), true, args)
			lddtest.Equal(t, lddtest.Exists(filepath.Join(p.Root, "lib", "INJECTED")), false)
			lddtest.Equal(t, lddtest.Exists(filepath.Join(bin, "reports")), false, "a job runner receives no closing-record path")
			lddtest.Equal(t, support.Read(t, filepath.Join(p.Root, lddtest.Record)), original)
			lddtest.Equal(t, lddtest.Exists(p.Data), false)
			closing := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--json")
			lddtest.Equal(t, closing.Code, 0, closing.Out())
			lddtest.Equal(t, lddtest.Object(t, closing.Stdout)["red_before_green"], tc.red)
			lddtest.Equal(t, lddtest.Exists(p.Data), true, "closing still builds the cold history")
		})
	}
}

func TestExecutionsFocusedRedNoTarget(t *testing.T) {
	p := lddtest.NewPytestProject(t)
	for _, node := range []string{"lib/util.py::test_x", "../other/tests/test_x.py::test_x", "lib/tests/test_util.py", "tool/index.js::test_x"} {
		r := p.Jhon(t, nil, "executions", "run", "c1", "--affected", "base", "--red-case", node)
		lddtest.Equal(t, r.Code, 2, r.Out())
		lddtest.Match(t, r.Stderr, "no focused target", node)
	}
	const node = "lib/tests/test_util.py::test_x"
	for _, flags := range [][]string{{"--affected", "base", "--red-case", node, "--red-case", node}, {"--red-case", node}, {"--affected", "base", "--red-case"}} {
		r := p.Jhon(t, nil, append([]string{"executions", "run", "c1"}, flags...)...)
		lddtest.Equal(t, r.Code, 2, r.Out())
	}
	lddtest.Equal(t, p.Calls(t), []string{})
	// The existing fake uv returns success but reports an expanded
	// parametrized group instead of the requested case. Only collection
	// may start, not the actual test invocation.
	r := p.Jhon(t, []string{"FAKE_UV_SAY=tests/test_util.py::test_x[a]\\ntests/test_util.py::test_x[b]\\n2 tests collected in 0.01s"}, "executions", "run", "c1", "--affected", "base", "--red-case", node)
	lddtest.Equal(t, r.Code, 2, r.Out())
	lddtest.Match(t, r.Stderr, "no focused target")
	calls := p.Calls(t)
	lddtest.Equal(t, len(calls), 1)
	lddtest.Match(t, strings.Join(calls, "\n"), "--collect-only")
	lddtest.Equal(t, lddtest.Exists(filepath.Join(p.Root, lddtest.Record)), false)
}
