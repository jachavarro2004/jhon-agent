package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/record/telemetry"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// `jhon grant`: the owner's authorization of one or more ASK
// classes for one project root, for a while.
//
//	jhon grant <class>… [--for <n>{s|m|h|d}] [--root <path>]
//	jhon grant --list [--json]
//	jhon grant --revoke <class>… [--root <path>]
//	jhon grant outside-write --session <id> [--root <folder>]
//	jhon grant --revoke outside-write --session <id>
//	jhon grant [--revoke] <class>… --always [--root <path>]
//	jhon grant [--revoke] outside-write --always --folder <path>… [--root <path>]
//
// With --always, the grant is the owner's "always" (T274a, L222): the
// class in this project (its worktrees, and the workspace a member joined)
// until revoked, and for outside-write the writes below each folder named;
// never destroy, publish or deploy (grant.GrantAlways).
// With --session, the grant is of a folder that is no project (no git
// repository) for one session: writes under it pass until that session
// ends (grant.GrantSession, T57a).
// Several classes in one call share one expiry; an unknown or repeated class
// writes nothing. The root defaults to the git toplevel of the cwd, and a
// linked worktree resolves to its main checkout. Exit 0 on success, 2 on a
// usage error (nothing written).
func init() { register("grant", runGrant) }

var grantUsage = `usage: jhon grant <class>… [--for <n>{s|m|h|d}] [--root <path>]
       jhon grant --list [--json]
       jhon grant --revoke <class>… [--root <path>]
       jhon grant [--revoke] outside-write --session <id> [--root <folder>]
       jhon grant [--revoke] <class>… --always [--root <path>]
       jhon grant [--revoke] outside-write --always --folder <path>… [--root <path>]

  classes: ` + strings.Join(grant.Classes, ", ") + `
  --for      how long the grant lives (default 30m)
  --root     the project the grant covers (default: the git toplevel of the cwd)
  --session  writes in a folder that is no git repository (the cwd, or
             --root), and below it, pass for that session only; never HOME
             or /, and only outside-write. It ends with the session (pi
             revokes it), at the latest after 12h. --revoke with --session
             revokes every folder of that session.
  --always   until you revoke it, for this project, its worktrees and the
             members of its workspace (a member's names its primary); never
             destroy, publish or deploy, which are asked each time or
             granted for a while. outside-write always is per folder.
  --folder   the folder outside the project whose writes, and below it,
             outside-write --always covers (repeatable); never /, the
             home or above, another user's home, a system folder, jhon's
             state, or a credentials or configuration folder.
`

var grantUnit = map[string]float64{"s": 1000, "m": 60_000, "h": 3_600_000, "d": 86_400_000}

var grantFor = lazyregexp.New(`^(\d+)([smhd])$`)

// maxDate is the latest instant a JavaScript Date holds, in milliseconds.
const maxDate = 8.64e15

type grantArgs struct {
	mode    string // grant, list, or revoke
	classes []string
	ms      float64
	root    *string
	session *string
	forSet  bool
	json    bool
	always  bool
	folders []string
}

// grantSet is what each option of grant.GrantOptions does to the
// arguments, by its name, given its value ("" for one that takes none),
// or the usage error it gives. The parser reaches an option only through
// the table and this map (T274a): TestGrantParsesByItsOptionTable holds
// the map to the table, and test/architecture holds the parser to no
// literal option of its own.
var grantSet = map[string]func(a *grantArgs, v string) string{
	"--list":    func(a *grantArgs, _ string) string { a.mode = "list"; return "" },
	"--revoke":  func(a *grantArgs, _ string) string { a.mode = "revoke"; return "" },
	"--json":    func(a *grantArgs, _ string) string { a.json = true; return "" },
	"--always":  func(a *grantArgs, _ string) string { a.always = true; return "" },
	"--root":    func(a *grantArgs, v string) string { a.root = &v; return "" },
	"--session": func(a *grantArgs, v string) string { a.session = &v; return "" },
	"--folder":  func(a *grantArgs, v string) string { a.folders = append(a.folders, v); return "" },
	"--for": func(a *grantArgs, v string) string {
		a.forSet = true
		m := grantFor.FindStringSubmatch(v)
		if m == nil {
			return fmt.Sprintf("--for must be a positive number with s, m, h, or d, not '%s'", v)
		}
		n, _ := strconv.ParseFloat(m[1], 64)
		if n <= 0 {
			return fmt.Sprintf("--for must be a positive number with s, m, h, or d, not '%s'", v)
		}
		a.ms = n * grantUnit[m[2]]
		return ""
	},
}

// parseGrant reads the arguments, or the usage error that stops the call.
// An option is one of grant.GrantOptions, which the guard reads too
// (T274a), done by grantSet: any other word that starts with - is unknown.
func parseGrant(argv []string) (grantArgs, string) {
	out := grantArgs{mode: "grant", ms: 30 * grantUnit["m"]}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if strings.HasPrefix(a, "-") {
			opt, isOpt := grant.OptionOf(grant.GrantOptions, a)
			set := grantSet[opt.Name]
			if !isOpt || set == nil {
				return out, "unknown option: " + a
			}
			v := ""
			if opt.Value {
				i++
				if i >= len(argv) || strings.HasPrefix(argv[i], "-") {
					return out, a + " requires a value"
				}
				v = argv[i]
			}
			if bad := set(&out, v); bad != "" {
				return out, bad
			}
			continue
		}
		switch {
		case slices.Contains(out.classes, a):
			return out, fmt.Sprintf("class '%s' given twice", a)
		default:
			out.classes = append(out.classes, a)
		}
	}
	if out.mode == "list" {
		if len(out.classes) > 0 {
			return out, "--list takes no class"
		}
		if out.always || len(out.folders) > 0 {
			return out, "--list lists every always grant; it takes no --always or --folder"
		}
		return out, ""
	}
	if out.json {
		return out, "--json goes with --list"
	}
	if len(out.classes) == 0 {
		if out.mode == "revoke" {
			return out, "--revoke needs a class"
		}
		return out, "a class is required"
	}
	if out.session != nil {
		switch {
		case len(out.classes) != 1 || out.classes[0] != grant.SessionClass:
			return out, "--session grants outside-write alone"
		case out.forSet:
			return out, "--session lasts the session; it takes no --for"
		case grant.SessionIDError(*out.session) != nil:
			return out, grant.SessionIDError(*out.session).Error()
		case out.mode == "revoke" && out.root != nil:
			return out, "--revoke --session revokes every folder of the session; it takes no --root"
		}
	}
	for _, c := range out.classes {
		if !slices.Contains(grant.Classes, c) && (out.mode != "revoke" || !slices.Contains(grant.Retired, c)) {
			return out, fmt.Sprintf("unknown class '%s'", c)
		}
	}
	return out, alwaysUsage(out)
}

// alwaysUsage is the usage error of --always and --folder: --folder goes
// with outside-write --always alone, which needs one; --always takes no
// --for or --session; and destroy, publish and deploy are never always
// (grant.AlwaysError, which says what is offered instead).
func alwaysUsage(a grantArgs) string {
	switch {
	case len(a.folders) > 0 && !a.always:
		return "--folder goes with --always"
	case !a.always:
		return ""
	case a.forSet:
		return "--always lasts until revoked; it takes no --for"
	case a.session != nil:
		return "--always and --session are two scopes; give one"
	case len(a.folders) > 0 && (len(a.classes) != 1 || a.classes[0] != "outside-write"):
		return "--folder goes with outside-write alone"
	case slices.Contains(a.classes, "outside-write") && len(a.folders) == 0:
		return "outside-write always is per folder: name it with --folder <path>"
	}
	if a.mode == "grant" {
		for _, c := range a.classes {
			if err := grant.AlwaysError(c); err != nil {
				return err.Error()
			}
		}
	}
	return ""
}

func grantUsageError(msg string) (int, error) {
	// msg is one line that may echo an argument or name a folder: in words
	// (T317), the usage after it Jhon's own.
	fmt.Fprintf(wordsErr, "jhon grant: %s\n\n%s", typed.Shown(msg), grantUsage)
	return 2, nil
}

func runGrant(argv []string) (int, error) {
	a, bad := parseGrant(argv)
	if bad != "" {
		return grantUsageError(bad)
	}
	if a.mode == "list" && a.json {
		// For the shell's /jhon:grants: every grant, the classes there are, and
		// the project the cwd is in ("" outside one), whose grants it shows first.
		b, err := json.Marshal(map[string]any{
			"root":    grant.Root(project.Root(project.Resolve(cwd(), cwd()))),
			"classes": grant.Classes,
			"grants":  grant.Records(),
			"always":  grant.AlwaysRecords(),
		})
		if err != nil {
			return 1, err
		}
		fmt.Println(string(b))
		return 0, nil
	}
	if a.mode == "list" {
		lines := grant.List()
		for _, l := range lines {
			fmt.Fprintln(wordsOut, typed.Shown(l))
		}
		if len(lines) == 0 {
			fmt.Fprintln(wordsOut, "no grants")
		}
		return 0, nil
	}
	path := cwd()
	if a.root != nil {
		path = *a.root
	}
	if a.session != nil {
		return runSessionGrant(a, project.Resolve(cwd(), path))
	}
	if a.always {
		return runAlwaysGrant(a, path)
	}
	// The project a grant covers: its main checkout, so the grant covers
	// every linked worktree too.
	root := grant.Root(project.Root(project.Resolve(cwd(), path)))
	if root == "" {
		return grantUsageError(path + " is not inside a project: " + noProject)
	}
	if a.mode == "revoke" {
		for _, cls := range a.classes {
			if err := grant.Revoke(root, cls); err != nil {
				return 1, err
			}
			fmt.Fprint(wordsOut, shownf("revoked %s for %s\n", cls, root))
		}
		return 0, nil
	}
	// One expiry for every class of the call; one line per class, which
	// `jhon audit` reads from the transcript as the owner's authorization.
	now := time.Now().UnixMilli()
	if float64(now)+a.ms > maxDate {
		return 1, errors.New("RangeError: Invalid time value")
	}
	grantedAt, expiresAt := isodate.Format(time.UnixMilli(now)), isodate.Format(time.UnixMilli(now+int64(a.ms)))
	telemetry.Note("jhon.grant.classes", a.classes)
	telemetry.Note("jhon.grant.expires_at", expiresAt)
	for _, cls := range a.classes {
		if err := grant.Write(grant.Record{Class: cls, Root: root, GrantedAt: grantedAt, ExpiresAt: expiresAt}); err != nil {
			return 1, err
		}
		fmt.Fprint(wordsOut, shownf("granted %s for %s until %s\n", cls, root, expiresAt))
	}
	return 0, nil
}

// noProject says which places are no project.
const noProject = "a folder that is not a git repository is none, and HOME and / never are"

// runSessionGrant grants, or revokes, a.session's outside-write in the folder dir.
func runSessionGrant(a grantArgs, dir string) (int, error) {
	if a.mode == "revoke" {
		folders, err := grant.RevokeSession(*a.session)
		if err != nil {
			return 1, err
		}
		for _, f := range folders {
			fmt.Fprint(wordsOut, shownf("revoked %s for %s (session %s)\n", grant.SessionClass, f, *a.session))
		}
		if len(folders) == 0 {
			fmt.Fprint(wordsOut, shownf("no session grant for session %s\n", *a.session))
		}
		return 0, nil
	}
	rec, err := grant.GrantSession(dir, *a.session)
	if err != nil {
		return grantUsageError(err.Error())
	}
	telemetry.Note("jhon.grant.classes", []string{rec.Class})
	fmt.Fprint(wordsOut, shownf("granted %s for %s for session %s (at the latest until %s)\n", rec.Class, rec.Root, rec.Session, rec.ExpiresAt))
	return 0, nil
}

// runAlwaysGrant grants, or revokes, a's classes always for the project
// path is in (workspace.Project: a member's is its primary), each folder
// for outside-write. Every folder is checked before anything is written.
func runAlwaysGrant(a grantArgs, path string) (int, error) {
	proj := workspace.Project(project.Resolve(cwd(), path))
	if proj == "" {
		return grantUsageError(path + " is not inside a project: " + noProject + "; there, the owner answers once or for this session")
	}
	folders := []string{""}
	if len(a.folders) > 0 {
		folders = nil
		for _, f := range a.folders {
			dir := project.Resolve(cwd(), f)
			if a.mode != "revoke" {
				real, err := grant.AlwaysFolderFor(proj, dir)
				if err != nil {
					return grantUsageError(err.Error())
				}
				dir = real
			}
			folders = append(folders, dir)
		}
	}
	scope := func(f string) string {
		if f == "" {
			return ""
		}
		return ": writes in " + project.Realish(f)
	}
	for _, cls := range a.classes {
		for _, f := range folders {
			if a.mode == "revoke" {
				if err := grant.RevokeAlways(proj, cls, f); err != nil {
					return 1, err
				}
				fmt.Fprint(wordsOut, shownf("revoked %s always for %s%s\n", cls, proj, scope(f)))
				continue
			}
			rec, err := grant.GrantAlways(proj, cls, f)
			if err != nil {
				return 1, err
			}
			telemetry.Note("jhon.grant.classes", []string{cls})
			fmt.Fprint(wordsOut, shownf("granted %s always for %s%s (until revoked)\n", rec.Class, rec.Root, scope(rec.Folder)))
		}
	}
	return 0, nil
}
