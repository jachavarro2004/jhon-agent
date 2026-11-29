package sandbox

// What the bridge judges of a call before its tool runs (T286 S2): the
// line it would be on its own (BridgeLine), which the run's guards judge as
// the hook judges a line; and, by its own rule whatever the guards and the
// mode say, an argument that reaches a credentials file (S10). What the
// audit keeps of a call (BridgeAuditWords).

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/jachavarro2004/jhon-agent/engine/internal/guard"
	"github.com/jachavarro2004/jhon-agent/engine/internal/project"
)

// BridgeLine is call as the line of its own a shell would run: the tool's
// name and each argument, quoted where the shell would read it otherwise.
func BridgeLine(call BridgeCall) string {
	words := []string{call.Tool}
	for _, a := range call.Args {
		q, err := syntax.Quote(a, syntax.LangBash)
		if err != nil {
			q = shQuote(a)
		}
		words = append(words, q)
	}
	return strings.Join(words, " ")
}

// BridgeCredentialsReach is why one of call's arguments reaches a
// credentials file, "" when none does: a path (relative to the call's
// folder, ~ and $HOME for the home), the value after an option's =, or a
// file:// or fileb:// URL or an @file, that lies in a folder the sandbox
// hides as credentials (guard.HomeCredentialPath, moreCredentials), as
// written or where its links lead; or that names a credentials file
// (guard.CredentialFile). A folder is judged as a search is: one at or
// above a credentials folder reaches it. So does a path that is, as
// written or where its links lead, a file one of the cloud tools'
// variables of in, the run's, names (credentialFiles, T287: the files its
// sandbox hides); the folder that holds one does not, as the tool's
// sandbox shows that file empty. The tool's sandbox hides all of them
// anyway; this is the hard line of S10, a refusal in every mode.
func BridgeCredentialsReach(in Input, call BridgeCall) string {
	named := in.credentialFiles()
	for _, arg := range call.Args {
		for _, p := range argumentPaths(arg) {
			full := project.Resolve(call.Cwd, homeExpanded(p))
			fi, err := os.Stat(full)
			dir := err == nil && fi.IsDir()
			if guard.HomeCredentialPath(p, call.Cwd, dir) || hiddenCredential(full, dir) || guard.CredentialFile(p) || guard.CredentialFile(project.Realish(full)) {
				return "its argument " + strconv.Quote(arg) + " reaches " + full + ", which holds credentials, the owner's alone: no agent's call reads one, through the bridge or on a line of its own, in any mode; fix: leave that file out of the call; if the work needs a value from it, ask the owner"
			}
			if v := namedFile(in, named, full); v != "" {
				return "its argument " + strconv.Quote(arg) + " reaches " + full + ", the file " + v + " names, which holds credentials and the sandbox hides: the owner's alone, no call through the bridge reads it, in any mode; fix: leave that file out of the call; if the work needs a value from it, ask the owner"
			}
		}
	}
	return ""
}

// namedFile is the variable of named (credentialFiles) whose file full is,
// as written or where its links lead (in.Stat), "" when it is none.
func namedFile(in Input, named [][2]string, full string) string {
	real, dir, ok := in.Stat(full)
	for _, f := range named {
		if filepath.Clean(full) == filepath.Clean(f[1]) {
			return f[0]
		}
		if r, _, _ := in.Stat(f[1]); ok && !dir && real == r {
			return f[0]
		}
	}
	return ""
}

// argumentPaths are the paths arg may name: itself, or the value of an
// option given as --name=value; each without a file://, fileb:// or @
// in front. A URL of another scheme (s3://, https://) names no local file.
func argumentPaths(arg string) []string {
	p := arg
	if strings.HasPrefix(arg, "-") {
		_, v, ok := strings.Cut(arg, "=")
		if !ok {
			return nil
		}
		p = v
	}
	for _, prefix := range []string{"file://", "fileb://", "@"} {
		if rest, ok := strings.CutPrefix(p, prefix); ok {
			p = rest
			break
		}
	}
	if p == "" || strings.Contains(p, "://") {
		return nil
	}
	return []string{p}
}

// homeExpanded is p with a leading ~/ or $HOME/ as the home folder.
func homeExpanded(p string) string {
	home := project.Home()
	for _, h := range []string{"~/", "$HOME/", "${HOME}/"} {
		if rest, ok := strings.CutPrefix(p, h); ok {
			return filepath.Join(home, rest)
		}
	}
	if p == "~" || p == "$HOME" || p == "${HOME}" {
		return home
	}
	return p
}

// hiddenCredential is whether full, as written or where its links lead,
// lies in one of the credential paths the sandbox hides besides the
// guard's (moreCredentials), or is a folder that holds one (dir).
func hiddenCredential(full string, dir bool) bool {
	home := project.Realish(project.Home())
	for _, l := range []string{full, project.Realish(full)} {
		for _, rel := range moreCredentials {
			c := filepath.Join(home, rel)
			if project.Within(l, c) || dir && project.Within(c, l) {
				return true
			}
		}
	}
	return false
}

// BridgeAuditWords are what the audit keeps of a call's arguments: its
// subcommand (the words before the first option, two at most, as aws s3
// sync or cdk deploy) and the names of its options, never a value.
func BridgeAuditWords(args []string) []string {
	var out []string
	words := 0
	for i, a := range args {
		if strings.HasPrefix(a, "-") && a != "-" {
			name, _, _ := strings.Cut(a, "=")
			if name == "--" {
				break
			}
			out = append(out, name)
			continue
		}
		if words < 2 && !slices.ContainsFunc(args[:i], func(x string) bool { return strings.HasPrefix(x, "-") }) {
			out = append(out, a)
			words++
		}
	}
	return out
}
