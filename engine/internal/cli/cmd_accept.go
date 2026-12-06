package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/isodate"
	"github.com/jachavarro2004/jhon-agent/engine/internal/ldd"
	"github.com/jachavarro2004/jhon-agent/engine/internal/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/vcs"
)

// `jhon accept data-access <slice commit> --reason "<why>" [--change <name>]
// [--root <path>]`: the owner's acceptance (T350 R6) that a slice commit of
// the change, which the merge check holds because no real-database test
// reached its data-access files, merges as it is. Only a commit the merge
// check holds on that line is taken; the record is the owner's, in the
// state folders (grant.Accept), and the guard refuses the command to every
// agent, as it refuses `jhon grant`. Exit 0, 1 for a commit it does not
// take, 2 on a usage error; nothing is written but on 0.
func init() { register("accept", runAccept) }

const acceptUsage = "usage: jhon accept data-access <slice commit> --reason \"<why>\" [--change <name>] [--root <path>]"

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
	if len(pos) != 2 || !slices.Contains(grant.AcceptKinds, pos[0]) {
		fmt.Fprintln(wordsErr, acceptUsage)
		return 2, nil
	}
	reason := strings.Join(strings.Fields(opt["--reason"]), " ")
	if reason == "" {
		fmt.Fprintln(wordsErr, "jhon accept: --reason \"<why>\" is required: the merge check quotes it\n"+acceptUsage)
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

// gitCommit is the commit ref names in root's repository, in full.
func gitCommit(root, ref string) (string, bool) {
	out, err := project.ReadGitCmd(vcs.GitTopLevel(root), "rev-parse", "--verify", "--quiet", ref+"^{commit}").Output()
	return strings.TrimSpace(string(out)), err == nil
}
