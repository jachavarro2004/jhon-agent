package executions

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jachavarro2004/jhon-agent/test/ldd/lddtest"
	"github.com/jachavarro2004/jhon-agent/test/support"
)

func TestNative17SiblingSelection(t *testing.T) {
	for _, kind := range []string{"changed source", "skipped test", "other version", "missing skip metadata", "invalid skip metadata", "other stamp"} {
		t.Run(kind, func(t *testing.T) {
			cache := lddtest.Temp(t)
			env := realUv(t, cache)
			root := siblingRepo(t)
			if kind == "skipped test" {
				support.Write(t, root, map[string]string{"lib/b.py": "import pytest\n\ndef b():\n    pytest.importorskip('harmless')\n    return 2\n"})
				support.Git(t, root, "commit", "-qam", "test_b uses harmless")
			}
			venvAt(t, env, root)
			if kind == "other version" {
				installInto(t, env, root, wheelOf(t, lddtest.Temp(t), "harmless", "1.0.0"))
			}
			// Seed the format, not the source: only Jhon's subsequent run in A
			// knows A's environment and observes all its skip outcomes.
			data, _ := seedNative17(t, cache, env, root, "--testmon-env=format-seed", "tests/test_a.py")
			first, total, a := runAffected(t, env, "A", root)
			if total != 2 || strings.Contains(first, "original kept") {
				t.Fatalf("A must record both tests before B: %s", first)
			}
			if kind == "skipped test" {
				lddtest.Match(t, first, `1 passed, 1 skipped`)
			}
			switch kind {
			case "missing skip metadata":
				changeFormatFixture(t, data, "delete from metadata where dataid='jhon:skipped:"+a+"'")
			case "invalid skip metadata":
				changeFormatFixture(t, data, `update metadata set data='{}' where dataid='jhon:skipped:`+a+`'`)
			}
			if kind == "missing skip metadata" || kind == "invalid skip metadata" {
				// A zero-selection exact-env run didn't observe any historical skips;
				// it cannot certify this source for the next checkout.
				_, n, _ := runAffected(t, env, "A unchanged", root)
				lddtest.Equal(t, n, 0)
			}
			wt := filepath.Join(lddtest.Temp(t), "wt")
			support.Git(t, root, "worktree", "add", "-q", "-b", "other", wt, "feat")
			venvAt(t, env, wt)
			installInto(t, env, wt, wheelOf(t, lddtest.Temp(t), "harmless", "2.0.0"))
			if kind == "changed source" {
				support.Write(t, wt, map[string]string{"lib/b.py": "def b():\n    return 1 + 1\n"})
			}
			if kind == "other stamp" {
				support.Write(t, wt, map[string]string{"lib/uv.lock": "# no runtime effect\n"})
			}
			start := time.Now()
			out, selected, b := runAffected(t, append(env, "PYTEST_ADDOPTS=-rA"), "B", wt)
			nodes := regexp.MustCompile(`(?m)^PASSED (.+)$`).FindAllString(out, -1)
			t.Logf("candidate A=%s, runtime B=%s, selected=%d/%d, elapsed=%s, nodes=%v", a, b, selected, total, time.Since(start), nodes)
			if b == a {
				t.Fatal("different wheel sets must have distinct native environments")
			}
			lddtest.Match(t, out, `pytest-testmon==2\.4\.2`)
			lddtest.Match(t, out, `(?m)^PASSED (lib/)?tests/test_b\.py::test_b$`)
			lddtest.NoMatch(t, out, `(?m)^=+ .*\bskipped\b|new DB`)
			if kind == "changed source" || kind == "skipped test" {
				lddtest.Equal(t, selected, 1, out)
				lddtest.NoMatch(t, out, `(?m)^PASSED (lib/)?tests/test_a\.py::`)
				lddtest.Match(t, out, `narrowed from pytest-testmon environment `+regexp.QuoteMeta(a))
				if kind == "skipped test" {
					lddtest.Match(t, out, `1 test the sibling skipped runs here once`)
				}
			} else {
				lddtest.Equal(t, selected, total, out)
				if kind == "missing skip metadata" || kind == "invalid skip metadata" {
					lddtest.Match(t, out, `no compatible recorded environment was confirmed`)
				}
				lddtest.Match(t, out, `(?m)^PASSED (lib/)?tests/test_a\.py::test_a$`)
				lddtest.NoMatch(t, out, `narrowed from pytest-testmon environment`)
			}
			lddtest.NoMatch(t, out, `original kept|record .*not kept`)
			_, n, original := runAffected(t, env, "A after B", root)
			lddtest.Equal(t, original, a)
			lddtest.Equal(t, n, 0, "A still selects from its own unchanged history")
		})
	}
}
