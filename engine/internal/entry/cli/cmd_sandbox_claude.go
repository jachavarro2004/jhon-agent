package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
)

// claudeBashRules are the Bash deny and ask rules in Claude Code's settings
// (L899 b). With sandbox.mode on Claude Code matches them against the
// wrapped command, so they stop applying, and the hook cannot honour them:
// the status and the doctor say how many there are, never what they say.
// Unreadable are the settings files that exist and could not be read.
type claudeBashRules struct {
	Deny       int      `json:"deny"`
	Ask        int      `json:"ask"`
	Unreadable []string `json:"unreadable"`
}

// claudeSettingsFiles are the settings files Claude Code documents for a
// session in the project top: the user's (~/.claude/settings.json, or under
// CLAUDE_CONFIG_DIR), the project's and the project's local one.
func claudeSettingsFiles(top string) []string {
	user := os.Getenv("CLAUDE_CONFIG_DIR")
	if user == "" {
		user = filepath.Join(project.Home(), ".claude")
	}
	return []string{filepath.Join(user, "settings.json"), filepath.Join(top, ".claude", "settings.json"), filepath.Join(top, ".claude", "settings.local.json")}
}

// claudeSettingsLimit is the most a Claude Code settings file may hold for
// the status to read it.
const claudeSettingsLimit = boundedfile.ClaudeSettingsLimit

// claudeBashRulesIn counts the rules of files whose tool is Bash (`Bash` or
// `Bash(...)`) under permissions.deny and permissions.ask. A file that is
// not there holds none; one that is there and is not a settings object, or
// whose permissions are not lists, is unreadable. The project's files are
// the project's to change, and a sandboxed command can make one a FIFO, a
// device or a huge file: each is read without blocking and within
// claudeSettingsLimit (sandbox.ReadBounded, T286 S5), and one that is no
// regular file of at most that size is unreadable, not read.
func claudeBashRulesIn(files []string) *claudeBashRules {
	rules := &claudeBashRules{Unreadable: []string{}}
	for _, file := range files {
		data, present, problem := sandbox.ReadBounded(file, claudeSettingsLimit)
		if !present {
			continue
		}
		var err error
		if problem != "" {
			err = errors.New(problem)
		}
		var doc struct {
			Permissions struct {
				Deny, Ask []any
			} `json:"permissions"`
		}
		if err != nil || json.Unmarshal(data, &doc) != nil {
			rules.Unreadable = append(rules.Unreadable, file)
			continue
		}
		isBash := func(rule any) bool {
			text, _ := rule.(string)
			return text == "Bash" || strings.HasPrefix(text, "Bash(")
		}
		for _, rule := range doc.Permissions.Deny {
			if isBash(rule) {
				rules.Deny++
			}
		}
		for _, rule := range doc.Permissions.Ask {
			if isBash(rule) {
				rules.Ask++
			}
		}
	}
	return rules
}

// warning is what the status and the doctor say of the rules, or "" when
// there is nothing to say: no rule, and no file left unread.
func (r *claudeBashRules) warning() string {
	count := func(n int, kind string) string {
		if n == 1 {
			return "1 Bash " + kind + " rule"
		}
		return strconv.Itoa(n) + " Bash " + kind + " rules"
	}
	switch {
	case r == nil || r.Deny+r.Ask == 0 && len(r.Unreadable) == 0:
		return ""
	case r.Deny+r.Ask == 0:
		return "Claude Code's settings could not be read for Bash deny and ask rules, which do not apply to sandboxed commands (unreadable: " + strings.Join(r.Unreadable, ", ") + ")"
	}
	said := "Claude Code's settings hold " + count(r.Deny, "deny") + " and " + count(r.Ask, "ask") + ", which do not apply to sandboxed commands (Claude Code matches them against the wrapped command)"
	if len(r.Unreadable) > 0 {
		said += "; unreadable: " + strings.Join(r.Unreadable, ", ")
	}
	return said
}
