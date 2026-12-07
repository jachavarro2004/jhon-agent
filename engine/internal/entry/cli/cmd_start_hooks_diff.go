package cli

import (
	"fmt"
	"sort"
	"strings"
)

// textLines are b's lines, without a last empty one.
func textLines(b []byte) []string {
	lines := strings.Split(string(b), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// hookChanges is what the question shows for one root: each counted file
// new, changed or removed since before, with its lines added and removed.
func hookChanges(before, now []hookFile) string {
	old := map[string]hookFile{}
	for _, f := range before {
		old[f.Path] = f
	}
	var b strings.Builder
	paths := map[string]bool{}
	for _, f := range now {
		paths[f.Path] = true
	}
	for _, f := range before {
		paths[f.Path] = true
	}
	sorted := make([]string, 0, len(paths))
	for p := range paths {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	cur := map[string]hookFile{}
	for _, f := range now {
		cur[f.Path] = f
	}
	for _, p := range sorted {
		o, had := old[p]
		n, has := cur[p]
		switch {
		case had && has && o.Sum == n.Sum:
			continue
		case !had:
			fmt.Fprintf(&b, "    new %s\n", p)
			b.WriteString(diffLines(nil, n.Shown))
		case !has:
			fmt.Fprintf(&b, "    removed %s\n", p)
		default:
			fmt.Fprintf(&b, "    changed %s\n", p)
			if d := diffLines(o.Shown, n.Shown); d != "" {
				b.WriteString(d)
			} else {
				b.WriteString("      (a value jhon does not show changed)\n")
			}
		}
	}
	return b.String()
}

// diffLines is the lines of a removed (-) and of b added (+), as a longest
// common subsequence leaves them, at most shownMax shown.
func diffLines(a, b []string) string {
	var out []string
	if len(a)*len(b) > 4_000_000 {
		for _, l := range a {
			out = append(out, "- "+l)
		}
		for _, l := range b {
			out = append(out, "+ "+l)
		}
	} else {
		lcs := make([][]int, len(a)+1)
		for i := range lcs {
			lcs[i] = make([]int, len(b)+1)
		}
		for i := len(a) - 1; i >= 0; i-- {
			for j := len(b) - 1; j >= 0; j-- {
				if a[i] == b[j] {
					lcs[i][j] = lcs[i+1][j+1] + 1
				} else {
					lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(a) || j < len(b) {
			switch {
			case i < len(a) && j < len(b) && a[i] == b[j]:
				i, j = i+1, j+1
			case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
				out = append(out, "- "+a[i])
				i++
			default:
				out = append(out, "+ "+b[j])
				j++
			}
		}
	}
	var s strings.Builder
	for k, l := range out {
		if k == shownMax {
			fmt.Fprintf(&s, "      … %d more lines\n", len(out)-shownMax)
			break
		}
		s.WriteString("      " + l + "\n")
	}
	return s.String()
}
