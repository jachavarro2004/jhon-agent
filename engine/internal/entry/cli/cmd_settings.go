package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/profiles"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/record/telemetry"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/ldd"
)

// `jhon settings`: the owner's settings (S38), settings.toml schema 1.
//
//	jhon settings [list] [--json]
//	jhon settings get <key> [--json]
//	jhon settings set <key> <value>
//	jhon settings migrate [--json]
//
// list prints every key with its value and source (default, file, env;
// --json adds the schema's kind, accepted values and default), then the
// project's LDD rules from openspec/config.yaml (source project, read-only).
// set edits the file in place, keeping comments; a value the schema refuses
// exits 2 with what it accepts, and nothing is written.
// list and get first migrate the active profile from profiles.json when
// there is no settings.toml yet. A key T15.3 removed is no error: list says on stderr
// what goes and why (--json lists it under "retired"), and migrate drops it
// from the file, backed up. migrate also rewrites the agent names T177
// retired in profiles.json, and the review_required values (4r, verify) in
// the LDD config of the project it runs in. Exit 1 when the file cannot be used.
func init() { register("settings", runSettings) }

var settingsUsage = `usage: jhon settings [list] [--json]
       jhon settings get <key> [--json]
       jhon settings set <key> <value>
       jhon settings migrate [--json]
`

func settingsUsageError(msg string) (int, error) {
	fmt.Fprintf(wordsErr, "jhon settings: %s\n\n%s", msg, settingsUsage)
	return 2, nil
}

func runSettings(argv []string) (int, error) {
	asJSON := false
	var args []string
	for _, a := range argv {
		switch {
		case a == "--json":
			asJSON = true
		case strings.HasPrefix(a, "-") && a != "-":
			return settingsUsageError("unknown option: " + a)
		default:
			args = append(args, a)
		}
	}
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	path := settings.Path()
	switch sub {
	case "list":
		if len(args) != 0 {
			return settingsUsageError("list takes no argument")
		}
		autoMigrate(path)
		return settingsList(path, asJSON)
	case "get":
		if len(args) != 1 {
			return settingsUsageError("get takes one key")
		}
		if !settings.Known(args[0]) {
			if why := settings.RetiredWhy(args[0]); why != "" {
				return settingsInvalid(&settings.InvalidError{Key: args[0], Msg: "removed in " + settings.RetiredIn(args[0]) + ": " + why})
			}
			return settingsInvalid(&settings.InvalidError{Key: args[0], Msg: "unknown key"})
		}
		autoMigrate(path)
		vals, err := settings.Load(path, os.LookupEnv)
		if err != nil {
			return settingsFileError(err)
		}
		v, ok := settings.Find(vals, args[0])
		if !ok { // never for a schema key: Load gives every one
			return settingsInvalid(&settings.InvalidError{Key: args[0], Msg: "not set"})
		}
		if asJSON {
			return 0, encodeJSON(v)
		}
		// The value as stored: a script reads it with $(…) (T317 B1).
		fmt.Fprintln(valueOut, display(v.Value))
		return 0, nil
	case "set":
		if len(args) != 2 {
			return settingsUsageError("set takes a key and a value")
		}
		if asJSON {
			return settingsUsageError("set takes no --json")
		}
		if settings.IsDashboardKey(args[0]) {
			unlock, err := release.SetupRoots().LockDashboardSettings()
			switch {
			case err == nil:
				defer unlock()
			case !errors.Is(err, os.ErrNotExist):
				return settingsFileError(err)
			}
		}
		v, err := settings.Set(path, args[0], args[1])
		if err != nil {
			return settingsInvalid(err)
		}
		fmt.Fprint(wordsOut, shownf("%s = %s in %s\n", v.Key, display(v.Value), release.Tilde(path)))
		if vals, err := settings.Load(path, os.LookupEnv); err == nil {
			if now, _ := settings.Find(vals, v.Key); now.Source == settings.SourceEnv {
				fmt.Fprintf(wordsOut, "note: %s is set and overrides it (%s)\n", now.Env, display(now.Value))
			}
		}
		return 0, nil
	case "migrate":
		if len(args) != 0 {
			return settingsUsageError("migrate takes no argument")
		}
		rep, err := migrate(path)
		if err != nil {
			return 1, err
		}
		clean, err := settings.Cleanup(path, time.Now())
		if err != nil {
			return settingsFileError(err)
		}
		// T177: the retired agent names in the profiles, and the retired
		// review_required values of the project here, rewritten.
		renamed := struct {
			Profiles []string `json:"profiles"`
			Project  []string `json:"project"`
		}{[]string{}, []string{}}
		if done, err := profiles.Migrate(profiles.Path()); err != nil {
			return settingsFileError(err)
		} else if done != nil {
			renamed.Profiles = done
		}
		if done, err := ldd.MigrateReviews(project.Root(cwd())); err != nil {
			return settingsFileError(err)
		} else if done != nil {
			renamed.Project = done
		}
		if asJSON {
			return 0, encodeJSON(struct {
				settings.Report
				Retired settings.CleanReport `json:"retired"`
				Renamed any                  `json:"renamed"`
			}{rep, clean, renamed})
		}
		for _, w := range append(renamed.Profiles, renamed.Project...) {
			fmt.Fprintf(wordsOut, "rewritten: %s\n", w)
		}
		if !rep.Done && !clean.Done {
			if len(renamed.Profiles)+len(renamed.Project) == 0 {
				fmt.Fprintf(wordsOut, "nothing to migrate (%s)\n", rep.Reason)
			}
			return 0, nil
		}
		if rep.Done {
			fmt.Fprintf(wordsOut, "migrated %d value(s) into %s\nbackup: %s\n", len(rep.Mapped), release.Tilde(path), release.Tilde(rep.Backup))
			for _, m := range rep.Mapped {
				fmt.Fprintf(wordsOut, "  %s = %s  <- %s\n", m.Key, display(m.Value), release.Tilde(m.From))
			}
			for _, s := range rep.Skipped {
				fmt.Fprintf(wordsOut, "  skipped: %s\n", s)
			}
		}
		if clean.Done {
			fmt.Fprintf(wordsOut, "dropped %d retired setting(s) from %s\nbackup: %s\n", len(clean.Notes), release.Tilde(path), release.Tilde(clean.Backup))
			for _, n := range clean.Notes {
				fmt.Fprintf(wordsOut, "  %s\n", retiredLine(n))
			}
		}
		return 0, nil
	}
	return settingsUsageError("unknown subcommand: " + sub)
}

// settingsInvalid is a refused key or value: exit 2, or 1 for any other error.
func settingsInvalid(err error) (int, error) {
	var inv *settings.InvalidError
	if !errors.As(err, &inv) {
		return settingsFileError(err)
	}
	msg := inv.Error()
	if a := settings.Accepted(inv.Key); a != "" && !strings.Contains(msg, "accepted:") && !strings.Contains(msg, "required for now") && inv.Msg != "not set" {
		msg += " (accepted: " + a + ")"
	}
	if inv.Msg == "unknown key" {
		msg += " (jhon settings list shows every key)"
	}
	fmt.Fprintf(wordsErr, "jhon settings: %s\n", msg)
	return 2, nil
}

func settingsFileError(err error) (int, error) {
	fmt.Fprintf(wordsErr, "jhon settings: %v\n", err)
	return 1, nil
}

// retiredLine says what one retired key was and what became of it.
func retiredLine(n settings.Note) string {
	was := fmt.Sprintf("%s = %s", n.Key, tomlShow(n.Was))
	if n.Ignored != "" {
		return fmt.Sprintf("%s is ignored: %s is set", was, n.Ignored)
	}
	if n.Now != "" {
		return fmt.Sprintf("%s reads as %s: %s", was, n.Now, n.Why)
	}
	return fmt.Sprintf("%s is no longer read: %s", was, n.Why)
}

// tomlShow is a value as the file wrote it: a string quoted.
func tomlShow(v any) string {
	if s, ok := v.(string); ok {
		return fmt.Sprintf("%q", s)
	}
	return fmt.Sprint(v)
}

// warnRetired says, on stderr, which retired keys the file holds and how to drop them.
func warnRetired(path string, notes []settings.Note) {
	var said bool
	for _, n := range notes {
		if n.Silent {
			continue
		}
		fmt.Fprintf(wordsErr, "jhon settings: %s\n", retiredLine(n))
		said = true
	}
	if said {
		fmt.Fprintf(wordsErr, "jhon settings: `jhon settings migrate` drops them from %s (backed up first)\n", release.Tilde(path))
	}
}

// settingsList is `jhon settings list`.
func settingsList(path string, asJSON bool) (int, error) {
	vals, err := settings.Load(path, os.LookupEnv)
	if err != nil {
		return settingsFileError(err)
	}
	notes, _ := settings.Retired(path)
	if notes == nil {
		notes = []settings.Note{}
	}
	root := project.Root(cwd())
	proj := settings.Project(root)
	// A config there that Jhon does not read is said, as risk, status and
	// deliver check say it (L149 A4).
	if _, err := project.ReadLddConfig(root); root != "" && project.Exists(project.LddConfigFile(root)) && err != nil {
		fmt.Fprintf(wordsErr, "jhon settings: the project's LDD config is not read: %v\n", err)
	}
	if asJSON {
		type projectRules struct {
			Root     string           `json:"root"`
			File     string           `json:"file"`
			Settings []settings.Value `json:"settings"`
		}
		out := struct {
			Schema   int              `json:"schema"`
			Path     string           `json:"path"`
			Settings []settings.Value `json:"settings"`
			Retired  []settings.Note  `json:"retired"`
			Project  *projectRules    `json:"project"`
		}{settings.Schema, path, vals, notes, nil}
		if proj != nil {
			out.Project = &projectRules{root, project.LddConfigFile(root), proj}
		}
		return 0, encodeJSON(out)
	}
	warnRetired(path, notes)
	// A deploy tool the file lists that is no deploy tool (T293 U4): read
	// as absent, said once.
	for _, i := range settings.IgnoredDeployTools(path) {
		fmt.Fprintf(wordsErr, "jhon settings: %s\n", i.Line())
	}
	// The shell is pi's component: while pi is off the list leaves its
	// keys out and says so; --json, get and set still have them (T231).
	if pi, _ := settings.RuntimeOn("pi"); !pi {
		shown := vals[:0:0]
		for _, v := range vals {
			if !strings.HasPrefix(v.Key, "shell.") {
				shown = append(shown, v)
			}
		}
		vals = shown
		fmt.Fprintln(wordsErr, "jhon settings: the shell.* keys are not listed while pi is off; `jhon settings list --json` lists them")
	}
	fmt.Fprint(wordsOut, shownf("settings  %s\n", release.Tilde(path)))
	printRows(vals)
	if proj != nil {
		fmt.Fprint(wordsOut, shownf("\nproject  %s (read-only)\n", release.Tilde(project.LddConfigFile(root))))
		printRows(proj)
	}
	return 0, nil
}

func printRows(vals []settings.Value) {
	kw, vw := 0, 0
	for _, v := range vals {
		kw, vw = max(kw, len(v.Key)), max(vw, len(display(v.Value)))
	}
	for _, v := range vals {
		source := v.Source
		if v.Env != "" {
			source += " (" + v.Env + ")"
		}
		fmt.Fprint(wordsOut, shownf("  %-*s  %-*s  %s\n", kw, v.Key, vw, display(v.Value), source))
	}
}

// display is a value as the listing shows it: a string bare ("" when empty),
// a block's lines joined.
func display(v any) string {
	switch x := v.(type) {
	case string:
		if x == "" {
			return `""`
		}
		return x
	case []string:
		return strings.Join(x, "; ")
	}
	return fmt.Sprint(v)
}

func encodeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func migrationSources() settings.Sources {
	return settings.Sources{Profiles: profiles.Path()}
}

// integrationEvidence is what this machine shows of each opt-in integration.
func integrationEvidence() settings.Evidence {
	return settings.Evidence{
		Telemetry: !telemetry.Off(),
	}
}

func migrate(path string) (settings.Report, error) {
	return settings.Migrate(path, migrationSources(), integrationEvidence(), time.Now())
}

// autoMigrate runs the one-time migration before a read, when it has work;
// a failure is said and the read goes on from the defaults.
func autoMigrate(path string) {
	if !settings.Pending(path, migrationSources()) {
		return
	}
	rep, err := migrate(path)
	switch {
	case err != nil:
		fmt.Fprintf(wordsErr, "jhon settings: the migration of the old settings failed: %v\n", err)
	case rep.Done:
		fmt.Fprintf(wordsErr, "jhon settings: migrated %d value(s) from the old settings into %s (backup: %s); jhon settings migrate --json lists them\n",
			len(rep.Mapped), release.Tilde(path), release.Tilde(rep.Backup))
	}
}
