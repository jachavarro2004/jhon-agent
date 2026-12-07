package guard

import (
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The file tools' reading of credentials (secrets-guard) and the home
// directories the sandbox hides (ProtectedHome). A template of one
// (`.env.example`) holds none, and is read and edited like any file. A shell
// command is read for them where it writes or deletes one, and where a
// listed reader's operand reaches one (credentialReads, T271, S10).

var (
	// credentialName is a file name that holds credentials: an env file
	// (`.env`, `.env.production`, `.envrc`), a private key or keystore, or a
	// credentials file.
	credentialName = lazyregexp.New(`(?i)^(?:\.env(?:\..+)?|\.envrc|id_(?:rsa|dsa|ecdsa|ed25519)|.+\.(?:pem|key|p12|pfx|jks|keystore)|credentials(?:\.json)?|\.netrc|\.pgpass|\.pypirc)$`)
	// templateWords are the name parts that make a file a template, which
	// holds placeholders and no credentials: `.env.example`, `.env.local.sample`.
	templateWords = []string{"example", "examples", "sample", "template", "tpl", "dist", "defaults", "schema"}
	// credentialSamples are the names a glob is tried against.
	credentialSamples = []string{".env", ".env.local", ".env.production", "id_rsa", "server.key", "cert.pem", "credentials.json"}
	// globLiteral is a glob's wildcards and classes, which name no part of a file.
	globLiteral = lazyregexp.New(`\[[^\]]*\]|[*?]`)
	// globLead is what a glob word carries before its pattern: a git
	// pathspec's magic (`:(top,glob)`, `:/`, `:!`), or an `@` of a file of names.
	globLead = lazyregexp.New(`^(?::(?:\([^)]*\)|[/!^]*:?)|@)`)
)

// CredentialFile is whether the file p names holds credentials: its name
// is one credentialName reads and no part of it marks a template.
func CredentialFile(p string) bool {
	base := filepath.Base(p)
	if !credentialName.MatchString(base) {
		return false
	}
	parts := strings.Split(strings.ToLower(base), ".")
	return !slices.ContainsFunc(parts, func(x string) bool { return slices.Contains(templateWords, x) })
}

// CredentialGlob is whether a glob pattern's last part can match a file
// that holds credentials, by its name alone and ignoring case (`:(icase)`,
// find -iname).
func CredentialGlob(pattern string) bool {
	base := strings.ToLower(filepath.Base(globLead.ReplaceAllString(pattern, "")))
	// A glob names a credentials file only by part of its name: `.env*` or
	// `*.key` does, and `*` or `dist/*` does not.
	if !strings.ContainsAny(base, "*?[") || len(globLiteral.ReplaceAllString(base, "")) < 3 {
		return false
	}
	return slices.ContainsFunc(credentialSamples, func(s string) bool {
		ok, err := path.Match(base, s)
		return err == nil && ok && CredentialFile(s)
	})
}

// extensionGlob is whether a credentials glob names a credentials file only
// by its extension: every sample it matches is a name with a stem and an
// extension (credentials.json), and the glob matches any name with that
// extension too (data.json), which holds none (T87b, L630-L631). `*.json` is
// one; `.env*`, `*.pem`, `id_*` and `cred*.json` name one by name. A glob
// with pathspec magic is never one.
func extensionGlob(pattern string) bool {
	if globLead.MatchString(pattern) || !CredentialGlob(pattern) || CredentialFile(pattern) {
		return false
	}
	base := strings.ToLower(filepath.Base(pattern))
	for _, s := range credentialSamples {
		if ok, err := path.Match(base, s); err != nil || !ok || !CredentialFile(s) {
			continue
		}
		if strings.HasPrefix(s, ".") || path.Ext(s) == "" {
			return false
		}
		probe := "data" + path.Ext(s)
		if ok, _ := path.Match(base, probe); !ok || CredentialFile(probe) {
			return false
		}
	}
	return true
}

// credentialHomes are the home directories that hold credentials under any
// name: an extension glob in one, or above one, is refused. They are the
// credential half of protectedHome plus gcloud's: Jhon's own install
// (.config/jhon, .local/share/jhon, .local/bin/jhon) is write-protected,
// not secret, and its prose is read by every session (L641).
var credentialHomes = append(slices.DeleteFunc(slices.Clone(protectedHome), func(p string) bool {
	return p == ".config/jhon" || strings.HasPrefix(p, ".local/")
}), ".config/gcloud")

// homeCredentialGlob is whether glob, run from dir, can expand into a home
// credentials directory (credentialHomes) or name one: its leading `~`,
// `$HOME` or `${HOME}`, or its absolute or dir-relative path, puts it under
// home, and its parts match a credentials directory's as the shell would (a
// leading dot only by a dot; `**` by anything). Those directories hold
// credentials under any name, so even `*` there reads one (T87c, L636).
func homeCredentialGlob(glob, dir, home string) bool {
	if home == "" || !isGlob(glob) {
		return false
	}
	var full string
	switch {
	case glob == "~":
		full = home
	case strings.HasPrefix(glob, "~/"):
		full = filepath.Join(home, glob[2:])
	case strings.HasPrefix(glob, "$HOME/"):
		full = filepath.Join(home, glob[len("$HOME/"):])
	case strings.HasPrefix(glob, "${HOME}/"):
		full = filepath.Join(home, glob[len("${HOME}/"):])
	case filepath.IsAbs(glob):
		full = filepath.Clean(glob)
	case dir != "" && !strings.HasPrefix(glob, "~") && !strings.HasPrefix(glob, "$"):
		full = filepath.Join(dir, glob)
	case varCredentialGlob(glob):
		return true
	default:
		return false
	}
	rel, err := filepath.Rel(home, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, r := range credentialHomes {
		if homePartsMatch(parts, strings.Split(r, "/")) {
			return true
		}
	}
	return false
}

// varCredentialGlob is whether glob starts with a variable other than
// HOME (`$H`, `${X}`, `"$D"`) whose path then names a home credentials
// directory by its name sequence, at any depth: the variable may hold HOME
// or a directory above it (T87d, L637).
func varCredentialGlob(glob string) bool {
	g := strings.NewReplacer(`"`, "", `'`, "").Replace(glob)
	if !strings.HasPrefix(g, "$") {
		return false
	}
	rest := g[1:]
	if strings.HasPrefix(rest, "{") {
		end := strings.IndexByte(rest, '}')
		if end < 0 {
			return false
		}
		rest = rest[end+1:]
	} else {
		rest = strings.TrimLeftFunc(rest, func(r rune) bool {
			return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		})
	}
	if !strings.HasPrefix(rest, "/") {
		return false
	}
	parts := strings.Split(strings.Trim(path.Clean(rest), "/"), "/")
	for off := range parts {
		for _, r := range credentialHomes {
			if homePartsMatch(parts[off:], strings.Split(r, "/")) {
				return true
			}
		}
	}
	return false
}

// HomeCredentialPath is whether a tool's path, from cwd, is in a home
// credentials directory (credentialHomes), through symlinks; when the tool
// searches recursively (Grep, Glob), also whether it is at or above one —
// home itself included — since the search descends into it whatever its
// glob or type filter (T87d, L637). An empty path is cwd for a recursive
// search. A `~user` or other unresolved variable path keeps today's reading.
func HomeCredentialPath(p, cwd string, recursive bool) bool {
	home := project.Home()
	if home == "" || (p == "" && !recursive) {
		return false
	}
	var full string
	switch {
	case p == "":
		full = cwd
	case p == "~" || p == "$HOME" || p == "${HOME}":
		full = home
	case strings.HasPrefix(p, "~/"):
		full = filepath.Join(home, p[2:])
	case strings.HasPrefix(p, "$HOME/"):
		full = filepath.Join(home, p[len("$HOME/"):])
	case strings.HasPrefix(p, "${HOME}/"):
		full = filepath.Join(home, p[len("${HOME}/"):])
	case strings.HasPrefix(p, "~") || strings.ContainsAny(p, "$`"):
		return false
	default:
		full = project.Resolve(cwd, p)
	}
	if full == "" {
		return false
	}
	for _, l := range []string{full, project.Realish(full)} {
		for _, r := range credentialHomes {
			for _, d := range []string{filepath.Join(home, r), project.Realish(filepath.Join(home, r))} {
				if project.Within(l, d) || (recursive && project.Within(d, l)) {
					return true
				}
			}
		}
	}
	return false
}

// homePartsMatch is whether glob parts can name the credentials directory
// parts dir, or a path under or above it on its way.
func homePartsMatch(parts, dir []string) bool {
	for i := 0; i < len(parts) && i < len(dir); i++ {
		g, d := parts[i], dir[i]
		if g == "**" {
			return true
		}
		if ok, err := path.Match(g, d); err != nil || !ok || (strings.HasPrefix(d, ".") && !strings.HasPrefix(g, ".")) {
			return false
		}
	}
	return true
}

// extensionGlobRefused is whether an extension glob, expanded from cwd,
// can reach a credentials file: it is not plain (a `~`, `$`, brace, or
// pathspec magic the guard cannot resolve), its directory is in or above a
// home credentials directory, or a walk of its directory at any depth meets
// a credentials file or cannot finish (credential_walk.go).
func extensionGlobRefused(glob, cwd, home string) bool {
	if cwd == "" || home == "" || !plainGlob.MatchString(glob) {
		return true
	}
	start, rel := cwd, glob
	if strings.HasPrefix(glob, "/") {
		start, rel = "/", strings.TrimLeft(glob, "/")
	}
	lit, globbed := start, false
	for _, seg := range strings.Split(rel, "/") {
		switch {
		case globbed && seg == "..":
			return true // the walk reads names below, never above
		case isGlob(seg):
			globbed = true
		case !globbed:
			lit = filepath.Join(lit, seg)
		}
	}
	if !globbed {
		return true
	}
	for _, l := range []string{lit, project.Realish(lit)} {
		for _, r := range credentialHomes {
			d := filepath.Join(home, r)
			if project.Within(l, d) || project.Within(d, l) {
				return true
			}
		}
	}
	found, ok := globReachesFrom(start, rel)
	return found || !ok
}

// CredentialsWhy is the refusal of touching a credentials file; a glob is
// named as the pattern it is.
func CredentialsWhy(name string) string {
	what := name + " holds credentials"
	if isGlob(name) {
		what = "`" + name + "` matches a credentials file"
	}
	return what + ", which the owner handles: no agent reads, edits, or deletes it. " +
		"Use a template such as .env.example for the expected fields; ask the owner to configure the credential without sharing its value"
}
