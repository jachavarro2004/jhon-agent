package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// `jhon accept data-access <slice commit> --reason "<why>" [--change <name>]
// [--root <path>]`: the owner's acceptance (T350 R6) that a slice commit of
// the change, which the merge check holds because no real-database test
// reached its data-access files, merges as it is. Only a commit the merge
// check holds on that line is taken; the record is the owner's, in the
// state folders (grant.Accept), and the guard refuses the command to every
// agent, as it refuses `jhon grant`. `jhon accept finding <name>` decides
// one finding a failed Prism confirmation leaves disputed, `jhon accept
// round` allows one more confirmation after it (T350 R5): only what the
// record disputes now is taken. Exit 0, 1 for a subject it does not take,
// 2 on a usage error; nothing is written but on 0.
func init() { register("accept", runAccept) }

// acceptUsages are each kind's usage.
var acceptUsages = map[string]string{
	grant.AcceptDataAccess: "usage: jhon accept data-access <slice commit> --reason \"<why>\" [--change <name>] [--root <path>]",
	grant.AcceptFinding:    "usage: jhon accept finding <name> --reason \"<why>\" [--change <name>] [--root <path>]",
	grant.AcceptRound:      "usage: jhon accept round --reason \"<why>\" [--change <name>] [--root <path>]",
}

var acceptUsage = acceptUsages[grant.AcceptDataAccess] + "\n" + strings.Replace(acceptUsages[grant.AcceptFinding], "usage:", "      ", 1) + "\n" + strings.Replace(acceptUsages[grant.AcceptRound], "usage:", "      ", 1)

func runAccept(argv []string) (int, error) {
	var pos []string
	opt := map[string]string{}
	for i := 0; i < len(argv); i++ {
		o, ok := grant.OptionOf(grant.AcceptOptions, argv[i])
		switch {
		case argv[i] == "--help" || argv[i] == "-h":
			fmt.Fprintln(wordsOut, acceptUsage)
			return 0, nil
		case ok && i+1 < len(argv):
			i++
			opt[o.Name] = argv[i]
		case !ok && !strings.HasPrefix(argv[i], "-"):
			pos = append(pos, argv[i])
		default:
			fmt.Fprintln(wordsErr, acceptUsage)
			return 2, nil
		}
	}
	want := 2
	if len(pos) > 0 && pos[0] == grant.AcceptRound {
		want = 1
	}
	if len(pos) != want || !slices.Contains(grant.AcceptKinds, pos[0]) {
		fmt.Fprintln(wordsErr, acceptUsage)
		return 2, nil
	}
	reason := strings.Join(strings.Fields(opt["--reason"]), " ")
	if reason == "" {
		fmt.Fprintln(wordsErr, "jhon accept: --reason \"<why>\" is required: the merge check quotes it\n"+acceptUsages[pos[0]])
		return 2, nil
	}
	root := discover.FindRoot(cwd())
	if r, ok := opt["--root"]; ok {
		root = project.Resolve(cwd(), r)
	}
	change := opt["--change"]
	if change == "" {
		if active, _ := ldd.BranchChanges(root); len(active) == 1 {
			change = active[0]
		}
	}
	if active, _ := ldd.BranchChanges(root); !slices.Contains(active, change) {
		fmt.Fprint(wordsErr, shownf("jhon accept: %s is not an active change of this branch: name it with --change <name>\n", change))
		return 2, nil
	}
	if pos[0] != grant.AcceptDataAccess {
		return acceptDisputed(root, change, pos, reason)
	}
	commit, ok := gitCommit(root, pos[1])
	_, _, held, _ := ldd.SliceChecks(root, change)
	if !ok || !slices.Contains(held, commit) {
		names := []string{}
		for _, c := range held {
			names = append(names, short(c))
		}
		if len(names) == 0 {
			names = []string{"none"}
		}
		fmt.Fprint(wordsErr, shownf("jhon accept: %s is not a slice commit of %s that the merge check holds for its data-access files (it holds: %s); nothing written\n", short(pos[1]), change, strings.Join(names, ", ")))
		return 1, nil
	}
	if err := grant.Accept(grant.Acceptance{Kind: pos[0], Root: root, Change: change, Subject: commit, Reason: reason, AcceptedAt: isodate.Format(time.Now())}); err != nil {
		return 2, err
	}
	fmt.Fprint(wordsOut, shownf("accepted: the slice commit %s of %s merges without a real-database test reaching its data-access files: %s\n", short(commit), change, reason))
	return 0, nil
}

// acceptDisputed records the owner's decision on change's failed Prism
// confirmation: one disputed finding (finding <name>) or one more
// confirmation (round), only while the record disputes it.
func acceptDisputed(root, change string, pos []string, reason string) (int, error) {
	open, round := ldd.Disputes(root, change)
	subject, said := round, "one more confirmation of "+change+" after its failed one (round "+round+")"
	var keys []string
	for _, x := range open {
		keys = append(keys, x.Name)
		if pos[0] == grant.AcceptFinding && x.Name == pos[1] {
			subject, said = x.Name, "the disputed finding "+x.Name+" of "+change+" ("+x.Severity+" "+x.Location+") is decided by the owner"
		}
	}
	if len(keys) == 0 || pos[0] == grant.AcceptFinding && subject != pos[1] {
		taken := strings.Join(keys, ", ")
		if taken == "" {
			taken = "none: no failed confirmation of " + change + " leaves a finding disputed"
		}
		fmt.Fprint(wordsErr, shownf("jhon accept: %s takes only what a failed confirmation of %s leaves disputed (it would take: %s); nothing written\n", strings.Join(pos, " "), change, taken))
		return 1, nil
	}
	if err := grant.Accept(grant.Acceptance{Kind: pos[0], Root: root, Change: change, Subject: subject, Reason: reason, AcceptedAt: isodate.Format(time.Now())}); err != nil {
		return 2, err
	}
	fmt.Fprint(wordsOut, shownf("accepted: %s: %s\n", said, reason))
	return 0, nil
}

// gitCommit is the commit ref names in root's repository, in full.
func gitCommit(root, ref string) (string, bool) {
	out, err := project.ReadGitCmd(vcs.GitTopLevel(root), "rev-parse", "--verify", "--quiet", ref+"^{commit}").Output()
	return strings.TrimSpace(string(out)), err == nil
}
