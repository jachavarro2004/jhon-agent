// Package release is the committed release (docket AV1) and its
// publication: `jhon sync` and `jhon publish`, and the roots both resolve.
//
// `jhon sync` archives the source's HEAD into
// ~/.local/share/jhon/releases/<commit>/, preflights it, switches
// ~/.local/share/jhon/current to it atomically, and installs the runtime
// projections from it; `jhon publish` pushes the active release's branch to
// origin and mirror. Rendering is internal/distribution/render's, through render.go.
package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/session"
)

// Roots are the CLI's two roots (docket AV1) and the share directory.
//
// Runtime is where the binary runs from: the active release
// (~/.local/share/jhon/current) when it is the installed CLI, or a checkout
// run directly; the runtime commands always run its code. Source is the
// maintenance repository doctor, test, and sync work on: Runtime when it is
// a checkout (it holds .git), else JHON_SOURCE, else the checkout `jhon sync`
// last installed from (the install record's source, while it exists), else
// the legacy defaults: ~/dev/jhon (L207: ~/.agents is read by several tools,
// which took the checkout's agents and node_modules for theirs), or
// ~/.agents/jhon when only that one exists.
type Roots struct {
	Runtime, Source, Share string
	// A release command must undo a migration made while resolving its
	// source if the command subsequently fails.
	locateMigration *projectionBackup
	preparedInstall *preparedInstallRecord
	transaction     *ActivationTransaction
}

type preparedInstallRecord struct {
	path  string
	begin func() error
}

// WithPreparedInstallRecord tells activation that preparation owns cleanup of
// the modern record it just created. Before running incoming code, activation
// calls begin to verify that the record is still the caller's unchanged file.
// Neither Locate nor activation restores a backup over this prepared record.
func (r Roots) WithPreparedInstallRecord(path string, begin func() error) Roots {
	r.preparedInstall = &preparedInstallRecord{path, begin}
	return r
}

// Locate resolves the roots of this process. The binary is <root>/build/jhon,
// so the runtime is the parent of the directory holding the program,
// reached through the path it was started by (Invoked) with each link it is
// followed in turn (Here). A checkout run
// directly is its own runtime and source; the CLI linked from ~/.local/bin
// into a release runs from ~/.local/share/jhon/current and works on
// JHON_SOURCE or the checkout sync recorded. JHON_ROOT, when set, is the runtime (the
// override the conformance suite runs a checkout with).
func Locate() Roots {
	return roots(runtimeRoot(), os.Getenv("JHON_SOURCE"), os.Getenv("HOME"))
}

// LocateWithInstallReader resolves the same roots as Locate. It calls read
// only when source discovery needs the install record. The caller owns
// recovery of any migration performed by read.
func LocateWithInstallReader(read func(string) (session.Install, bool)) Roots {
	return resolveRoots(runtimeRoot(), os.Getenv("JHON_SOURCE"), os.Getenv("HOME"), func(home string) (string, *projectionBackup) {
		return recordedSource(home, read), nil
	})
}

// LocateForRollback resolves the source for read-only preflight, including a
// legacy install record that ordinary Locate would migrate.
func LocateForRollback() Roots {
	return LocateWithInstallReader(session.ReadInstallReadOnly)
}

func runtimeRoot() string {
	if runtime := os.Getenv("JHON_ROOT"); runtime != "" {
		return runtime
	}
	return Here(Invoked())
}

func roots(runtime, jhonSource, home string) Roots {
	return resolveRoots(runtime, jhonSource, home, recordedSourceWithRecovery)
}

func resolveRoots(runtime, jhonSource, home string, fromRecord func(string) (string, *projectionBackup)) Roots {
	r := Roots{Runtime: runtime, Share: home + "/.local/share/jhon"}
	switch {
	case Exists(filepath.Join(runtime, ".git")):
		r.Source = runtime
		return r
	case jhonSource != "":
		r.Source = jhonSource
		return r
	}
	r.Source, r.locateMigration = fromRecord(home)
	if r.Source == "" {
		r.Source = home + "/dev/jhon"
		if !Exists(r.Source) && Exists(home+"/.agents/jhon") {
			// A checkout from before L207 still found (T56c).
			r.Source = home + "/.agents/jhon"
		}
	}
	return r
}

// recordedSourceWithRecovery is the default reader: release commands can
// undo the migration on failure when there is no preparation tracking it.
func recordedSourceWithRecovery(home string) (string, *projectionBackup) {
	before := beforeInstallMigration(home)
	source := recordedSource(home, session.ReadInstall)
	if _, err := os.Lstat(session.InstallPath(home)); os.IsNotExist(err) {
		before = nil // nothing migrated
	}
	return source, before
}

// recordedSource is the checkout the install record under home names, the
// one `jhon sync` last installed from, when it still exists; "" otherwise.
func recordedSource(home string, read func(string) (session.Install, bool)) string {
	if rec, ok := read(home); ok && rec.Source != "" && Exists(rec.Source) {
		return rec.Source
	}
	return ""
}

func (r Roots) recoverLocate(o *Out, code *int) {
	if r.locateMigration != nil && *code != 0 {
		r.locateMigration.restore(o)
	}
}

// Invoked is the path this process was started by, a shell's $0: argv[0] when
// it names a path, else the PATH entry it was found in, else the
// executable the kernel reports.
func Invoked() string {
	a := os.Args[0]
	if strings.Contains(a, "/") {
		return a
	}
	if p, err := exec.LookPath(a); err == nil && filepath.IsAbs(p) {
		return p
	}
	exe, _ := os.Executable()
	return exe
}

// Here follows the links that self is, one at a
// time (a relative target against the link's directory), then take the
// parent of the directory holding the result, logically (`cd …/.. && pwd`).
// A link in a directory component is kept, so the CLI linked into
// ~/.local/bin resolves to ~/.local/share/jhon/current, not to the release
// current names: a session started through it follows `current` when it
// resumes.
func Here(self string) string {
	for range 40 {
		fi, err := os.Lstat(self)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			break
		}
		target, err := os.Readlink(self)
		if err != nil {
			break
		}
		if filepath.IsAbs(target) {
			self = target
		} else {
			self = filepath.Join(filepath.Dir(self), target)
		}
	}
	here, err := filepath.Abs(filepath.Join(filepath.Dir(self), ".."))
	if err != nil {
		return filepath.Dir(filepath.Dir(self))
	}
	return here
}

// Tilde is p with a leading $HOME written as ~. The
// match is a plain prefix, with no boundary: an empty HOME prefixes every
// path with ~.
func Tilde(p string) string {
	home := os.Getenv("HOME")
	if strings.HasPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}

// Exists is the shell's -e: the path, followed through links, exists.
func Exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// IsFile is the shell's -f: a regular file, through links.
func IsFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// IsDir is the shell's -d: a directory, through links.
func IsDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
