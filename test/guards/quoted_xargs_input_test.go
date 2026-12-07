// T300, second adversarial round: GNU xargs (without -0 or -d) reads quotes
// and backslashes in its input and strips an -I line's leading blanks, so
// `'-i'`, `"-i"`, `\-i` and ` -i` reach sed as -i. The guard's reading of a
// visible feed (engine/internal/safety/shellparse/read.go, xargs) splits on blanks only and
// handed sed `'-i'`, an operand; the line passed and the real sed truncated
// victim (21 bytes -> 0). sed was refused on main 8098af2, so these lines
// are new writes. Each must be refused in both runtimes.

package guards

import (
	"strconv"
	"testing"
)

func TestXargsQuotedInputNeverHidesASedOption(t *testing.T) {
	t.Parallel()
	dir, _ := inspectionPagingRepo(t)
	for _, command := range []string{
		`echo "'-i'" victim | xargs sed d`,
		`printf '%s\n' '"-i"' victim | xargs sed d`,
		`echo '\-i' victim | xargs sed d`,
		`xargs sed d <<< "'-i' victim"`,
		"xargs sed d <<'EOF'\n'-i' victim\nEOF",
		`echo "'--in-place'" victim | xargs sed d`,
		`printf '%s\n' "'-i'" victim | xargs -n2 sed d`,
		`printf '%s\n' ' -i' | xargs -I{} sed d {} victim`,
		`printf '%s\n' "'-i'" | xargs -I{} sed d {} victim`,
		`echo -e '\0055i' victim | xargs sed d`,
		`echo "'-es/a/b/w victim'" | xargs sed -n -e p`,
	} {
		t.Run(strconv.Quote(command), func(t *testing.T) {
			t.Parallel()
			if r := inspectionPagingPreTool(t, dir, command); r.Code != 2 {
				t.Errorf("pre-tool: %s: exit %d, want a refusal: %s%s", command, r.Code, r.Stdout, r.Stderr)
			}
			if r := inspectionPagingPi(t, dir, command); r.Code != 2 {
				t.Errorf("pi inspect: %s: exit %d, want a refusal: %s%s", command, r.Code, r.Stdout, r.Stderr)
			}
		})
	}
}
