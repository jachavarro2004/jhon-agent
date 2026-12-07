package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
)

// Progress lines (T299): while a project's command runs, `jhon executions
// run` and `jhon executions prime` write `... <project>: running <elapsed>;
// <where it is>` to stderr, the stream a job's log shows with stdout and the
// one that never enters --json's document: the first after progressFirst,
// then one every progressEvery, never more than one per interval per
// project (execution.Progress says where it is).
const (
	progressFirst = 30 * time.Second
	progressEvery = 60 * time.Second
)

// progressIntervals are progressFirst and progressEvery, or, for the tests
// that drive the built binary, JHON_EXECUTIONS_PROGRESS's `<first>,<every>`
// in seconds.
func progressIntervals() (first, every time.Duration) {
	first, every = progressFirst, progressEvery
	a, b, ok := strings.Cut(os.Getenv("JHON_EXECUTIONS_PROGRESS"), ",")
	f, err1 := strconv.ParseFloat(a, 64)
	e, err2 := strconv.ParseFloat(b, 64)
	if ok && err1 == nil && err2 == nil && f > 0 && e > 0 {
		first, every = time.Duration(f*float64(time.Second)), time.Duration(e*float64(time.Second))
	}
	return first, every
}

// startProgress writes, through write, p's progress line at the intervals
// until the returned stop, which returns once no line is being written.
func startProgress(p *execution.Progress, write func(line string)) (stop func()) {
	first, every := progressIntervals()
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTimer(first)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case now := <-t.C:
				select {
				case <-done:
					return
				default:
				}
				write(p.Line(now))
				t.Reset(every)
			}
		}
	}()
	return func() {
		close(done)
		wg.Wait()
	}
}

// progressWriter is how a progress line of label's goes out: to stderr, on
// a line of its own when the command's output it may follow on a terminal
// or in a job's log ends inside one (streamed: not held for the end).
func progressWriter(mu *sync.Mutex, label string, p *execution.Progress, streamed bool) func(string) {
	return func(line string) {
		mu.Lock()
		defer mu.Unlock()
		lead := ""
		if streamed && p.MidLine() {
			lead = "\n"
		}
		fmt.Fprintf(wordsErr, "%s... %s: %s\n", lead, label, line)
	}
}
