package ldd

import (
	"bytes"
	"encoding/json"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/vcs"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/discover"
	"github.com/jachavarro2004/jhon-agent/engine/internal/testrun/execution"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/lddconfig"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// ── status ──────────────────────────────────────────────────────────────────

// ArtifactStatus is one artifact of a change, its path relative to the root, and its state.
type ArtifactStatus struct {
	Artifact string `json:"artifact"`
	State    string `json:"state"`
	Path     string `json:"path"`
}

// Status is what `jhon status` reports.
type Status struct {
	// Ok is false only when no change can be selected from the arguments given.
	Ok        bool
	Change    *string
	Directory *string
	// ActiveChanges is reported only when no change is selected (Change nil).
	ActiveChanges []string
	// RankedChanges are the active changes that are not umbrellas, ranked by
	// pending work (RankChanges); reported only when no change is selected.
	RankedChanges []string
	// Umbrellas are the active changes that only start others (IsUmbrella),
	// by name: never selected by default, listed apart.
	Umbrellas []string
	Artifacts []ArtifactStatus
	Tasks     TaskProgress
	// Next is one advisory suggestion (`next_action`); never a gate, and any
	// phase may run or be skipped.
	Next string
	// Command is the exact command the next step runs, the change's name
	// filled in; "" when the next step is no command. Human and Brief print it.
	Command string
	Notes   []string
	// Tests is the change's last recorded test run (`jhon executions run`), or nil.
	Tests *execution.LastRun
	// StrictTdd is the project's Strict TDD preference: what agents follow, never a gate.
	StrictTdd lddconfig.StrictTdd
	// Projects are the resolved projects: live discovery with the config's overrides applied.
	Projects []discover.ResolvedProject
	// Vcs is the root's VCS state, a fact; below `ready` it is noted.
	Vcs vcs.Vcs
	// Route is the selected change's route from its diff now, or nil when
	// none is selected or the config cannot be read.
	Route *Route
	// Mode is the owner's permission mode for the project (`jhon mode`),
	// which `jhon status` sets; "" leaves it out.
	Mode string
	// Ldd is LDD's state for the project, which `jhon status` sets; nil
	// leaves it out.
	Ldd *LddState
	// Needs is what the selected change's record needs (NeedsOf), or nil
	// without a route.
	Needs *Needs
	// Branch is the branch that names a change with no folder
	// (FolderlessChange); "" for a change with one.
	Branch string
	// WorktreePerChange is the project's `worktree_per_change` setting;
	// reported only when true.
	WorktreePerChange bool
	// Cleanup is what archived changes leave behind (ArchivedCleanup);
	// reported only when not empty.
	Cleanup []Cleanup
	// Archived is the default branch that holds the selected change
	// archived while this checkout still has it active (T347, K6); "" when
	// it does not.
	Archived string
	// Workspace is the project's multi-repository workspace (T57 W2), which
	// `jhon status` sets; nil, outside one, leaves it out.
	Workspace *workspace.Info
	// Members are the selected change's members' deliveries in a workspace
	// (MemberDeliveries), which `jhon status` sets; none leaves them out.
	Members []MemberDelivery
}

// LddState is LDD's state for the project: always on, from the default
// (T72: the retired `jhon ldd off` turns nothing off), and whether LDD is
// set up there, active: a layout's config is there (project.UsesLdd).
type LddState struct {
	State  string `json:"state"`
	Source string `json:"source"`
	Active bool   `json:"active"`
}

// object is the status as `--json` prints it, keys in their printed
// order: the idle state and a selected change build theirs differently.
func (s Status) object() object {
	o := s.fields()
	if s.Mode != "" {
		o = append(o, member{"mode", s.Mode})
	}
	if s.Ldd != nil {
		o = append(o, member{"ldd", s.Ldd})
	}
	if s.Change != nil {
		o = append(o, member{"needs", s.Needs}, member{"folder", s.Branch == ""})
		if s.Archived != "" {
			o = append(o, member{"archived", s.Archived})
		}
	}
	if s.WorktreePerChange {
		o = append(o, member{"worktree_per_change", true})
	}
	if len(s.Cleanup) > 0 {
		o = append(o, member{"cleanup", s.Cleanup})
	}
	if s.Workspace != nil {
		o = append(o, member{"workspace", s.Workspace})
	}
	if len(s.Members) > 0 {
		o = append(o, member{"members", s.Members})
	}
	return o
}

func (s Status) fields() object {
	if s.Change == nil {
		return object{
			{"ok", s.Ok}, {"change", s.Change}, {"directory", s.Directory}, {"activeChanges", s.ActiveChanges},
			{"rankedChanges", s.RankedChanges}, {"umbrellas", s.Umbrellas}, {"artifacts", s.Artifacts}, {"vcs", s.Vcs}, {"tasks", s.Tasks}, {"next", s.Next}, {"notes", s.Notes},
			{"tests", s.Tests}, {"strict_tdd", s.StrictTdd}, {"projects", s.Projects},
		}
	}
	return object{
		{"ok", s.Ok}, {"change", s.Change}, {"directory", s.Directory}, {"artifacts", s.Artifacts}, {"tasks", s.Tasks},
		{"next", s.Next}, {"notes", s.Notes}, {"tests", s.Tests}, {"strict_tdd", s.StrictTdd}, {"projects", s.Projects},
		{"vcs", s.Vcs}, {"route", s.Route}, {"umbrellas", s.Umbrellas},
	}
}

// MarshalJSON writes the status with object's keys and order.
func (s Status) MarshalJSON() ([]byte, error) { return s.object().MarshalJSON() }

// A member is one key of an object.
type member struct {
	key   string
	value any
}

// object is a JSON object whose keys keep their order.
type object []member

// set replaces the value at key in place, or appends it, as assigning a property does.
func (o object) set(key string, value any) object {
	for i := range o {
		if o[i].key == key {
			o[i].value = value
			return o
		}
	}
	return append(o, member{key, value})
}

func (o object) get(key string) (any, bool) {
	for _, m := range o {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

// MarshalJSON writes the members in order, without HTML escaping.
func (o object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		if err := enc.Encode(m.key); err != nil {
			return nil, err
		}
		b.Truncate(b.Len() - 1)
		b.WriteByte(':')
		if err := enc.Encode(m.value); err != nil {
			return nil, err
		}
		b.Truncate(b.Len() - 1)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}
