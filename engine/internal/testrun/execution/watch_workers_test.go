package execution

import (
	"strings"
	"testing"
)

// How far a cut run with pytest-xdist workers got, from its output as real
// pytest 9.2 with pytest-xdist 3.8 printed it: under workers pytest says
// `4 workers [45 items]`, never `collected 45 items`, its dots carry no
// `[ NN%]` until a line of them fills, and the summary it prints when cut
// counts the tests that finished. A cut run's message must say how far it
// got, as a serial run's does, and Workers says how many ran it and how
// many tests finished (-1: not said).
func TestWatchSaysHowFarACutRunWithWorkersGot(t *testing.T) {
	for _, c := range []struct {
		name, out, want string
	}{
		{"a narrowed run cut at its deadline",
			"============================= test session starts ==============================\n" +
				"platform linux -- Python 3.12.13, pytest-9.2.0, pluggy-1.7.0\n" +
				"testmon: changed files: 5, unchanged files: 11, environment: 71cc62c65d28\n" +
				"plugins: testmon-2.4.1, xdist-3.8.0\n" +
				"created: 4/4 workers\n" +
				"4 workers [45 items]\n" +
				"\n" +
				".........................\n" +
				"!!!!!!!!!!!!!!!!!!!!!!!!!!!!!! KeyboardInterrupt !!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!\n" +
				"(to show a full traceback on KeyboardInterrupt use --full-trace)\n" +
				"============================== 25 passed in 3.35s ==============================\n",
			"25 of its 45 selected tests"},
		{"a first run cut by a stop",
			"testmon: selection deactivated, environment: 71cc62c65d28\n" +
				"created: 4/4 workers\n" +
				"4 workers [60 items]\n" +
				"\n" +
				"....................\n" +
				"!!!!!!!!!!!!!!!!!!!!!!!!!!!!!! KeyboardInterrupt !!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!\n" +
				"============================== 20 passed in 3.57s ==============================\n",
			"20 of its 60 selected tests"},
		// A serial run cut inside its first module, before pytest printed a
		// percent: its summary counts what finished too.
		{"a serial run cut in its first module",
			"collected 40 items\n\ntests/test_a.py .....\n!!!!!!!!!!!!!!!!!!!!!!!!!!!!!! KeyboardInterrupt !!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!\n" +
				"============================== 5 passed in 1.02s ==============================\n",
			"pytest got through 5 of its 40 selected tests (12%)"},
	} {
		w := NewWatch()
		for _, chunk := range strings.SplitAfter(c.out, "\n") {
			w.Write([]byte(chunk))
		}
		got := w.Progress()
		if !strings.Contains(got, c.want) || strings.Contains(got, "finished none") {
			t.Errorf("%s: Progress() = %q, want it to say %q", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		out               string
		workers, finished int
	}{
		{"created: 4/4 workers\n4 workers [45 items]\n.....\n=== 3 passed, 1 failed, 1 error in 2.00s ===\n", 4, 5},
		{"1 worker [3 items]\n...\n", 1, -1},
		{"collected 40 items\n=== 40 passed in 2.00s ===\n", 0, 40},
	} {
		w := NewWatch()
		w.Write([]byte(c.out))
		if n, f := w.Workers(); n != c.workers || f != c.finished {
			t.Errorf("%q: Workers() = %d, %d, want %d, %d", c.out, n, f, c.workers, c.finished)
		}
	}
}
