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
// (trustedNode: the first node on PATH, in a folder the sandbox cannot
// write, a program really named node, not a dispatcher shim): node
// asked to run a copy's bin hands the call to the bridge as `cdk <args>`,
// which runs the trusted cdk in the copy's place with every rule of S3-S4,
// as for cdk called by its name; anything else node is asked runs node.
//
// Nothing of the project's is changed or shadowed: a shim over the copy
// itself would be a mount point in node_modules, and an npm ci or an
// install in the same line could no longer remove it (EBUSY). A call the
// bridge would hand none of the owner's credentials (the script's own
// keys, a profile sandbox.deploy_profiles does not list) is not taken: the
// bridge answers so, and the shim's bridge-call runs node on the copy
// itself, in the script's sandbox, as before S5. The line's note then says
// which calls ran the copy (Bridge.EndNote, L136 B2).

import (
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/boundedfile"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/guard"
)

// CopyPlaceRule is when Jhon runs the trusted cdk in the copy's place, as
// the line's note for the project's own cdk (ProjectCDKNote) says it.
const CopyPlaceRule = "Jhon runs it in the copy's place itself only for a call that node starts (the first node on PATH, a program installed outside the project, not a shim that picks the node to run, as mise's, volta's or asdf's do) and that the bridge hands the owner's credentials (a profile sandbox.deploy_profiles lists, and no AWS credentials of the script's own)"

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
// it does not, nothing of a version that is not known. A copy the bridge
// could not place in the run's project (placeCopy: Copy "") is not named.
func (r CopyRun) said() string {
	trusted := r.Trusted
	if r.TrustedVersion != "" {
		trusted += ", aws-cdk " + r.TrustedVersion
	}
	if r.Copy == "" {
		return "the trusted cdk (" + trusted + ") ran in the place of a copy of cdk that is not a file of the run's project (so not named here), " + calls(r.Calls) + ", as cdk called by its name runs, through the bridge and its rules"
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

// placeCopy is copy, the bin a call in a copy's place names, when it is a
// file of one of roots (the run's project roots) at that very path, no
// link on its way (the node shim sends the bin's real path); "" otherwise:
// a path a script hands the bridge by itself, elsewhere or not there, is
// never the note's text (T286 S5's round, L136).
func placeCopy(copy string, roots []string) string {
	real, dir, ok := Disk(copy)
	if !ok || dir || real != copy || !slices.ContainsFunc(roots, func(r string) bool { return filepath.IsAbs(r) && project.Within(copy, r) }) {
		return ""
	}
	return copy
}

// cdkPackageVersion is the version of the cdk package whose bin file is
// bin (<package>/bin/cdk): its package.json's, read without blocking and
// within a limit (readBounded), when the file opened is the package
// folder's own (no link out of it, L136), the package is named aws-cdk
// and the version is one (cdkVersionWord); "" otherwise (unknown), and
// for a package.json that is or leads to a credentials file, which is
// never read for a note.
func cdkPackageVersion(bin string) string {
	if !filepath.IsAbs(bin) {
		return ""
	}
	pkgDir := filepath.Dir(filepath.Dir(bin))
	p := filepath.Join(pkgDir, "package.json")
	folder, isDir, ok := Disk(pkgDir)
	real, _, ok2 := Disk(p)
	if !ok || !isDir || !ok2 || real != filepath.Join(folder, "package.json") || credentialPath(p) || credentialPath(real) {
		return ""
	}
	data, opened, _, problem := readBounded(p, copyFileLimit)
	if problem != "" || data == nil || opened != real || credentialPath(opened) {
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

// ECRCall is the label of call ("cdk deploy", "sam sync") when it may
// publish image assets, and so log docker in to the account's ECR registry
// with a token from its credentials (L121): cdk deploy, watch and
// publish-assets; sam deploy, package and sync; "" for any other. The
// subcommand is S4's readers' (cdkRead, samRead), past the tool's global
// options (`cdk --profile p deploy` is cdk deploy). The bridge cannot see
// whether the stack has image assets.
func ECRCall(call BridgeCall) string {
	switch call.Tool {
	case "cdk":
		if sub, _, problem := cdkRead(call.Args); problem == "" && slices.Contains([]string{"deploy", "watch", "publish-assets"}, sub) {
			return "cdk " + sub
		}
	case "sam":
		if path, problem := samRead(call.Args); problem == "" && len(path) > 0 && slices.Contains([]string{"deploy", "package", "sync"}, path[0]) {
			return "sam " + path[0]
		}
	}
	return ""
}

// ECRNote is the note's sentence for the brokered calls labels that may
// have logged docker in to ECR (ECRCall) with sandbox.docker on (L121, the
// owner's choice: "Dejarlo pasar y decirlo en la nota de la llamada").
func ECRNote(labels ...string) string {
	return "docker may now be logged in to ECR for 12 hours: with sandbox.docker on, " + joinAnd(labels) + " ran with the owner's credentials, and a deploy that publishes image assets logs docker in to the account's ECR registry with a 12-hour token kept in docker's own store (the bridge cannot see whether the stack has image assets); `docker logout <account>.dkr.ecr.<region>.amazonaws.com` ends it"
}

// nodeFix is the fix when the first node on PATH is none Jhon shows its
// shim over.
const nodeFix = "fix: put a real node, installed outside the project, first on PATH (with mise, the folder `mise activate` puts there, not its shims folder)"

// trustedNode is the real file of the first node on in's PATH when Jhon
// may show its shim over it (Bridge.Substitute): a file no sandboxed
// command may write (trustedFile), really named node, and a program file,
// not a script (no #!): a dispatcher that picks the node to run (mise's,
// volta's, asdf's shims) is never shadowed. Else why not, with the fix
// (nodeFix), "" when there is no node on PATH or PATH has a relative
// folder.
func trustedNode(h Host, in Input) (real, why string) {
	if slices.ContainsFunc(in.Path, func(d string) bool { return !filepath.IsAbs(d) }) {
		return "", ""
	}
	file, _ := onPath(h, in, "node")
	if file == "" {
		return "", ""
	}
	if !trustedFile(in, writable(in), file) {
		return "", "the first node on PATH (" + file + ") is in a folder the sandbox can write, so Jhon shows no shim over it; " + nodeFix
	}
	real, _, ok := in.Stat(file)
	if !ok || !filepath.IsAbs(real) || filepath.Base(real) != "node" || !programFile(real) {
		return "", "the first node on PATH (" + file + ") is a shim that picks the node to run (" + real + "), not node itself, so Jhon shows no shim over it; " + nodeFix
	}
	return real, ""
}

// programFile is whether p is a regular file whose first bytes are no #!
// (a program the kernel loads, not a script an interpreter reads), read
// without blocking.
func programFile(p string) bool {
	f, _, problem := openBounded(p, boundedfile.NoSizeLimit)
	if f == nil || problem != "" {
		return false
	}
	defer f.Close()
	head := make([]byte, 2)
	n, _ := io.ReadFull(f, head)
	return n == 2 && string(head) != "#!"
}

// CopyUntaken is a spelling of the project's own cdk the line runs (as
// ProjectCDK reads it) that the node shim cannot take, or may not, and why:
// Maybe for a runner that may start its own node.
type CopyUntaken struct {
	Spelling, Why string
	Maybe         bool
}

// said is u as the note says it beside the trusted cdk's run (L136 B2).
func (u CopyUntaken) said() string {
	if u.Maybe {
		return "the line runs the project's own cdk (" + u.Spelling + ") too, which the trusted cdk may not take (" + u.Why + "): where it does not, that call runs the copy, in the sandbox, as the project's code, with none of the owner's credentials"
	}
	return "the line runs the project's own cdk (" + u.Spelling + ") too, which the trusted cdk does not take (" + u.Why + "): that call runs the copy, in the sandbox, as the project's code, with none of the owner's credentials"
}

// fellBackSaid is what the note says of a call in a copy's place the
// bridge did not take (label, why), beside the trusted cdk's run.
func fellBackSaid(label, why string) string {
	return "the line runs the project's own cdk (" + label + ") too, which the bridge did not take (" + why + "): that call ran the copy, in the sandbox, as the project's code, with none of the owner's credentials"
}

// unknownCdkSaid is how T285's deploy note says it cannot tell which cdk
// runs; beside a call the trusted cdk took in the copy's place it is not
// said (L136).
const unknownCdkSaid = ", not by its name, so which cdk runs is not known"
