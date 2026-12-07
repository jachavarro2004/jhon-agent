package cli

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// masked is files with every Shown line through maskSecrets.
func masked(files []hookFile) []hookFile {
	for i := range files {
		if files[i].unmasked {
			shown := make([]string, len(files[i].Shown))
			for j, l := range files[i].Shown {
				shown[j] = maskSecrets(l)
			}
			files[i].Shown, files[i].unmasked = shown, false
		}
	}
	return files
}

var plainKey = regexp.MustCompile(`^[A-Za-z0-9_$-]+$`)

// secretKey is a key whose value the question never shows; env and
// headers hide every value under them.
var secretKey = regexp.MustCompile(`(?i)(token|secret|passw(or)?d|api[_-]?key|authorization|bearer|credential|cookie)`)

// flatten writes v's leaves as `path = value` lines, the keys sorted: real
// with every value, shown with the hidden ones as `…` and the rest through
// maskSecrets; leaf sees every string leaf. In an array, the value after a
// flag that names a secret (`--api-key`, `-u`) is hidden.
func flatten(v any, path string, hidden bool, real, shown *[]string, leaf func(path, value string)) {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			*real, *shown = append(*real, path+" = {}"), append(*shown, path+" = {}")
			return
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := k
			if !plainKey.MatchString(k) {
				q, _ := json.Marshal(k)
				p = "[" + string(q) + "]"
			} else if path != "" {
				p = "." + k
			}
			h := hidden || strings.EqualFold(k, "env") || strings.EqualFold(k, "headers") || secretKey.MatchString(k)
			flatten(x[k], path+p, h, real, shown, leaf)
		}
	case []any:
		if len(x) == 0 {
			*real, *shown = append(*real, path+" = []"), append(*shown, path+" = []")
			return
		}
		next := false
		for i, e := range x {
			flatten(e, path+"["+strconv.Itoa(i)+"]", hidden || next, real, shown, leaf)
			s, ok := e.(string)
			next = ok && secretFlag(s)
		}
	default:
		encode := func(x any) string {
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(x)
			return strings.TrimSuffix(buf.String(), "\n")
		}
		*real = append(*real, path+" = "+encode(x))
		s, isString := x.(string)
		if isString {
			leaf(path, s)
		}
		switch {
		case hidden:
			*shown = append(*shown, path+" = …")
		case isString:
			*shown = append(*shown, path+" = "+encode(maskSecrets(s)))
		default:
			*shown = append(*shown, path+" = "+encode(x))
		}
	}
}

// secretName is whether a flag's or a variable's name names a secret: one
// of its words (split at - and _) is key, token, pat, password, secret, …,
// or holds token, secret or passw (GH_PAT, GITHUB_TOKEN, API_KEY,
// AWS_SECRET_ACCESS_KEY, PGPASSWORD, --api-key, --client-secret).
func secretName(name string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == '-' || r == '_' }) {
		switch {
		case slices.Contains([]string{"key", "apikey", "pat", "pass", "auth", "bearer", "credential", "credentials", "cookie"}, w),
			strings.Contains(w, "token"), strings.Contains(w, "secret"), strings.Contains(w, "passw"):
			return true
		}
	}
	return false
}

// secretFlag is whether an argument is a flag whose next argument is a
// secret: a flag that names one, or curl's -u/--user.
func secretFlag(a string) bool {
	if a == "-u" || a == "--user" {
		return true
	}
	name, ok := strings.CutPrefix(a, "-")
	return ok && !strings.Contains(name, "=") && secretName(strings.TrimPrefix(name, "-"))
}

var (
	urlAny        = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>]+`)
	urlUserinfo   = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*://)[^/\s@?#]+@`)
	urlQueryValue = regexp.MustCompile(`([?&;][^=&#;\s]+=)[^&#;\s]*`)
	authorization = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*)[^"'\n]+`)
	authScheme    = regexp.MustCompile(`(?i)\b(bearer|basic)(\s+)[^\s"']+`)
	curlUser      = regexp.MustCompile(`(^|\s)(-u|--user)(\s+|=)?([^\s:"']*):("[^"]*"|'[^']*'|[^\s"']+)`)
	flagValue     = regexp.MustCompile(`(^|[\s"'])(--?[A-Za-z][A-Za-z0-9_-]*)(=|\s+)("[^"]*"|'[^']*'|[^\s"']+)`)
	assignment    = regexp.MustCompile(`(^|[\s"';&|(])([A-Za-z_][A-Za-z0-9_]*)=("[^"]*"|'[^']*'|[^\s"';&|)]+)`)
	secretValue   = regexp.MustCompile(`(?i)((?:token|secret|passw(?:or)?d|api[_-]?key|authorization|credential|cookie)[A-Za-z0-9_]*["']?\s*[:=]\s*)[^\s"']+`)
)

// maskSecrets is a value or a line as the question shows it: in a url its
// userinfo and every query value, an Authorization header, a Bearer or
// Basic credential, curl's -u password, the value of a flag (`--token x`,
// `--api-key=x`) or a variable (`GH_PAT=x`) whose name names a secret, and
// a value set to a secret-named key, all `…`.
func maskSecrets(s string) string {
	s = urlAny.ReplaceAllStringFunc(s, func(u string) string {
		return urlQueryValue.ReplaceAllString(urlUserinfo.ReplaceAllString(u, "${1}…@"), "${1}…")
	})
	s = authorization.ReplaceAllString(s, "${1}…")
	s = authScheme.ReplaceAllString(s, "${1}${2}…")
	s = curlUser.ReplaceAllString(s, "${1}${2}${3}${4}:…")
	s = replaceGroups(flagValue, s, func(g []string) string {
		if secretName(strings.TrimLeft(g[2], "-")) {
			return g[1] + g[2] + g[3] + "…"
		}
		return g[0]
	})
	s = replaceGroups(assignment, s, func(g []string) string {
		if secretName(g[2]) {
			return g[1] + g[2] + "=…"
		}
		return g[0]
	})
	return secretValue.ReplaceAllString(s, "${1}…")
}

// replaceGroups replaces each match of re in s with f of its groups.
func replaceGroups(re *regexp.Regexp, s string, f func(groups []string) string) string {
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		g := make([]string, len(m)/2)
		for i := range g {
			if m[2*i] >= 0 {
				g[i] = s[m[2*i]:m[2*i+1]]
			}
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(f(g))
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}
