package cli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd/layout"
)

// `jhon review close <id>... --fixed | --accepted --reason "<why>" [--in
// full|confirmation] [--change <name>]`: a warning or a suggestion of the
// change's Prism record closed once (T350 R3), as fixed (the code under it
// changed since) or accepted with its reason, written into the record's
// `## Closed` section by its stable key (ldd.Close). Exit 0; 1 when it
// refuses (a severe finding, an unknown or ambiguous id, a fix not made, a
// record with no reviewed commit), writing nothing; 2 on a usage error.
func runReviewClose(argv []string) (int, error) {
	var ids []string
	opt := map[string]string{}
	for i := 0; i < len(argv); i++ {
		switch v := argv[i]; {
		case (v == "--fixed" || v == "--accepted") && opt["how"] == "":
			opt["how"] = strings.TrimPrefix(v, "--")
		case (v == "--reason" || v == "--in" || v == "--change") && i+1 < len(argv):
			i++
			opt[v] = argv[i]
		case !strings.HasPrefix(v, "-"):
			ids = append(ids, v)
		default:
			fmt.Fprintln(wordsErr, reviewUsage)
			return 2, nil
		}
	}
	reason, in := strings.Join(strings.Fields(opt["--reason"]), " "), opt["--in"]
	switch {
	case opt["how"] == "" || len(ids) == 0 || in != "" && in != "full" && in != "confirmation":
		fmt.Fprintln(wordsErr, reviewUsage)
		return 2, nil
	case opt["how"] == "accepted" && reason == "":
		fmt.Fprintln(wordsErr, "jhon review close: --accepted needs --reason \"<why>\": the next reviewers are given it; nothing written")
		return 2, nil
	}
	top := vcs.GitTopLevel(cwd())
	if top == "" {
		fmt.Fprint(wordsErr, shownf("jhon review close: %s is not inside a git work tree\n", cwd()))
		return 2, nil
	}
	a := reviewArgs{change: opt["--change"]}
	reviewChange(top, &a)
	if a.change == "" {
		fmt.Fprintln(wordsErr, "jhon review close: no single active change on this branch: name it with --change <name>")
		return 2, nil
	}
	src, _ := readReviewRecord(top, a.change)
	text, said, err := ldd.Close(top, a.change, src, ids, in, opt["how"], reason)
	if err != nil {
		fmt.Fprint(wordsErr, shownf("jhon review close: %v; nothing written\n", err))
		return 1, nil
	}
	if err := writeAtomic(layout.At(top, filepath.Join(layout.For(top).ChangeDir(a.change), ldd.ReviewFile)), text); err != nil {
		return 2, err
	}
	for _, l := range said {
		fmt.Fprint(wordsOut, shownf("%s\n", l))
	}
	return 0, nil
}
