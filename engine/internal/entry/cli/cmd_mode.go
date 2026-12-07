package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/typed"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// `jhon mode`: the owner's permission mode for one project (S31).
//
//	jhon mode [--root <path>] [--json]
//	jhon mode normal|yolo|super-yolo [--root <path>] [--json]
//
// yolo lets the guards pass every class they ask about but destroy without
// asking, super-yolo destroy too, and normal is the guards as they are; a
// refusal stays a refusal in every mode. A mode covers the project and its
// worktrees (the root resolves as a grant's does) and lasts until the owner
// sets another. Setting one is the owner's act, which the safety guard
// refuses from an agent; reading it is anyone's. Exit 0, 2 on a usage error
// (nothing written).
func init() { register("mode", runMode) }

var modeUsage = `usage: jhon mode [normal|yolo|super-yolo] [--root <path>] [--json]

  normal      the guards ask as they do
  yolo        nothing asks but destroy (a deletion that loses work) and a
              command the guard cannot read, which may hide one
  super-yolo  nothing asks, destroy included
  in every mode, writing Claude Code settings or a git config that changes
  what git runs still asks
  (either could switch the guards off), and a refusal stays one
  with no mode, prints the project's; a mode lasts until you set another
  --root      the project (default: the git toplevel of the cwd); a folder
              that is not a git repository takes no mode, and is normal
  --json      {"mode", "root", "since"}, and "from" when the mode is taken
              from the primary
  a workspace member the primary lists, joined, with no mode of its own
  takes the primary's: printed with "from <primary>"
`

func modeUsageError(msg string) (int, error) {
	// msg is one line that may echo an argument or name a folder: in words
	// (T317), the usage after it Jhon's own.
	fmt.Fprintf(wordsErr, "jhon mode: %s\n\n%s", typed.Shown(msg), modeUsage)
	return 2, nil
}

// modeOpts are what `jhon mode`'s options set.
type modeOpts struct {
	root       *string
	json, help bool
}

// modeSet is what each option of grant.ModeOptions does, by its name,
// given its value: the parser reaches an option only through the table and
// this map (T274a), as parseGrant does through grantSet.
var modeSet = map[string]func(o *modeOpts, v string){
	"--help": func(o *modeOpts, _ string) { o.help = true },
	"-h":     func(o *modeOpts, _ string) { o.help = true },
	"--json": func(o *modeOpts, _ string) { o.json = true },
	"--root": func(o *modeOpts, v string) { o.root = &v },
}

func runMode(argv []string) (int, error) {
	var mode *string
	var opts modeOpts
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if strings.HasPrefix(a, "-") {
			// An option is one of grant.ModeOptions, which the guard reads too (T274a).
			opt, isOpt := grant.OptionOf(grant.ModeOptions, a)
			set := modeSet[opt.Name]
			if !isOpt || set == nil {
				return modeUsageError("unknown option: " + a)
			}
			v := ""
			if opt.Value {
				i++
				if i >= len(argv) || strings.HasPrefix(argv[i], "-") {
					return modeUsageError(a + " requires a value")
				}
				v = argv[i]
			}
			if set(&opts, v); opts.help {
				fmt.Fprint(wordsOut, modeUsage)
				return 0, nil
			}
			continue
		}
		switch {
		case mode != nil:
			return modeUsageError("one mode at a time")
		case !slices.Contains(grant.Modes, a):
			return modeUsageError(fmt.Sprintf("unknown mode '%s'", a))
		default:
			mode = &argv[i]
		}
	}
	path := cwd()
	if opts.root != nil {
		path = *opts.root
	}
	top := grant.Root(project.Root(project.Resolve(cwd(), path)))
	if top == "" {
		return modeUsageError(path + " is not inside a project: " + noProject + "; a mode is a project's, and calls there are judged as in normal mode")
	}
	rec := grant.ModeOf(top)
	// A member with no mode of its own takes its primary's (T281).
	from := ""
	if mode != nil {
		var err error
		if rec, err = grant.SetMode(top, *mode); err != nil {
			return 1, err
		}
	} else if taken, primary := workspace.ModeOf(top, top); primary != "" {
		from = primary
		if opts.json {
			rec = taken
		} else {
			fmt.Fprint(wordsOut, shownf("%s for %s, from %s since %s: a member of its workspace with no mode of its own takes the primary's (`jhon mode <mode>` here gives it one of its own)\n", taken.Mode, top, primary, taken.Since))
			return 0, nil
		}
	}
	if opts.json {
		// since is null for a project whose owner never set a mode.
		out := struct {
			Mode  string  `json:"mode"`
			Root  string  `json:"root"`
			Since *string `json:"since"`
			From  *string `json:"from,omitempty"`
		}{rec.Mode, top, nil, nil}
		if rec.Since != "" {
			out.Since = &rec.Since
		}
		if from != "" {
			out.From = &from
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetEscapeHTML(false)
		return 0, enc.Encode(out)
	}
	if rec.Since == "" {
		fmt.Fprint(wordsOut, shownf("%s for %s\n", rec.Mode, rec.Root))
	} else {
		fmt.Fprint(wordsOut, shownf("%s for %s since %s\n", rec.Mode, rec.Root, rec.Since))
	}
	return 0, nil
}
