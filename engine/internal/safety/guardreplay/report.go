package guardreplay

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/record/audit"
)

// shown is the most change lines the notice prints.
const shown = 10

var rank = map[string]int{"allow": 0, "ask": 1, "refuse": 2, "error": 2}

// secrets are credential-looking values and what each becomes: a private
// key block, a URL's user and password, an Authorization, X-Api-Key or
// PRIVATE-TOKEN header, curl's -u, mysql's -p<password>, an AWS key id, and
// the value of an option or a variable named for a password, token,
// secret, key or auth. The guards export no reader of such values (their
// credential rules name files), so these are the notice's own.
var secrets = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`), "…"},
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s@'"]+@`), "${1}…@"},
	{regexp.MustCompile(`(?i)\b((?:authorization|proxy-authorization):\s*(?:(?:basic|bearer|token|digest)\s+)?|(?:x-api-key|private-token|api-key|x-auth-token):\s*)[^\s'"]+`), "${1}…"},
	{regexp.MustCompile(`((?:^|\s)(?:-u|--user)(?:=|\s+))[^\s'"]+`), "${1}…"},
	{regexp.MustCompile(`((?:^|\s)-p)[^\s'"]+`), "${1}…"},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "…"},
	{regexp.MustCompile(`(?i)((?:^|[\s'"])--?[a-z0-9-]*(?:passw(?:or)?d|token|secret|api-?key|auth)[a-z0-9-]*(?:=|\s+)|\b[a-z0-9_]*(?:passw(?:or)?d|token|secret|api_?key)[a-z0-9_]*=|\bbearer\s+)("[^"]*"|'[^']*'|[^\s'"]+)`), "${1}…"},
}

// shown is s as the notice shows it: its secrets hidden, cut to 160
// characters, escaped.
func shownText(s string) string {
	for _, x := range secrets {
		s = x.re.ReplaceAllString(s, x.with)
	}
	return typed.Shown(cut(s))
}

func notCompared(why string) []string {
	return []string{"guards: not compared (" + typed.Shown(why) + "); the install goes on"}
}

// report is the notice of the judged calls: a count and, for each changed
// verdict, stricter first, one line; what allows a stricter one (S11).
func report(c Config, calls []audit.Call, judged []*[2]verdict, ended bool) []string {
	var stricter, looser []string
	compared := 0
	for i, v := range judged {
		if v == nil {
			continue
		}
		compared++
		o, n := v[0], v[1]
		if rank[o.kind] == rank[n.kind] {
			continue
		}
		line := fmt.Sprintf("  %s, was %s: %s (%s)", n.kind, o.kind, callText(c.Home, calls[i]), where(c.Home, calls[i]))
		if rank[n.kind] < rank[o.kind] {
			looser = append(looser, line)
			continue
		}
		stricter = append(stricter, line+": "+fix(c.Home, n))
	}
	if compared == 0 {
		within := ""
		if ended {
			within = fmt.Sprintf(" within %v", c.Budget)
		}
		return notCompared("the guards did not answer" + within)
	}
	count := fmt.Sprint(len(calls))
	if compared < len(calls) {
		count = fmt.Sprintf("compared %d of %d", compared, len(calls))
	}
	result := "no verdict changed"
	if len(stricter)+len(looser) > 0 {
		result = fmt.Sprintf("%d stricter, %d looser", len(stricter), len(looser))
	}
	before := ""
	if ended {
		before = fmt.Sprintf(" before its %v ran out", c.Budget)
	}
	out := []string{fmt.Sprintf("guards: %s of your calls of the last %d days%s, judged by the installed Jhon (%s) and this one (%s): %s",
		count, c.Days, before, short(c.Old), short(c.New), result)}
	changes := append(stricter, looser...)
	if len(changes) == 0 {
		return out
	}
	if len(changes) > shown {
		changes = append(changes[:shown], fmt.Sprintf("  and %d more", len(changes)-shown))
	}
	return append(append(out, changes...), "the install goes on: a changed verdict is a notice, not a gate")
}

// plainWord is a word a shown call may hold: no option, assignment, URL,
// path, address, quote, expansion or operator (F4).
var plainWord = regexp.MustCompile(`^[\p{L}\p{N}_.,+%^~#!?*{}\[\]][\p{L}\p{N}_.,+%^~#!?*{}\[\]-]*$`)

// callText is what the call did, never an argument's value (F4): for a
// shell command, its program's name and at most three plain words of its
// first line, then … when anything was left out; for a file tool, the
// tool and its path; else the tool.
func callText(home string, a audit.Call) string {
	var in map[string]any
	_ = json.Unmarshal([]byte(a.Input), &in)
	cmd, ok := in["command"].(string)
	if !ok {
		for _, k := range []string{"file_path", "path", "notebook_path"} {
			if p, ok := in[k].(string); ok {
				return shownText(a.Tool + " " + tildeOf(home, p))
			}
		}
		return shownText(a.Tool)
	}
	first, rest, _ := strings.Cut(strings.TrimSpace(cmd), "\n")
	words := strings.Fields(first)
	left := rest != ""
	for len(words) > 0 && strings.Contains(words[0], "=") && !strings.ContainsAny(words[0][:strings.Index(words[0], "=")], "\"'$`/ ") {
		words, left = words[1:], true
	}
	var out []string
	if len(words) > 0 {
		if p := filepath.Base(words[0]); plainWord.MatchString(p) {
			out = append(out, p)
		}
		words = words[1:]
	}
	for len(out) > 0 && len(out) < 4 && len(words) > 0 && plainWord.MatchString(words[0]) {
		out, words = append(out, words[0]), words[1:]
	}
	if left || len(words) > 0 || len(out) == 0 {
		out = append(out, "…")
	}
	return shownText(strings.Join(out, " "))
}

func cut(s string) string {
	if r := []rune(s); len(r) > 160 {
		return string(r[:159]) + "…"
	}
	return s
}

// where is the call's folder and, for a sub-agent's, its type.
func where(home string, a audit.Call) string {
	if a.Agent != "" {
		return tilde(home, a.Cwd) + ", sub-agent " + typed.Shown(a.AgentType)
	}
	return tilde(home, a.Cwd)
}

// fix is what allows a stricter verdict: the grant its ask offers, else its
// answer's first line naming a fix or a grant, else "report it".
func fix(home string, v verdict) string {
	switch {
	case v.kind == "ask" && v.scope.Always.Owner != "":
		return "allowed by " + shownText(v.scope.Always.Owner)
	case v.kind == "ask" && v.scope.Class != "" && v.scope.TimedRoot != "":
		return fmt.Sprintf("allowed by `jhon grant %s --root %s`", typed.Shown(v.scope.Class), tilde(home, v.scope.TimedRoot))
	}
	for _, l := range strings.Split(v.text, "\n") {
		if i := strings.Index(l, "fix:"); i >= 0 {
			return shownText(strings.TrimSpace(l[i:]))
		}
		if strings.Contains(l, "jhon grant") {
			return shownText(strings.TrimSpace(l))
		}
	}
	return "report it"
}

func short(release string) string {
	b := filepath.Base(release)
	return typed.Shown(b[:min(7, len(b))])
}

func tilde(home, p string) string { return typed.Shown(tildeOf(home, p)) }

// tildeOf is p with the home written ~.
func tildeOf(home, p string) string {
	if rel, err := filepath.Rel(home, p); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		return filepath.Join("~", rel)
	}
	return p
}
