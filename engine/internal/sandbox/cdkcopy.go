package sandbox

// The trusted cdk in the place of the project's own copy (T286 S5; the
// owner's choice D6, odd/tasks/phase2-guards.md L50: "Nota primero,
// sustitución después"). The project's copy of cdk (node_modules/aws-cdk,
// run through npx, npm, pnpm, yarn, bunx, a package.json script or a path)
// is a node program in a folder the sandbox can write: the project's code.
// Every spelling of it ends in node running the package's bin file
// (node_modules/aws-cdk/bin/cdk, through the #!/usr/bin/env node of
// node_modules/.bin/cdk, or pnpm's wrapper that runs node on it). So the
// run shows, for a line that runs the copy (ProjectCDKNote sees one) and
// whose bridge hands the owner's credentials, a shim over the trusted node
// (the first node on PATH, in a folder the sandbox cannot write): node
// asked to run a copy's bin hands the call to the bridge as `cdk <args>`,
// which runs the trusted cdk in the copy's place with every rule of S3-S4,
// as for cdk called by its name; anything else node is asked runs node.
//
// Nothing of the project's is changed or shadowed: a shim over the copy
// itself would be a mount point in node_modules, and an npm ci or an
// install in the same line could no longer remove it (EBUSY). A call the
// bridge would hand no credentials (the script's own keys, a profile
// sandbox.deploy_profiles does not list) is not taken: the bridge answers
// so, and the shim's bridge-call runs node on the copy itself, in the
// script's sandbox, as before S5.

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/guard"
)

// CopyPlaceRule is when Jhon runs the trusted cdk in the copy's place, as
// the line's note for the project's own cdk (ProjectCDKNote) says it.
const CopyPlaceRule = "Jhon runs it in the copy's place itself only for a call that node, from a folder the sandbox cannot write, starts, and that the bridge hands the owner's credentials (a profile sandbox.deploy_profiles lists, and no AWS credentials of the script's own)"

// copyBinSuffix is where a cdk package's bin file is, as npm, pnpm, yarn
// and bun lay out node_modules: the file node runs for the project's copy.
const copyBinSuffix = "/node_modules/aws-cdk/bin/cdk"

// NodeShim is node as a run that takes the copy's place shows it: the
// shim over the trusted node's real file (Real), and that node itself shown
// in the bridge's folder (Inner), which the shim runs for everything else.
type NodeShim struct {
	Real, Inner string
}

// NodeShimScript is the node shim: a shell script that, asked to run a
// file whose real path is a cdk package's bin in a node_modules folder
// (copyBinSuffix) and is not the trusted cdk's own (trustedCDK, its real
// path), as node's first argument, hands the call to the bridge (`<jhon>
// sandbox bridge-call --socket <socket> --copy <the bin's real path> --node
// <inner> -- cdk <the args after it>`); for anything else it runs inner,
// the trusted node, with its arguments as they are. A copy behind node's
// own options, a node the script picks, a node of the project's: none
// reaches it, and the copy runs as before (no credentials).
func NodeShimScript(jhon, socket, inner, trustedCDK string) string {
	trusted := ""
	if trustedCDK != "" {
		trusted = "\t" + shQuote(trustedCDK) + ") ;;\n"
	}
	return "#!/bin/sh\n" +
		"# Jhon's bridge (T286 S5): node for this run. A project's own copy of cdk\n" +
		"# that node is asked to run goes to the bridge; the rest runs node.\n" +
		"case ${1-} in\n*/cdk)\n" +
		"\tr=$(readlink -f -- \"$1\" 2>/dev/null) || r=\n" +
		"\tcase $r in\n" + trusted +
		"\t/*" + copyBinSuffix + ")\n" +
		"\t\tshift\n" +
		"\t\texec " + shQuote(jhon) + " sandbox bridge-call --socket " + shQuote(socket) + " --copy \"$r\" --node " + shQuote(inner) + " -- cdk \"$@\" ;;\n" +
		"\tesac ;;\nesac\n" +
		"exec " + shQuote(inner) + " \"$@\"\n"
}

// copyCallProblem is why the bridge does not take call as one in the
// copy's place, "" when it may: a cdk call, naming an absolute path to a
// cdk package's bin (copyBinSuffix), in a run that takes the copy's place
// (node is its node shim, nil for none).
func copyCallProblem(call BridgeCall, node *NodeShim) string {
	if node == nil || call.Tool != "cdk" || !filepath.IsAbs(call.Copy) || filepath.Clean(call.Copy) != call.Copy || !strings.HasSuffix(call.Copy, copyBinSuffix) {
		return "it names a copy of cdk this run does not run the trusted cdk in place of; fix: call cdk by its name"
	}
	return ""
}

// CopyRun is what the note says of the trusted cdk run in one copy's
// place: the trusted cdk's file (as found on PATH) and version, the copy's
// bin (its real path) and version, each "" when unknown, and how many calls.
type CopyRun struct {
	Trusted, TrustedVersion, Copy, CopyVersion string
	Calls                                      int
}

// said is r as the note says it: "the trusted cdk (<file>, aws-cdk <v>)
// ran in the place of the project's own copy (<copy>, aws-cdk <v'>), <n>
// calls, …"; the copy's version when it differs, "the same version" when
// it does not, nothing of a version that is not known.
func (r CopyRun) said() string {
	trusted := r.Trusted
	if r.TrustedVersion != "" {
		trusted += ", aws-cdk " + r.TrustedVersion
	}
	copy := r.Copy
	switch {
	case r.CopyVersion == "":
	case r.CopyVersion == r.TrustedVersion:
		copy += ", the same version"
	default:
		copy += ", aws-cdk " + r.CopyVersion
	}
	return "the trusted cdk (" + trusted + ") ran in the place of the project's own copy (" + copy + "), " + calls(r.Calls) + ", as cdk called by its name runs, through the bridge and its rules"
}

// cdkMismatch is what cdk prints when the cloud assembly the app made is
// newer than it reads (aws-cdk 2.1149.0, lib/index.js: VERSION_MISMATCH,
// in both its toolkit's and its CLI's message).
const cdkMismatch = "Cloud assembly schema version mismatch"

// mismatchLine is the one line said after cdk's own error when the trusted
// cdk run in r's copy's place cannot read the assembly the project's app
// made, with the fix.
func mismatchLine(r CopyRun) string {
	trusted := r.Trusted
	if r.TrustedVersion != "" {
		trusted += ", aws-cdk " + r.TrustedVersion
	}
	copy := ""
	if r.CopyVersion != "" {
		copy = " (aws-cdk " + r.CopyVersion + ")"
	}
	return "jhon sandbox: the trusted cdk (" + trusted + ") ran in the place of the project's own copy" + copy + " and cannot read the cloud assembly the project's app made (its error above): that takes a newer cdk; fix: the owner installs a newer cdk outside the project (npm install --global aws-cdk), then runs the line again"
}

// cdkVersionWord is a version as npm writes one.
var cdkVersionWord = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,9}){1,3}([-+][0-9A-Za-z.-]{1,32})?$`)

// cdkPackageVersion is the version of the cdk package whose bin file is
// bin (<package>/bin/cdk): its package.json's, read without blocking and
// within a limit (readBounded), when the package is named aws-cdk and the
// version is one (cdkVersionWord); "" otherwise, and for a package.json
// that is or leads to a credentials file, which is never read for a note.
func cdkPackageVersion(bin string) string {
	if !filepath.IsAbs(bin) {
		return ""
	}
	p := filepath.Join(filepath.Dir(filepath.Dir(bin)), "package.json")
	real, _, ok := Disk(p)
	if !ok || credentialPath(p) || credentialPath(real) {
		return ""
	}
	data, opened, _, problem := readBounded(p, copyFileLimit)
	if problem != "" || data == nil || credentialPath(opened) {
		return ""
	}
	var pkg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &pkg) != nil || pkg.Name != "aws-cdk" || !cdkVersionWord.MatchString(pkg.Version) {
		return ""
	}
	return pkg.Version
}

// credentialPath is whether p is a credentials file (S10), as the safety
// guard and the sandbox's hidden paths name them: never read for a note.
func credentialPath(p string) bool {
	return guard.CredentialFile(p) || guard.HomeCredentialPath(p, filepath.Dir(p), false) || hiddenCredential(p, false)
}

// ECRCall is whether call may publish image assets, and so log docker in
// to the account's ECR registry with a token from its credentials (L121):
// cdk deploy, watch and publish-assets; sam deploy, package and sync. The
// bridge cannot see whether the stack has image assets.
func ECRCall(call BridgeCall) bool {
	switch call.Tool {
	case "cdk":
		sub, _, problem := cdkRead(call.Args)
		return problem == "" && slices.Contains([]string{"deploy", "watch", "publish-assets"}, sub)
	case "sam":
		path, problem := samRead(call.Args)
		return problem == "" && len(path) > 0 && slices.Contains([]string{"deploy", "package", "sync"}, path[0])
	}
	return false
}

// ECRNote is the note's sentence for the brokered calls labels that may
// have logged docker in to ECR (ECRCall) with sandbox.docker on (L121, the
// owner's choice: "Dejarlo pasar y decirlo en la nota de la llamada").
func ECRNote(labels ...string) string {
	return "docker may now be logged in to ECR for 12 hours: with sandbox.docker on, " + joinAnd(labels) + " ran with the owner's credentials, and a deploy that publishes image assets logs docker in to the account's ECR registry with a 12-hour token kept in docker's own store (the bridge cannot see whether the stack has image assets); `docker logout <account>.dkr.ecr.<region>.amazonaws.com` ends it"
}

// runnerUnwrap is how the safety guard reads a package runner's line
// (engine/internal/guard's runners and runnerTarget, mirrored for the
// runners that run a node package's bin): options before a subcommand
// (globals take a value), the subcommand, options before the command
// (valued take a value; shell ones make a shell string, which is not
// unwrapped), then the command and its words.
type runnerUnwrap struct {
	globals, subs, valued, shell []string
}

var copyRunners = map[string]runnerUnwrap{
	"npx":  {valued: []string{"-p", "--package", "--cache", "--userconfig", "-w", "--workspace"}, shell: []string{"-c", "--call"}},
	"bunx": {valued: []string{"-p", "--package"}},
	"npm":  {globals: []string{"--prefix", "-w", "--workspace"}, subs: []string{"exec", "x"}, valued: []string{"--package", "-w", "--workspace"}, shell: []string{"-c", "--call"}},
	"pnpm": {globals: []string{"-C", "--dir", "--filter", "-F", "--workspace-dir", "--reporter", "--loglevel"}, subs: []string{"exec", "dlx"}, valued: []string{"--package", "--filter", "-F"}, shell: []string{"-c", "--shell-mode"}},
	"yarn": {globals: []string{"--cwd"}, subs: []string{"exec", "dlx"}, valued: []string{"-p", "--package"}},
	"bun":  {globals: []string{"--cwd"}, subs: []string{"x"}},
}

// runnerCommand is the command and its words a package runner's argv runs
// as the guard reads it (copyRunners), nil for none or a shell string.
func runnerCommand(argv []string) []string {
	r, ok := copyRunners[filepath.Base(argv[0])]
	if !ok || argv[0] != filepath.Base(argv[0]) {
		return nil
	}
	args, k := argv[1:], 0
	if r.subs != nil {
		for k < len(args) && strings.HasPrefix(args[k], "-") {
			if slices.Contains(r.globals, args[k]) {
				k += 2
			} else {
				k++
			}
		}
		if k >= len(args) || !slices.Contains(r.subs, args[k]) {
			return nil
		}
		k++
	}
	for k < len(args) && strings.HasPrefix(args[k], "-") {
		a := args[k]
		if a == "--" {
			k++
			break
		}
		n, _, attached := strings.Cut(a, "=")
		if slices.Contains(r.shell, n) {
			return nil
		}
		if slices.Contains(r.valued, n) && !attached {
			k += 2
		} else {
			k++
		}
	}
	if k >= len(args) {
		return nil
	}
	return args[k:]
}
