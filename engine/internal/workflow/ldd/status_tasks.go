package ldd

import (
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/requirements"
)

var (
	checkbox = lazyregexp.New(`^` + jscompat.Space + `*-[ \t]+\[([ xX])\][ \t]?(` + jscompat.Dot + `*)$`)
)

// SliceProgress is one slice of tasks.md and its checked tasks.
type SliceProgress struct {
	Name      string `json:"name"`
	Total     int    `json:"total"`
	Completed int    `json:"completed"`
	// Delivers is the slice's `Delivers:` line, the value it integrates; "" without one.
	Delivers string `json:"delivers,omitempty"`
	// Repo is the slice's `Repo: <name>` line, the workspace member it is
	// in (T57 slice 6); "" without one.
	Repo string `json:"repo,omitempty"`
	// Outline is a slice with no checkbox task yet: its heading and
	// Delivers: line, planned when its turn comes; it is not done.
	Outline bool `json:"outline"`
	// Tasks are the slice's checkboxes in order, so a surface shows where in
	// the slice the work is without reading tasks.md itself.
	Tasks []SliceTask `json:"tasks"`
}

// SliceTask is one checkbox of a slice: its text and whether it is checked.
type SliceTask struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// listItem is a markdown list item, which ends a wrapped Delivers: paragraph.
var listItem = lazyregexp.New(`^(?:[-*+]|\d+[.)])\s`)

// deliversText is a slice's `Delivers:` line and its text.
var deliversText = lazyregexp.New(`^\s*(?:[-*]\s+)?(?:\*\*)?Delivers:(?:\*\*)?\s*(\S.*?)\s*$`)

// TaskProgress is the checkboxes of tasks.md. Slices are in tasks.md
// order; Slice is the first with an unchecked task, nil when there is none
// or no slice heading. SlicesDone counts the slices with every task checked
// (an outline slice is not done); Current is the first slice not done, an
// outline one included, and Next the slice after it; nil when there is none.
type TaskProgress struct {
	Total       int             `json:"total"`
	Completed   int             `json:"completed"`
	Pending     int             `json:"pending"`
	AllComplete bool            `json:"allComplete"`
	Unchecked   []string        `json:"unchecked"`
	Slices      []SliceProgress `json:"slices"`
	Slice       *string         `json:"slice"`
	SlicesDone  int             `json:"slicesDone"`
	Current     *string         `json:"current"`
	Next        *string         `json:"next"`
}

// Finished is whether every task is checked and every slice done: an
// outline slice is work still to task, so the change is not finished.
func (t TaskProgress) Finished() bool { return t.AllComplete && t.Current == nil }

// Outlined is the names of the slices still outlined, with no task yet, in
// tasks.md order.
func (t TaskProgress) Outlined() []string {
	var out []string
	for _, x := range t.Slices {
		if x.Outline {
			out = append(out, x.Name)
		}
	}
	return out
}

// done is whether every task of a slice is checked; an outline is not.
func (x SliceProgress) done() bool { return x.Total > 0 && x.Completed == x.Total }

// sliceState is a slice's progress in the slices line.
func sliceState(x SliceProgress) string {
	repo := ""
	if x.Repo != "" {
		repo = ", repo " + x.Repo
	}
	if x.Outline {
		return x.Name + " (outline" + repo + ")"
	}
	return fmt.Sprintf("%s (%d/%d checked%s)", x.Name, x.Completed, x.Total, repo)
}

// ProgressOf is the task progress of tasks.md (src nil: no file), fenced
// checkboxes ignored, x in either case.
func ProgressOf(lay layout.Layout, src *string) TaskProgress {
	var lines []requirements.Line
	if src != nil {
		lines = unfenced(*src)
	}
	t := noTasks()
	current := -1
	// A Delivers: paragraph wrapped over several lines is one value: its
	// lines up to a blank one, a heading, or a list item continue it.
	continuing := false
	for _, l := range lines {
		if h := lay.SliceHeading().FindStringSubmatch(l.Text); h != nil {
			t.Slices = append(t.Slices, SliceProgress{Name: h[1], Tasks: []SliceTask{}})
			current = len(t.Slices) - 1
			continuing = false
			continue
		}
		if r := lay.SliceRepo().FindStringSubmatch(l.Text); r != nil && current >= 0 && t.Slices[current].Repo == "" {
			t.Slices[current].Repo = r[1]
			continuing = false
			continue
		}
		if d := deliversText.FindStringSubmatch(l.Text); d != nil && current >= 0 && t.Slices[current].Delivers == "" {
			t.Slices[current].Delivers = d[1]
			continuing = true
			continue
		}
		if continuing {
			text := strings.TrimSpace(l.Text)
			if text != "" && !strings.HasPrefix(text, "#") && !listItem.MatchString(text) {
				t.Slices[current].Delivers += " " + text
				continue
			}
			continuing = false
		}
		m := checkbox.FindStringSubmatch(l.Text)
		if m == nil {
			continue
		}
		t.Total++
		if m[1] == " " {
			t.Unchecked = append(t.Unchecked, jscompat.Trim(m[2]))
		}
		if current >= 0 {
			t.Slices[current].Total++
			if m[1] != " " {
				t.Slices[current].Completed++
			}
			t.Slices[current].Tasks = append(t.Slices[current].Tasks, SliceTask{Text: jscompat.Trim(m[2]), Done: m[1] != " "})
		}
	}
	t.Pending = len(t.Unchecked)
	t.Completed = t.Total - t.Pending
	t.AllComplete = t.Total > 0 && t.Pending == 0
	for i := range t.Slices {
		t.Slices[i].Outline = t.Slices[i].Total == 0
		if t.Slices[i].done() {
			t.SlicesDone++
		}
	}
	for _, x := range t.Slices {
		if x.Completed < x.Total {
			t.Slice = &x.Name
			break
		}
	}
	if i := currentSlice(t); i >= 0 {
		t.Current = &t.Slices[i].Name
		if i+1 < len(t.Slices) {
			t.Next = &t.Slices[i+1].Name
		}
	}
	return t
}

// noTasks is the task progress of no tasks.md.
func noTasks() TaskProgress { return TaskProgress{Unchecked: []string{}, Slices: []SliceProgress{}} }

// currentSlice is the index of the first slice not done, -1 when every
// slice is.
func currentSlice(t TaskProgress) int {
	return slices.IndexFunc(t.Slices, func(x SliceProgress) bool { return !x.done() })
}

// slicesLine is the slices in one line: how many are done and the current
// one's progress; "" without slices.
func slicesLine(t TaskProgress) string {
	if len(t.Slices) == 0 {
		return ""
	}
	line := fmt.Sprintf("slices      %d/%d done", t.SlicesDone, len(t.Slices))
	if i := currentSlice(t); i >= 0 {
		line += ", current " + sliceState(t.Slices[i])
		if i+1 < len(t.Slices) {
			line += ", next " + sliceState(t.Slices[i+1])
		}
	}
	return line
}

// TasksState is done when tasks.md holds at least one checkbox.
func TasksState(l layout.Layout, src *string) string {
	v := sv()
	switch {
	case src == nil:
		return v.missing
	case ProgressOf(l, src).Total > 0:
		return v.done
	}
	return v.partial
}

// VerifyState is done when the report states a passing verdict; anything else is partial.
func VerifyState(src *string) string {
	v := sv()
	switch {
	case src == nil:
		return v.missing
	case ReportVerdict(*src) == v.pass:
		return v.done
	}
	return v.partial
}
