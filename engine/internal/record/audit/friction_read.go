package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// readNotes is the notes a guard's note text holds, each with its guard
// and class, and each pass of the owner's mode or grant it names.
func readNotes(text, id, at string) []FrictionEvent {
	var out []FrictionEvent
	locs := notePrefix.FindAllStringSubmatchIndex(text, -1)
	for i, loc := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		prefix, body := text[loc[2]:loc[3]], strings.TrimSpace(text[loc[3]:end])
		by, class := "", "other"
		switch {
		case strings.HasPrefix(prefix, "delivery note"):
			by, class = "route-guard", "delivery"
		case strings.HasPrefix(prefix, "advisory"):
			by, class = "safety-guard", "advisory"
		case strings.HasPrefix(body, "allowed by the owner's "):
			by, class = "mode", "allowed by mode"
			mode := ""
			for _, part := range strings.Split(body, "; ") {
				if m := modePass.FindStringSubmatch(part); m != nil {
					mode, part = m[1], m[2]
				}
				if cls := classOf(part); cls != "" && mode != "" {
					out = append(out, FrictionEvent{Kind: KindAllowed, By: mode, Class: cls, ID: id, At: at})
				}
			}
		case strings.HasPrefix(body, "the sandbox opens "):
			by, class = "safety-guard", "sandbox opening"
			if strings.Contains(body, "the owner's outside-write grant") {
				out = append(out, FrictionEvent{Kind: KindAllowed, By: "grant", Class: "outside-write", ID: id, At: at})
			}
			if strings.Contains(body, "the owner's yes for this session") {
				out = append(out, FrictionEvent{Kind: KindAllowed, By: "session yes", Class: "outside-write", ID: id, At: at})
			}
		case strings.HasPrefix(body, "LDD is not set up"):
			by, class = "route-guard", "LDD not set up"
		case strings.HasPrefix(body, "the command writes "):
			by, class = "scope-guard", "scope writes"
		}
		out = append(out, FrictionEvent{Kind: KindNote, By: by, Class: class, ID: id, At: at})
	}
	return out
}

// askEvents are an ask's events, one per class its question names
// (`<class>: <what>; …`), or one of class "other" when it names none.
func askEvents(ask, id, at string) []FrictionEvent {
	var out []FrictionEvent
	for _, part := range strings.Split(ask, "; ") {
		if cls := classOf(strings.TrimSpace(part)); cls != "" && !slices.ContainsFunc(out, func(e FrictionEvent) bool { return e.Class == cls }) {
			out = append(out, FrictionEvent{Kind: KindAsk, Class: cls, ID: id, At: at})
		}
	}
	if len(out) == 0 {
		out = append(out, FrictionEvent{Kind: KindAsk, Class: "other", ID: id, At: at})
	}
	return out
}

// frictionLine is what a line of either runtime says that friction reads.
type frictionLine struct {
	Type       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	UUID       string          `json:"uuid"`
	Entrypoint *string         `json:"entrypoint"`
	CustomType string          `json:"customType"`
	Data       json.RawMessage `json:"data"`
	Message    *struct {
		Role       string          `json:"role"`
		ToolCallID string          `json:"toolCallId"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
	Attachment *struct {
		Type      string          `json:"type"`
		HookName  string          `json:"hookName"`
		HookEvent string          `json:"hookEvent"`
		ToolUseID string          `json:"toolUseID"`
		Content   json.RawMessage `json:"content"`
		Stdout    string          `json:"stdout"`
	} `json:"attachment"`
}

// rawTexts is a content's text parts: a string, strings, or text parts.
func rawTexts(raw json.RawMessage) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []string{s}
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []string
	for _, item := range list {
		var part struct{ Type, Text string }
		if json.Unmarshal(item, &s) == nil {
			out = append(out, s)
		} else if json.Unmarshal(item, &part) == nil && part.Type == "text" {
			out = append(out, part.Text)
		}
	}
	return out
}

// sessionFiles are a session's transcript files: its main file, then
// every .jsonl under the session's own folder (its sub-agents), in name order.
func sessionFiles(mainPath string) []string {
	files := []string{mainPath}
	var more []string
	_ = filepath.WalkDir(strings.TrimSuffix(mainPath, ".jsonl"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			more = append(more, p)
		}
		return nil
	})
	slices.Sort(more)
	return append(files, more...)
}

// SessionFriction reads what the guards did to the calls of the session
// whose main transcript is mainPath, and its sub-agents'.
func SessionFriction(mainPath string) *Friction {
	f := &Friction{runtime: "claude-code"}
	if IsPiSession(mainPath) {
		f.runtime = "pi"
	}
	seen := map[string]bool{}
	for i, file := range sessionFiles(mainPath) {
		f.files++
		readFriction(f, file, i == 0, seen)
	}
	return f
}

// readFriction adds what one transcript file shows to f; main says it is
// the session's main file, whose first entrypoint is the session's.
// seen keys each counted call and each note given, so a call or a note
// given twice counts once.
func readFriction(f *Friction, file string, main bool, seen map[string]bool) {
	r, err := os.Open(file)
	if err != nil {
		return
	}
	defer r.Close()
	br := bufio.NewReaderSize(r, 1<<20)
	decided := !main
	add := func(es ...FrictionEvent) {
		for _, e := range es {
			if key := e.Kind + "\x00" + e.ID + "\x00" + e.By + "\x00" + e.Class; e.ID == "" || !seen[key] {
				seen[key] = true
				f.Events = append(f.Events, e)
			}
		}
	}
	result := func(id, at string, parts []string, pi bool) {
		text := strings.Join(parts, "\n")
		// A call given twice in the session (a copy within it) is counted
		// apart, as the phase gate's "repeated".
		if id != "" && seen["result\x00"+id] {
			f.dupResults++
			if _, ok := classifyResult(text); ok {
				f.dupStops++
			}
			return
		}
		if id != "" {
			seen["result\x00"+id] = true
		}
		f.ToolResults++
		f.results = append(f.results, frictionResult{id, at, phaseGateStop(text)})
		if e, ok := classifyResult(text); ok {
			e.ID, e.At = id, at
			add(e)
		} else if writerAnswer.MatchString(strings.TrimSpace(text)) {
			f.Routing++
			f.routed = append(f.routed, frictionResult{id: id, at: at})
		} else if mergeRefusedNoRed(text) {
			f.MergeNoRed++
			f.mergeNoRed = append(f.mergeNoRed, frictionResult{id: id, at: at})
		}
		if !pi {
			return
		}
		// pi adds a guard's note to the call's result as a part of its own
		// (shell/lib/guards/guards.ts formatEdited); its owner declining a question
		// blocks the call with the question.
		if trimmed := strings.TrimSpace(text); piOwnerDeclined.MatchString(trimmed) {
			add(askEvents(strings.TrimSuffix(trimmed, ": the owner did not authorize it"), id, at)...)
		}
		for _, t := range piNoteTexts(parts) {
			add(readNotes(t, id, at)...)
		}
	}
	for {
		raw, rerr := br.ReadBytes('\n')
		var l frictionLine
		if len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &l) == nil {
			if !decided && l.Entrypoint != nil {
				f.entrypoint, decided = *l.Entrypoint, true
			}
			switch {
			case l.Type == "user" && l.Message != nil:
				var parts []struct {
					Type      string          `json:"type"`
					ToolUseID string          `json:"tool_use_id"`
					Content   json.RawMessage `json:"content"`
				}
				if json.Unmarshal(l.Message.Content, &parts) == nil {
					for _, p := range parts {
						if p.Type == "tool_result" {
							result(p.ToolUseID, l.Timestamp, rawTexts(p.Content), false)
						}
					}
				}
			case l.Type == "message" && l.Message != nil && l.Message.Role == "toolResult":
				result(l.Message.ToolCallID, l.Timestamp, rawTexts(l.Message.Content), true)
			case l.Type == "custom" && l.CustomType == piAuthorizationEntry:
				var d struct {
					Classes    []string `json:"classes"`
					Ask        string   `json:"ask"`
					ToolCallID string   `json:"toolCallId"`
				}
				if json.Unmarshal(l.Data, &d) == nil && len(d.Classes) > 0 {
					for _, cls := range d.Classes {
						add(FrictionEvent{Kind: KindAsk, Class: cls, ID: d.ToolCallID, At: l.Timestamp})
					}
				}
			case l.Type == "attachment" && l.Attachment != nil && strings.HasPrefix(l.Attachment.Type, "hook_") &&
				(l.Attachment.HookEvent == "PreToolUse" || strings.HasPrefix(l.Attachment.HookName, "PreToolUse")):
				hookAttachment(l, add)
			}
		}
		if rerr != nil {
			return
		}
	}
}

// hookAttachment reads a Claude Code PreToolUse hook attachment: the note
// it gave (hook_additional_context's content, or a hook_success's stdout,
// the hook's output as printed: its additionalContext), or its question
// (permissionDecision ask). The same note given both ways counts once:
// both carry the call's id.
func hookAttachment(l frictionLine, add func(...FrictionEvent)) {
	a := l.Attachment
	id := a.ToolUseID
	if id == "" && l.UUID != "" {
		id = "attachment:" + l.UUID
	}
	texts := rawTexts(a.Content)
	if strings.Join(texts, "") == "" && a.Type == "hook_success" && a.Stdout != "" {
		var out struct {
			Specific struct {
				Context  string `json:"additionalContext"`
				Decision string `json:"permissionDecision"`
				Reason   string `json:"permissionDecisionReason"`
			} `json:"hookSpecificOutput"`
		}
		if json.Unmarshal([]byte(a.Stdout), &out) != nil {
			return
		}
		texts = []string{out.Specific.Context}
		if out.Specific.Decision == "ask" {
			add(askEvents(out.Specific.Reason, id, l.Timestamp)...)
		}
	}
	for _, t := range texts {
		add(readNotes(t, id, l.Timestamp)...)
	}
}
