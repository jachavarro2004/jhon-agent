package guard

import (
	"os"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/shellparse"
)

// Credentials by reach for every program (T287, S10): T271 refused a
// listed reader's operand that reaches a credentials file; any other
// program was not judged, so a line that handed one to a program that
// reads, copies, packs or sends it (aws s3 cp, curl -T, scp, tar, cp, a
// script) passed by its other effects, a remote ask a mode covers or the
// class rule's unreadable ask, which super-yolo covers. A credentials file
// is the owner's whatever program reads it: a word of any program that
// reaches one (credentialHanded) is refused in every mode, for every
// caller, with the fix. One rule, by reach, never by spelling:
//
//   - the word reaches a credentials file that is there: a path that is
//     one (by its name or a link's target) or lies in a home credentials
//     folder and exists, a shell glob whose expansion holds one, a find
//     -name feeding the program; read as the word, an option's value
//     (`--body=x`, `if=x`, glued: `-d@x`), an @file or <file (`@x`,
//     `f=@x;type=…`, `f=<x`), a file:// URL or a container mount's source
//     (`-v x:/c`); or the file its input is (`< x`), for any program. A word that names no file (a pattern,
//     an identifier such as `credentials`), a template, an exclusion
//     (`--exclude=`, `!glob`) and a word the guard cannot resolve outside a
//     folder it knows are not judged;
//   - for its operands, the program may read what they hold: not a
//     program that never runs or reads more than names, counts and modes
//     (shellparse.NeverRuns by a trusted name, and handedNames), whose operands
//     T271's readers' rule reads where it prints;
//   - the word is not the program's own credential option, through which
//     it uses the credential as one (credentialUses: ssh -i, curl --cert,
//     docker --env-file): that list stays a list, as which word is a
//     program's identity is that program's grammar.
//
// The rule does not read where the line runs: with the sandbox off every
// program reads the credentials, and with it on a project's .env is as
// readable inside it as outside; a home credentials folder the work
// sandbox hides is the one place a refused line would only have failed.

// handedAlt is the fix a credentials file handed to a program is refused with.
const handedAlt = "use the credential as one, through the program's own option or variable for it (ssh -i, scp -i, curl --cert or --key, " +
	"docker --env-file, a tool's --profile), never as a file it reads, copies or sends; a template such as .env.example is sent like any file; " +
	"or the owner runs the line himself"

// mountAlt is the fix a container mount of a credentials file or folder is
// refused with: docker runs outside the sandbox, and the container reads
// what is mounted (T287 B2).
const mountAlt = "mount no credentials file or folder into a container: run the cloud tool itself on a line of its own, where it finds the owner's credentials, " +
	"or give the container what it needs with --env-file; or the owner runs the line himself"

// handedNames are the programs, besides shellparse.NeverRuns, whose operands are
// names they change or follow and never read the bytes of: modes and
// owners, links, a walk's roots (find, fd: names), the shell's own
// source (the file configures the shell that runs the line, a use), and
// the writers and removers judged as writes (judgeWrite) or by their own
// reading (git).
var handedNames = set("chmod", "chown", "chgrp", "ln", "find", "fd", "source", ".", "rm", "rmdir", "unlink", "shred", "srm", "rimraf",
	"mv", "tee", "truncate", "mkdir", "touch", "git", "test", "[", "[[", "export", "unset", "cd", "pushd")

// credentialUse is how a program takes a credential it uses as one: the
// options whose value is it (the next word, `--opt=value`, a single
// letter's attached value, as `-i~/.ssh/key`), or every operand.
type credentialUse struct {
	opts map[string]bool
	all  func(args []string) bool
}

// credentialUses are the programs that take a credential as one, by their
// manuals: ssh's identity, config and -o options (IdentityFile, a known
// hosts file), the agent's keys, the key ssh-keygen works on, the client
// certificates and keys of curl, wget, openssl, kubectl, docker and age,
// the key files of gcloud, and gpg's keyring and imports; gh's ssh-key and
// gpg-key add register a key (a public one). Any program's --env-file
// loads a file as its environment (docker, compose, node, bun, deno, uv).
var credentialUses = map[string]credentialUse{
	"ssh":         {opts: set("-i", "-F", "-o")},
	"scp":         {opts: set("-i", "-F", "-o")},
	"sftp":        {opts: set("-i", "-F", "-o")},
	"ssh-copy-id": {opts: set("-i", "-F", "-o")},
	"autossh":     {opts: set("-i", "-F", "-o")},
	"ssh-add":     {all: func([]string) bool { return true }},
	"ssh-keygen":  {opts: set("-f")},
	"curl": {opts: set("-E", "--cert", "--key", "--cacert", "--capath", "--crlfile", "--pinnedpubkey", "--netrc-file", "-K", "--config",
		"--proxy-cert", "--proxy-key", "--proxy-cacert", "--proxy-capath", "--proxy-crlfile")},
	"wget": {opts: set("--certificate", "--private-key", "--ca-certificate", "--ca-directory", "--crl-file", "--config")},
	"openssl": {opts: set("-key", "-inkey", "-signkey", "-CAkey", "-CA", "-cert", "-CAfile", "-CApath", "-certfile", "-keyfile", "-passin", "-pass"),
		all: func(args []string) bool { return len(args) > 0 && (args[0] == "x509" || args[0] == "verify") }},
	"kubectl": {opts: set("--kubeconfig", "--client-key", "--client-certificate", "--certificate-authority")},
	"helm":    {opts: set("--kubeconfig", "--key-file", "--cert-file", "--ca-file")},
	"docker":  {opts: set("--tlscert", "--tlskey", "--tlscacert", "--config")},
	"age":     {opts: set("-i", "--identity", "-R", "--recipients-file")},
	"gcloud":  {opts: set("--key-file", "--cred-file", "--credential-file-override")},
	"aws":     {opts: set("--ca-bundle")},
	"gpg":     {opts: gpgUses, all: gpgImports},
	"gpg2":    {opts: gpgUses, all: gpgImports},
	"gh": {all: func(args []string) bool {
		return len(args) > 1 && (args[0] == "ssh-key" || args[0] == "gpg-key") && args[1] == "add"
	}},
	"dotenv":  {opts: set("-e", "-f", "--file")},
	"env-cmd": {opts: set("-f", "--file")},
	"sops":    {all: func(args []string) bool { return slices.Contains(args, "-e") || slices.Contains(args, "--encrypt") }},
}

// pythonDotenv is python-dotenv's own use of its file: `python -m dotenv
// -f <file> run …` loads it as the environment of what it runs.
var pythonDotenv = credentialUse{opts: set("-f", "--file")}

// containerRunners are the programs whose run and create mount a host path
// into a container (-v, --volume, --mount): the container reads it.
var containerRunners = set("docker", "podman", "nerdctl")

// globEscape is a glob as written with its wildcards escaped (`\*.pem`).
var globEscape = strings.NewReplacer("*", `\*`, "?", `\?`, "[", `\[`)

var gpgUses = set("--homedir", "--keyring", "--secret-keyring", "--primary-keyring", "--passphrase-file", "--options", "--trustdb-name")

// gpgImports is whether gpg imports its operands as keys.
func gpgImports(args []string) bool {
	return slices.Contains(args, "--import") || slices.Contains(args, "--import-ownertrust")
}

// credentialHanded is the refusal of each word of p, run in st's directory,
// that hands it a credentials file as content (above), and of the file its
// input is.
func credentialHanded(p shellparse.Program, name string, args []string, ctx *Ctx, vars map[string]string, st *State) []Finding {
	var out []Finding
	refuseWith := func(word, hit, alt string) {
		f := Finding{Level: "deny", What: name + " " + word, Why: CredentialsWhy(hit), Alt: alt, Content: true}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	refuse := func(word, hit string) { refuseWith(word, hit, handedAlt) }
	dir := st.Dir
	// Its input is any program's to read, one that never reads its
	// operands' bytes included (`tr a b < f`, `tee x < f`).
	if p.InputFile != "" {
		if hit := handedReach(p.InputFile, dir, ctx, vars, st); hit != "" {
			refuse("< "+p.InputFile, hit)
		}
	}
	_, reader := contentReaders[name]
	if !reader && (shellparse.NeverRuns(name) && trusted(p, ctx) || handedNames[name]) {
		return out
	}
	if p.ScriptFile != "" {
		if hit := handedReach(p.ScriptFile, dir, ctx, vars, st); hit != "" {
			refuse("< "+p.ScriptFile, hit)
		}
	}
	if reader {
		return out // its operands are T271's (credentialReads)
	}
	fromFind := slices.ContainsFunc(p.Via, func(v string) bool { return strings.HasPrefix(v, "find -") })
	raw := ""
	if p.Raw != nil {
		raw = *p.Raw
	}
	for _, hw := range handedWords(name, args) {
		w := hw.word
		if hw.mount {
			if hit := handedReach(w, dir, ctx, vars, st); hit != "" {
				refuseWith("-v "+w, hit, mountAlt)
			}
			continue
		}
		if quotedGlob(raw, w) {
			continue
		}
		if w == "{}" && fromFind {
			for _, g := range st.FindSelect {
				if hit := selectionReach(g, st.FindPaths, dir, ctx, vars); hit != "" {
					refuse("{} (find -name "+g+")", hit)
				}
			}
			continue
		}
		if hit := handedReach(w, dir, ctx, vars, st); hit != "" {
			refuse(w, hit)
		}
	}
	return out
}

// quotedGlob is whether w is a glob the line raw quotes or escapes: the
// program's own pattern, which it may read to include or to leave files
// out of a walk; only the shell's expansion hands files.
func quotedGlob(raw, w string) bool {
	return isGlob(w) && (strings.Contains(raw, "'"+w+"'") || strings.Contains(raw, `"`+w+`"`) || strings.Contains(raw, globEscape.Replace(w)))
}

// handedWord is a word handedWords gives: the file it may name, and
// whether it is a container mount's source.
type handedWord struct {
	word  string
	mount bool
}

// handedWords are the words of a program's arguments that may name a file
// it reads: each word, an option's value (spaced, after `=`, or glued to a
// single letter: `-d@x`, `-Tx`), an @file or <file with curl's `;type=…`
// attributes dropped, a file:// URL, and a container mount's source
// (mountSource); but the program's own credential options
// (credentialUses), any --env-file, and the values of the options that
// leave files out.
func handedWords(name string, args []string) []handedWord {
	use := credentialUses[name]
	if use.all != nil && use.all(args) {
		return nil
	}
	if i := slices.Index(args, "dotenv"); strings.HasPrefix(name, "python") && i > 0 && args[i-1] == "-m" {
		use = pythonDotenv
	}
	var out []handedWord
	add := func(w string) {
		for _, pre := range []string{"file://", "fileb://"} {
			w = strings.TrimPrefix(w, pre)
		}
		for _, pre := range []string{"@", "<"} {
			if r, ok := strings.CutPrefix(w, pre); ok {
				w, _, _ = strings.Cut(r, ";")
			}
		}
		if w != "" && !strings.HasPrefix(w, "!") {
			out = append(out, handedWord{word: w})
		}
	}
	// operand is a word read as an operand: a key=value's value (dd's if=,
	// make's X=, curl -F's f=@x), else the word.
	operand := func(a string) {
		if n, v, eq := strings.Cut(a, "="); eq && n != "" && !strings.ContainsAny(n, "/ ") {
			add(v)
			return
		}
		add(a)
	}
	running := false // a container runner's run or create was seen
	for k := 0; k < len(args); k++ {
		a := args[k]
		if containerRunners[name] {
			running = running || a == "run" || a == "create"
			if src, _, skip, ok := mountSource(args, k); ok && running {
				if src != "" {
					out = append(out, handedWord{word: src, mount: true})
				}
				k += skip
				continue
			}
		}
		// zip's exclusion list runs to the next option (`-x a b -q`).
		if name == "zip" && (a == "-x" || a == "--exclude") {
			for k+1 < len(args) && !strings.HasPrefix(args[k+1], "-") {
				k++
			}
			continue
		}
		if a == "--" {
			for _, w := range args[k+1:] {
				add(w)
			}
			break
		}
		if strings.HasPrefix(a, "--") {
			n, v, eq := strings.Cut(a, "=")
			own := use.opts[n] || n == "--env-file"
			switch {
			case own && eq:
			case own:
				k++
			case strings.Contains(n, "exclude") || strings.Contains(n, "ignore"):
				if !eq {
					k++
				}
			case eq:
				add(v)
			}
			continue
		}
		if len(a) > 1 && a[0] == '-' {
			if use.opts[a] {
				k++
				continue
			}
			// A cluster of single letters: the last takes the next word
			// (`-lf key`), the first its attached value (`-i~/.ssh/key`).
			if len(a) > 2 && a[1] != '-' && (use.opts["-"+a[len(a)-1:]] && !strings.Contains(a, "=")) {
				k++
				continue
			}
			if len(a) > 2 && use.opts[a[:2]] {
				continue
			}
			if n, v, eq := strings.Cut(a, "="); eq && !use.opts[n] {
				add(v)
				continue
			}
			// A single letter's value glued on (`-d@x`, `-Tx`, `-Ff=@x`),
			// read as the spaced form's next word is.
			if len(a) > 2 && a[1] != '-' {
				operand(a[2:])
			}
			continue
		}
		operand(a)
	}
	return out
}

// mountSource is the host path a container mount at args[k] names (-v
// src:dst[:opts] spaced, glued or after `=`, --volume, --mount
// type=bind,source=… or src=…, a volume's volume-opt=device=…), whether the mount is read-only (an `ro` or
// `readonly` option of -v, `readonly`, `ro`, `readonly=true` of --mount),
// how many more words it takes, and whether args[k] is a mount at all. A
// named volume names no path: "".
func mountSource(args []string, k int) (src string, ro bool, skip int, ok bool) {
	a := args[k]
	path := func(s string) string {
		if s == "" || !strings.ContainsAny(s[:1], "/.~$") {
			return ""
		}
		return s
	}
	volume := func(v string) (string, bool) {
		parts := strings.Split(v, ":")
		ro := false
		if len(parts) > 2 {
			for _, o := range strings.Split(parts[len(parts)-1], ",") {
				ro = ro || o == "ro" || o == "readonly"
			}
		}
		return path(parts[0]), ro
	}
	bind := func(v string) (string, bool) {
		src, dev, ro := "", "", false
		for _, kv := range strings.Split(v, ",") {
			n, val, eq := strings.Cut(kv, "=")
			switch {
			case n == "source" || n == "src":
				src = path(val)
			case n == "readonly" || n == "ro":
				ro = !eq || val == "true" || val == "1"
			case n == "volume-opt" && strings.HasPrefix(val, "device="):
				// A volume bound to a host folder mounts that folder (T293 B5).
				dev = path(strings.TrimPrefix(val, "device="))
			}
		}
		if dev != "" {
			return dev, ro
		}
		return src, ro
	}
	next := ""
	if k+1 < len(args) {
		next = args[k+1]
	}
	switch {
	case a == "-v" || a == "--volume":
		src, ro := volume(next)
		return src, ro, 1, true
	case strings.HasPrefix(a, "--volume="):
		src, ro := volume(a[len("--volume="):])
		return src, ro, 0, true
	case strings.HasPrefix(a, "-v") && len(a) > 2:
		src, ro := volume(strings.TrimPrefix(a[2:], "="))
		return src, ro, 0, true
	case a == "--mount":
		src, ro := bind(next)
		return src, ro, 1, true
	case strings.HasPrefix(a, "--mount="):
		src, ro := bind(a[len("--mount="):])
		return src, ro, 0, true
	}
	return "", false, 0, false
}

// handedReach is the credentials file the word w, read in dir, hands a
// program: a path that is there and is one (by its name or a link's,
// the line's own links followed) or lies in a home credentials folder, or
// a glob that expands to one (wordReach); "" for none. A word the guard
// cannot resolve is judged by its name only where the folder is unknown.
func handedReach(w, dir string, ctx *Ctx, vars map[string]string, st *State) string {
	if w == "" || strings.Contains(w, "…") || strings.ContainsAny(w, " \t\n") {
		return ""
	}
	for _, alt := range braces(w) {
		if alt != w {
			if hit := handedReach(alt, dir, ctx, vars, st); hit != "" {
				return hit
			}
			continue
		}
		if isGlob(w) {
			if hit := wordReach(w, dir, ctx, vars, false); hit != "" {
				return hit
			}
			continue
		}
		abs := pathOf(w, dir, ctx, vars)
		if abs == "" {
			if dir == "" && CredentialFile(w) {
				return w
			}
			continue
		}
		abs = followLinks(abs, st)
		if _, err := os.Stat(abs); err != nil {
			continue
		}
		if CredentialFile(abs) || CredentialFile(project.Realish(abs)) || HomeCredentialPath(abs, dir, false) {
			return w
		}
	}
	return ""
}
