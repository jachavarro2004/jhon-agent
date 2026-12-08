// T300: an inspector pages through text. A Prism reviewer reads a file at a
// commit and pages through it (`git show <commit>:<path> | sed -n
// 100,400p`, `… | cat -n | sed -n 60,140p`): inspect-guard refused every
// such line on `sed` ("it is not on the read-only list"), and the reviewer
// retried with head or tail, which the audit then read as refusal-bypass
// suspects. sed whose script only prints, deletes, quits or substitutes
// without the w or e flag writes nothing and runs nothing: it passes, as
// the filters an inspector already used (head, tail -n +N, cat -n, nl, wc,
// cut, sort, uniq, grep, rg on stdin) do. Every form that writes or runs
// stays refused, and a refusal of a pager or of a sed or awk the guard does
// not read names the safe form. Shapes from the owner's sessions with
// invented paths.

package guards

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jachavarro2004/jhon-agent/test/support"
)

// t300Repo is a repository with one commit holding a 500-line module and
// a key file, and the commit's full hash.
func inspectionPagingRepo(t *testing.T) (dir, commit string) {
	t.Helper()
	dir = filepath.Join(realTemp(t), "shop")
	mkdir(t, dir)
	support.GitRepo(t, dir)
	var b strings.Builder
	for i := 1; i <= 500; i++ {
		b.WriteString("line " + strconv.Itoa(i) + "\n")
	}
	support.Write(t, dir, map[string]string{"svc/orders/handlers.py": b.String(), "conf/id_ed25519": "k\n"})
	support.Git(t, dir, "add", "-A")
	support.Git(t, dir, "commit", "-q", "-m", "fixture")
	return dir, strings.TrimSpace(support.Git(t, dir, "rev-parse", "HEAD"))
}

// t300PreTool runs a Prism reviewer's call as Claude Code's render gives it
// (render/claude.go hooksBlock): one pre-tool process with inspect-guard and
// Jhon's readers, safety, framework, secrets and route-guard; the sandbox
// off, so the guards alone decide.
func inspectionPagingPreTool(t *testing.T, cwd, command string) support.Result {
	t.Helper()
	scratch := realTemp(t)
	support.Write(t, scratch, map[string]string{"settings.toml": "schema = 1\n\n[sandbox]\nmode = \"off\"\n"})
	args := append(append([]string{"--agent", "prism-behavior", "inspect-guard"}, readOnlyForms...),
		"safety-guard", "framework-guard", filepath.Join(scratch, "fw"), "secrets-guard", "route-guard", "jhon-builder")
	return hook(t, support.Env("JHON_SETTINGS="+filepath.Join(scratch, "settings.toml")), "pre-tool", args, map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "cwd": cwd, "tool_input": cmd(command),
		"agent_id": "a0123456789abcdef", "agent_type": "prism-behavior", "session_id": "s", "permission_mode": "bypassPermissions"})
}

// t300Pi runs the line as pi's inspect tool hands it to the guard
// (shell/lib/guards/guards.ts inspect): inspect-guard alone, with the readers.
func inspectionPagingPi(t *testing.T, cwd, command string) support.Result {
	t.Helper()
	return hook(t, nil, "inspect-guard", readOnlyForms, map[string]any{"tool_name": "Bash", "cwd": cwd, "tool_input": cmd(command)})
}

func TestAReviewerPagesThroughAFileAtACommit(t *testing.T) {
	t.Parallel()
	dir, c := inspectionPagingRepo(t)
	at := c + ":svc/orders/handlers.py"
	for _, command := range []string{
		// The shapes refused in the owner's review (L127).
		"git show " + at + " | sed -n 100,400p",
		"git show " + at + " | cat -n | sed -n 60,140p",
		"git show " + at + " | sed -n '100,400p' | cat -n | sed 's/^ *//'",
		"git show " + at + " | cat -n | sed -n '20,40p;300,320p'",
		"git grep -n -E 'def (get|post)\\(' " + c + " -- svc | sed 's#^[^:]*:svc/##'",
		// Every print address an inspector pages with.
		"git show " + at + " | sed -n 5p",
		"git show " + at + " | sed -n '/^line 4/p'",
		"git show " + at + " | sed -n -e 1,5p -e '/line 9$/p'",
		"git show " + at + " | sed -n '$p'",
		"git show " + at + " | sed -n '0,/line 3/p'",
		"git show " + at + " | sed -n '10,+5p'",
		"git show " + at + " | sed -n '1~50p'",
		"git show " + at + " | sed -n '\\#line 1#p'",
		"git show " + at + " | sed -nE '/line (7|8)$/p'",
		"git show " + at + " | sed -n '/line 1/!p' | head -3",
		"git show " + at + " | sed --quiet --expression=2p",
		"git show " + at + " | sed 10q",
		"git show " + at + " | sed '1,490d'",
		"git show " + at + " | sed -n 's/line/row/p' | head",
		"sed -n 1,20p svc/orders/handlers.py",
		// The filters an inspector already used, after a read-only producer.
		"git show " + at + " | tail -n +110",
		"git show " + at + " | cat -n | head -160",
		"git show " + at + " | nl -ba | tail -20",
		"git show " + at + " | wc -l",
		"git show " + at + " | cut -c1-40 | sort | uniq -c",
		"git show " + at + " | grep -n 'line 4' | head",
		"git show " + at + " | rg -n 'line 4'",
		"git grep -n -E \"line (1|2)\\(x\\)|line 3\" " + c + " -- svc",
		"git diff --text " + c + "~0 -- svc",
		"git show --text " + at + " | sed -n 1,3p",
	} {
		t.Run(strconv.Quote(command), func(t *testing.T) {
			t.Parallel()
			code(t, inspectionPagingPreTool(t, dir, command), 0, "pre-tool: "+command)
			code(t, inspectionPagingPi(t, dir, command), 0, "pi inspect: "+command)
		})
	}
}

// pageFix is the safe form a refusal of a pager, an unread sed or awk names.
const pageFix = "page with `sed -n '<from>,<to>p'`, head or tail"

func TestEveryWritingOrRunningFormStaysRefused(t *testing.T) {
	t.Parallel()
	dir, c := inspectionPagingRepo(t)
	at := c + ":svc/orders/handlers.py"
	for _, f := range []struct {
		command string
		// fix is a text the refusal names, "" for the guard's own fix.
		fix string
	}{
		// sed writing a file, reading one or running a command.
		{"sed -i s/a/b/ svc/orders/handlers.py", pageFix},
		{"sed -i.bak -n 1p svc/orders/handlers.py", pageFix},
		{"sed --in-place -n 1p svc/orders/handlers.py", pageFix},
		{"sed --in-pl=.b -n 1p svc/orders/handlers.py", pageFix},
		{"sed -n 1p svc/orders/handlers.py -i", pageFix},
		{"sed -ni 1p svc/orders/handlers.py", pageFix},
		{"git show " + at + " | sed -n 'w out.txt'", pageFix},
		{"git show " + at + " | sed -n '1,5w out.txt'", pageFix},
		{"git show " + at + " | sed 's/a/b/w out.txt'", pageFix},
		{"git show " + at + " | sed 's/a/b/gw out.txt'", pageFix},
		{"git show " + at + " | sed 's/[/]/x/w out.txt'", pageFix},
		// GNU sed reads `\c\` as one escape, so the delimiter after it ends
		// the regex and the tail is a w flag, opened (truncated) while sed
		// parses (L154; allowed on d5e8747).
		{"git show " + at + " | sed -n 'sd\\c\\dadw victim.md'", pageFix},
		{"sed -n 'sd\\c\\dadw victim.md' svc/orders/handlers.py", pageFix},
		{"git show " + at + " | sed -n 's#\\c\\#a#w out#'", pageFix},
		{"git show " + at + " | sed -n 'sX\\c\\XaXw outX'", pageFix},
		{"git show " + at + " | sed -n 's/\\x2f/b/'", pageFix},
		// xargs's input with a quote or a backslash is input the guard does
		// not show (L166): an output option reached sort and git through it.
		{"echo \"'-o'\" victim | xargs sort", ""},
		{"echo \"'--output=victim'\" | xargs git diff", ""},
		{"printf '%s\\n' ' -o victim' | xargs -I{} sort {}", ""},
		{"echo -e '\\0055o' victim | xargs sort", ""},
		{"git show " + at + " | sed -n 'W out.txt'", pageFix},
		{"git show " + at + " | sed 's/.*/date/e'", pageFix},
		{"git show " + at + " | sed '1e date'", pageFix},
		{"git show " + at + " | sed -n 'r conf/id_ed25519'", pageFix},
		{"git show " + at + " | sed 'R conf/id_ed25519'", pageFix},
		{"git show " + at + " | sed -f script.sed", pageFix},
		{"git show " + at + " | sed --file=script.sed", pageFix},
		{"git show " + at + " | sed -n '1{p}'", pageFix},
		{"git show " + at + " | sed -n \"$x\"", pageFix},
		{"git show " + at + " | sed -n 1p *", pageFix},
		// A redirect, tee, or a program that runs what it reads.
		{"git show " + at + " | sed -n 1,5p > out.txt", "drop the redirection"},
		{"git show " + at + " | sed -n 1,5p >> out.txt", "drop the redirection"},
		{"git show " + at + " | tee out.txt", ""},
		{"git show " + at + " | xargs rm", ""},
		{"git show " + at + " | xargs sed -n 1p", ""},
		{"git ls-files | xargs sed -i s/a/b/", ""},
		{"git show " + at + " | sh", ""},
		{"git show " + at + " | bash", ""},
		{"git show " + at + " | git apply", ""},
		{"git show " + at + " | sort -o out.txt", ""},
		// awk: programs outside T329's closed print and NR forms stay refused.
		{"git show " + at + " | awk 'NR==100 || NR==400'", pageFix},
		{"git show " + at + " | awk '{print > \"out.txt\"}'", pageFix},
		{"git show " + at + " | awk 'BEGIN{system(\"date\")}'", pageFix},
		{"git show " + at + " | awk '{\"date\" | getline d; print d}'", pageFix},
		{"git show " + at + " | gawk '{print}'", pageFix},
		{"git show " + at + " | mawk '{print}'", pageFix},
		// Pagers run commands from their keys.
		{"git show " + at + " | less", pageFix},
		{"git show " + at + " | more", pageFix},
		// git's options that write or run.
		{"git show --output=out.txt " + at, ""},
		{"git show --textconv " + at, ""},
		{"git diff --textc " + c, ""},
		{"git show --ext-diff " + c, ""},
		{"git grep -Oless line " + c, ""},
		{"git grep --open-files-in-pager=less line " + c, ""},
		{"git -c core.pager=sh show " + at, ""},
		// Credentials stay the owner's.
		{"git show " + c + ":conf/id_ed25519 | sed -n 1p", "credentials"},
		{"sed -n 1p conf/id_ed25519", "credentials"},
	} {
		t.Run(strconv.Quote(f.command), func(t *testing.T) {
			t.Parallel()
			for _, r := range []struct {
				via string
				r   support.Result
			}{{"pre-tool", inspectionPagingPreTool(t, dir, f.command)}, {"pi inspect", inspectionPagingPi(t, dir, f.command)}} {
				if r.r.Code != 2 {
					t.Errorf("%s: %s: exit %d, want a refusal: %s%s", r.via, f.command, r.r.Code, r.r.Stdout, r.r.Stderr)
					continue
				}
				if f.fix == "credentials" {
					if !strings.Contains(r.r.Stderr, "credentials") {
						t.Errorf("%s: %s: want a credentials refusal: %s", r.via, f.command, r.r.Stderr)
					}
					continue
				}
				first := strings.Split(r.r.Stderr, "\n")[0]
				matches(t, first, `^inspect-guard: \S.*\. Instead: \S`, r.via+": "+f.command+": the refusal names what and a fix")
				if f.fix != "" && !strings.Contains(first, f.fix) {
					t.Errorf("%s: %s: the refusal does not name %q: %s", r.via, f.command, f.fix, first)
				}
			}
		})
	}
}

// S11: every fix a T300 refusal names passes when it is typed, its
// placeholders filled: the safe form of a pager, awk or an unread sed, and
// the commit's hash for a revision the shell would build (`git show
// "$c:<path>"`: `--` there is a path, and `git show -- "<rev>:<path>"`
// prints nothing).
func TestEveryFixARefusalNamesPassesWhenTyped(t *testing.T) {
	t.Parallel()
	dir, c := inspectionPagingRepo(t)
	at := c + ":svc/orders/handlers.py"
	forms := regexp.MustCompile("`([^`]+)`")
	fill := strings.NewReplacer("<from>", "100", "<to>", "400", "<hash>", c, "<path>", "svc/orders/handlers.py")
	typed := map[string]bool{}
	for _, refused := range []string{
		"git show " + at + " | awk 'NR==100 || NR==400'",
		"git show " + at + " | less",
		"git show " + at + " | sed -n 'w out.txt'",
		"git show " + at + " | sed -n 'sd\\c\\dadw victim.md'",
		"x=1p; git show " + at + " | sed -n \"$x\"",
		"rev=" + c + "; git show \"$rev:svc/orders/handlers.py\"",
		"base=" + c + "; git diff \"$base\" " + c,
		"p=svc/orders/handlers.py; git diff " + c + " $p",
		// An option after the first operand (L166): the fix is the line
		// written options first.
		"git show " + at + " | sed 'w x' -e p",
		"sed 1,5p svc/orders/handlers.py -n",
		"sed -n 1p -- svc/orders/handlers.py --quiet",
		"git show " + at + " | sed 's/line/row/' -n",
	} {
		r := inspectionPagingPi(t, dir, refused)
		if r.Code != 2 {
			t.Errorf("%s: exit %d, want a refusal", refused, r.Code)
			continue
		}
		_, fix, ok := strings.Cut(strings.Split(r.Stderr, "\n")[0], ". Instead: ")
		if !ok {
			t.Errorf("%s: the refusal names no fix: %s", refused, r.Stderr)
			continue
		}
		if strings.Contains(refused, ":svc") && strings.Contains(refused, "$rev") && strings.Contains(fix, "after `--`") {
			t.Errorf("%s: a revision:path's refusal says to write it after `--`, which makes it a path: %s", refused, fix)
		}
		named := forms.FindAllStringSubmatch(fix, -1)
		if len(named) == 0 {
			t.Errorf("%s: the fix names no form to type: %s", refused, fix)
		}
		for _, m := range named {
			if strings.HasPrefix(m[1], "-") {
				continue // `--` is where a path goes, not a line
			}
			form := fill.Replace(m[1])
			if strings.HasPrefix(form, "sed ") {
				form = "git show " + at + " | " + form
			}
			typed[form] = true
		}
	}
	// The programs pageFix names by word.
	for _, f := range []string{"head", "tail", "grep line", "cut -c1-5", "sort"} {
		typed["git show "+at+" | "+f] = true
	}
	for form := range typed {
		if strings.ContainsAny(form, "<>") {
			t.Errorf("a fix leaves a placeholder this test does not fill: %s", form)
			continue
		}
		code(t, inspectionPagingPreTool(t, dir, form), 0, "pre-tool, the fix typed: "+form)
		code(t, inspectionPagingPi(t, dir, form), 0, "pi inspect, the fix typed: "+form)
	}
	if len(typed) < 10 {
		t.Errorf("only %d typed forms: %v", len(typed), typed)
	}
}
