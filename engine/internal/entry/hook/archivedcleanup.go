package hook

import (
	"fmt"
	"os"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

func init() {
	Handlers["archived-cleanup"] = ArchivedCleanup
	// ldd reads no settings: its pass and notes read ldd.clean_archived here.
	ldd.CleanArchivedOn = func() bool { return settings.On(ldd.CleanArchivedSetting) }
}

// ArchivedCleanup is pi's main session's start (`archived-cleanup`, payload
// {"cwd"}, T347): what the archived changes left behind that is all on the
// default branch is removed (ldd.CleanArchived), and {"lines"} says what
// was removed and what was left, one line each. The shell runs it once, at
// an interactive startup; it removes nothing in a pi child or inside the
// sandbox.
func ArchivedCleanup(_ []string, io IO) int {
	p, ok := read(io.In)
	lines := []string{}
	if ok && cleanupAllowed() {
		lines = append(lines, ldd.CleanArchived(p.Cwd(), sessionRoots())...)
	}
	fmt.Fprint(io.Out, marshal(map[string]any{"lines": lines}))
	return 0
}

// cleanupAllowed is whether this process may remove an archived change's
// leftovers: never in a pi child (a sub-agent) nor inside the sandbox.
func cleanupAllowed() bool { return os.Getenv("JHON_PI_CHILD") != "1" && !sandbox.Inside() }

// mainStart is whether a Claude Code SessionStart is the start of the main
// interactive session: a fresh start (not a resume, a /clear or a
// compaction), no agent_id (a sub-agent's), an interactive entry point
// (`cli`, `claude-vscode`; -p and the SDK are `sdk-*`), and no print-mode
// launch through jhon start (AgentLoadedEnv).
func mainStart(p Payload) bool {
	entry := os.Getenv("CLAUDE_CODE_ENTRYPOINT")
	return cleanupAllowed() && (entry == "cli" || entry == "claude-vscode") && os.Getenv(AgentLoadedEnv) == "" &&
		p.Str("source") == "startup" && strings.TrimSpace(p.Str("agent_id")) == ""
}

// sessionRoots are the folders the session is registered to besides its
// cwd: Claude Code's project folder and the sandbox's pinned project.
func sessionRoots() []string {
	return []string{os.Getenv("CLAUDE_PROJECT_DIR"), os.Getenv(sandbox.ProjectEnv)}
}
