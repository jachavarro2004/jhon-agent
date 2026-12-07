package cli

import (
	"fmt"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/version"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/jscompat"
)

// `jhon version [--json]` (and `jhon --version`): the version stamped into
// this binary (internal/distribution/version). Read-only; exit 2 on a usage error.
func init() { register("version", runVersion) }

const versionUsage = "usage: jhon version [--json]\n"

func runVersion(argv []string) (int, error) {
	json := false
	for _, a := range argv {
		if a != "--json" {
			fmt.Fprintf(wordsErr, "jhon version: unknown argument: %s\n%s", a, versionUsage)
			return 2, nil
		}
		json = true
	}
	if !json {
		fmt.Fprintf(valueOut, "jhon %s\n", version.String())
		return 0, nil
	}
	fmt.Println(jscompat.StringifyValue(jscompat.Obj("version", version.Version, "commit", version.Commit, "date", version.Date)))
	return 0, nil
}
