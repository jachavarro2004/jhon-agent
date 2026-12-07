package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/entry/hook"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"
	"github.com/jachavarro2004/jhon-agent/engine/internal/safety/sandbox"
	"github.com/jachavarro2004/jhon-agent/engine/internal/workflow/workspace"
)

// `jhon sandbox` (T128a, odd/proposals/t128-sandbox.md sections 3-5): the OS
// sandbox a model-chosen command runs in.
//
//	jhon sandbox run [--profile work] [--project <folder> | --no-project] [--also-write <folder>]... -- <program> [args...]
//	jhon sandbox status [--json] [--project <folder>]
//	jhon sandbox profile -- <command>
//
// run runs the program under bubblewrap with the program's stdin, stdout,
// stderr, exit code and signals: on a terminal it replaces this process
// with bubblewrap; for a runtime, whose output is a pipe, it runs
// bubblewrap as its child (sandboxSupervised), so it can end a failure on a
// read-only path with the stop note and record a jhon.sandbox event (T128g,
// L1303 G3, G4). It starts no other program, git included, and takes
// bubblewrap only from a PATH folder a sandboxed command cannot write
// (L888). It always sandboxes: where the sandbox cannot run it runs
// nothing, says why and the fix on one line, and exits 126. The one
// exception is the runtimes' --profile unsandboxed, which runs `<shell> -c
// <line>` with no sandbox only when the line is a git or gh network line,
// or a docker one (T128h) or one of the owner's sandbox.deploy_tools, of
// trusted programs (sandbox.RunsOutside), and anything else with the work
// profile; a work run that fails and holds git over SSH or gh ends with a
// note that they run outside the sandbox only on a line of their own
// (sandbox.DeliveryNote, T181), and a work run that holds one of
// sandbox.deploy_tools, failed or not, with the same note for those tools
// (sandbox.DeployNote, T217). The delivery profile is gone (L1503). sandbox.mode in the settings is for the callers (the shell, the
// hook), which read it through status: the setting, whether the sandbox
// can run here, and why not. profile prints how a command line runs
// (sandbox.ProfileFor, T128g): `unsandboxed` or `work`; the pi shell asks
// it for each line, and Claude Code's wrap calls the same function.
func init() {
	register("sandbox", runSandbox)
	hook.SandboxInput = sandboxInputAt
	// sync and pack build jhon with Go caches no sandboxed command of the
	// folder they run in may change (T250 A8).
	release.MayChange = func(path string) bool { return sandboxInput("").MayChange(path) }
	// One fence for every folder the sandbox may be opened on (T273b): the
	// guards' working set and `jhon settings set` ask the sandbox's own.
	workspace.Fence = fence
	settings.FolderFence = fence
	// And for the folder an outside-write always names (T274a).
	grant.AlwaysFence = fence
}

// fenceIn is the sandbox the fence judges a folder in, built once per
// process: the machine with no project (sandbox.Here) and what the
// settings and the integrations add, as for a run.
var fenceIn = sync.OnceValue(func() sandbox.Input { return sandboxInputOf(sandbox.Here()) })

// fence is why the sandbox does not open folder (sandbox.OpenProblem).
func fence(folder string) string { return sandbox.OpenProblem(fenceIn(), folder) }

const sandboxUsage = `usage: jhon sandbox run [--profile work] [--project <folder> | --no-project] [--also-write <folder>]... -- <program> [args...]
       jhon sandbox status [--json] [--project <folder>]
`

// sandboxProfileUsage is the usage of `jhon sandbox profile`, the runtimes'
// question rather than the owner's: the usage above leaves it out, as it
// leaves out run's --profile unsandboxed.
const sandboxProfileUsage = "usage: jhon sandbox profile [--project <folder>] -- <command>\n"

func sandboxUsageError(msg string) (int, error) {
	fmt.Fprintf(wordsErr, "jhon sandbox: %s\n\n%s", msg, sandboxUsage)
	return 2, nil
}

// sandboxRefused is the exit code of a run the sandbox could not start: a
// shell's "cannot execute".
const sandboxRefused = 126

func runSandbox(argv []string) (int, error) {
	if len(argv) == 0 {
		return sandboxUsageError("run or status is needed")
	}
	switch argv[0] {
	case "run":
		return sandboxRun(argv[1:])
	case "profile":
		pinned, rest := "", argv[1:]
		if len(rest) == 4 && rest[0] == "--project" {
			var ok bool
			if pinned, ok = sandbox.ProjectFolder(rest[1]); !ok {
				fmt.Fprintf(wordsErr, "jhon sandbox: %s%s\n\n%s", sandboxProjectRefused, rest[1], sandboxProfileUsage)
				return 2, nil
			}
			rest = rest[2:]
		}
		if len(rest) != 2 || rest[0] != "--" {
			fmt.Fprintf(wordsErr, "jhon sandbox: profile takes one command line after --\n\n%s", sandboxProfileUsage)
			return 2, nil
		}
		in := sandboxInput(pinned)
		fmt.Println(sandbox.ProfileIn(in, rest[1]))
		return 0, nil
	case "status":
		asJSON, pinned := false, ""
		for i := 1; i < len(argv); i++ {
			if argv[i] == "--json" {
				asJSON = true
				continue
			}
			value, ok := strings.CutPrefix(argv[i], "--project=")
			if !ok {
				if argv[i] != "--project" || i+1 >= len(argv) {
					return sandboxUsageError("unknown status option: " + argv[i])
				}
				i++
				value = argv[i]
			}
			if pinned, ok = sandbox.ProjectFolder(value); !ok {
				return sandboxUsageError(sandboxProjectRefused + value)
			}
		}
		return sandboxStatus(asJSON, pinned)
	}
	return sandboxUsageError("unknown subcommand: " + argv[0])
}

// sandboxProjectRefused is the usage error of a --project that names no
// folder a project may be; the value follows it.
const sandboxProjectRefused = "--project takes an absolute folder that exists and is not /, the home folder or one above it: "

// sandboxRun is `jhon sandbox run`. --project pins the project: the
// runtimes pass the root they resolved when the session started, so a
// command that removed the project's `.git` entry does not widen the next
// start to an enclosing repository; without it the project is found by
// walking up from the working directory. --no-project pins none (T273): a
// session in no git repository runs its commands with the machine
// read-only as always and only the scratch roots, the caches and
// sandbox.allow_write writable, whatever repository a command starts in;
// it runs the work profile only.
func sandboxRun(argv []string) (int, error) {
	// The run, and through bubblewrap the line, ends with the process that
	// started it (T273): a stopped pi child leaves no line running.
	sandbox.EndWithParent()
	profile, pinned, pinnedAs := sandbox.Work, "", ""
	noProject := false
	// The folders this one run opens (T273b): the hook's, never the
	// command's, which comes after `--`.
	var alsoWrite []string
	i := 0
	for ; i < len(argv) && argv[i] != "--"; i++ {
		if argv[i] == "--no-project" {
			noProject = true
			continue
		}
		name, value, ok := strings.Cut(argv[i], "=")
		if !ok {
			if i+1 >= len(argv) {
				return sandboxUsageError("run takes a program after --")
			}
			i++
			value = argv[i]
		}
		switch name {
		case "--profile":
			if value != sandbox.Work && value != sandbox.Unsandboxed {
				return sandboxUsageError("unknown profile: " + value + " (accepted: " + sandbox.Work + ")")
			}
			profile = value
		case "--project":
			if pinned, ok = sandbox.ProjectFolder(value); !ok {
				return sandboxUsageError(sandboxProjectRefused + value)
			}
			pinnedAs = value
		case "--also-write":
			if !filepath.IsAbs(value) {
				return sandboxUsageError("--also-write takes an absolute folder: " + value)
			}
			alsoWrite = append(alsoWrite, filepath.Clean(value))
		default:
			return sandboxUsageError("run takes a program after --")
		}
	}
	if i+1 >= len(argv) {
		return sandboxUsageError("run takes a program after --")
	}
	if noProject && (pinnedAs != "" || profile != sandbox.Work) {
		return sandboxUsageError("--no-project runs the work profile with no project, so it takes no --project and no other profile")
	}
	// A command inside the sandbox never opens more of it (T273b): its own
	// run would bind only what is already read-only there, and the kernel
	// keeps an inherited read-only mount read-only.
	if len(alsoWrite) > 0 && sandbox.Inside() {
		fmt.Fprintf(wordsErr, "jhon sandbox: --also-write is refused inside Jhon's sandbox (%s=1): a sandboxed command never opens more of it, so nothing was run; fix: write inside the folders this sandbox opens, or to scratch ($TMPDIR)\n", sandbox.InsideVariable)
		return sandboxRefused, nil
	}
	// input is the sandbox of the run: in the pinned project, or in none.
	input := func() sandbox.Input {
		in := sandboxInput(pinned)
		if noProject {
			in = sandboxInputOf(sandbox.NoProject(sandbox.Current(cwd(), "")))
		}
		in.AlsoWrite = alsoWrite
		// On a terminal the run replaces itself with bubblewrap and could
		// not remove a mount point it made in a repository that is not the
		// project (sandbox.MadeMountPoints): it makes none.
		in.NoMadeMounts = !supervisedOutput()
		return in
	}
	// Each folder opens only through the fence, and only one that exists
	// (sandbox.AlsoWriteProblem): any other refuses the run.
	if len(alsoWrite) > 0 {
		in := input()
		for _, f := range alsoWrite {
			if why := sandbox.AlsoWriteProblem(in, f); why != "" {
				fmt.Fprintf(wordsErr, "jhon sandbox: --also-write %s: %s, so nothing was run; fix: write inside the folders the sandbox opens, or to scratch ($TMPDIR)\n", f, why)
				return sandboxRefused, nil
			}
		}
	}
	program := argv[i+1:]
	// The sandbox hides the registry's folder where it exists when the
	// sandbox is read (sandbox.Input.Registry): the first run, which makes
	// it, reads the sandbox again once it is there.
	_, err := os.Stat(runRegistry().Dir)
	registryThere := err == nil
	// kept is why a line asked to run outside the sandbox runs in it: the
	// note of its failure names it (sandbox.DeliveryNoteAt, T251).
	var kept *sandbox.Problem
	if profile == sandbox.Unsandboxed {
		// git runs with the repository's hooks, ssh command, helpers and
		// transports overridden (sandbox.UnsandboxedEnv, L1306), only for a
		// repository whose configuration is on the allowlist and whose git
		// folders hold no link (repositoryGitProblem, T249 A2, L39, L40; the
		// line runs in the sandbox otherwise, with a note), and the line
		// with a PATH no sandboxed command may change (sandbox.OutsidePath,
		// T249 A1): what this process runs from here on (git) too.
		// It runs only while no sandboxed command that can write what it
		// reads runs, and none starts until it ends (sandbox.Registry, L34,
		// L37).
		// A line that ends up in the work profile keeps its PATH.
		// Only for the project it was taken from: the working folder or the
		// --project value as written (sandbox.Input.ProjectProblem, L4);
		// anything else runs in the sandbox, which refuses it.
		// A git repository inside a sandbox.allow_write folder counts as the
		// project (sandbox.Outside, T251, L1722): its line runs outside with
		// the same checks, its anchors once in the registry
		// (Input.LineFoldersProblem), and its own merge gate.
		in := sandboxInput(pinned)
		in.ProjectFrom = "."
		if pinned != "" {
			in.ProjectFrom = pinnedAs
		}
		kept = in.ProjectProblem()
		top, ok := "", false
		if kept == nil {
			top, kept, ok = sandbox.Outside(sandbox.ThisHost(), in, program)
		}
		if ok {
			leave, refused := enterRegistry(sandbox.KindOutside, sandbox.OutsideAreas(in, program[2]))
			if refused != "" {
				fmt.Fprintln(wordsErr, refused)
				return sandboxRefused, nil
			}
			// From here on nothing reads a fact remembered before the
			// registry (Input.Fresh, L1732): a sandboxed command could still
			// change the disk then.
			in = in.Fresh()
			path := os.Getenv("PATH")
			os.Setenv("PATH", sandbox.OutsidePath(in))
			// Every folder the line writes or works in, which the checks
			// read by its path, is anchored now that nothing moves it
			// (L1729 B2, L1731), for the project's lines too.
			kept = in.LineFoldersProblem(program[2], top)
			// docker loads CLI plugins from its configuration folder (T250
			// L43d): none a sandboxed command may change.
			if kept == nil {
				kept = in.DockerConfigProblem(program[2])
			}
			var gate [][2]string
			if kept == nil {
				gate = mergeGateEntries(pinned)
				if top != "" {
					gate = mergeGateEntries(top)
				}
				kept = repositoryGitProblem(in, program[2], gate, top)
			}
			// A deploy tool's patterns reach it as written (sandbox.OutsideArgv,
			// T285): no file named after the judgement becomes its option.
			if kept == nil {
				run := sandbox.OutsideArgv(program, in.DeployTools)
				code, err := sandboxProgram(run[0], run, append(sandbox.UnsandboxedEnv(os.Environ(), ownerCredentialHelpers(), gate...), hook.AgentVariable+"=1"), sandbox.Unsandboxed, "", "", "", nil, nil, nil)
				leave()
				return code, err
			}
			leave()
			os.Setenv("PATH", path)
			fmt.Fprintln(wordsErr, "jhon sandbox: "+kept.Reason+"; the line runs in the sandbox instead")
		}
		profile = sandbox.Work
	}
	in := input()
	bwrap, p := runProblem(in)
	// A sandbox.allow_write folder that does not exist yet is made here,
	// outside the sandbox, where that is safe (sandbox.CreateAllowWrite,
	// T239), only once nothing else stops the run: settings a sandboxed
	// command could have written make no folder. The sandbox is then read
	// and checked again with the new folders there.
	var missing []sandbox.MissingFolder
	// So are the sandbox's own stores, which the sandbox then pins
	// (sandbox.EnsureOwnStores, T250 A5); a link a command put in place of
	// one is replaced, and the note says so.
	if p == nil {
		var created []string
		created, missing = sandbox.CreateAllowWrite(in)
		made, fixed := sandbox.EnsureOwnStores(in)
		for _, f := range fixed {
			fmt.Fprintf(wordsErr, "jhon sandbox: the sandbox's own store %s was a link to %s, which a sandboxed command may have put there, so installs inside would have failed on a read-only store; it is a folder of its own again\n", f[0], f[1])
		}
		if len(created) > 0 || len(made) > 0 || len(fixed) > 0 {
			in = input()
			bwrap, p = runProblem(in)
		}
	}
	if p != nil {
		fmt.Fprintf(wordsErr, "jhon sandbox: %s, so nothing was run; fix: %s\n", p.Reason, p.Fix)
		return sandboxRefused, nil
	}
	// It runs only while no line that runs outside the sandbox and reads
	// what it can write runs (sandbox.Registry, L34, L37).
	leave, refused := enterRegistry(sandbox.KindSandboxed, sandbox.WritableAreas(in))
	if refused != "" {
		fmt.Fprintln(wordsErr, refused)
		return sandboxRefused, nil
	}
	if !registryThere {
		in = input()
	}
	// What runs here runs for an agent (T219 S9): git's merge gate judges it.
	// Its installs go to the sandbox's own stores, copied (T250 A5).
	env := append(sandbox.WithEnv(append(os.Environ(), sandbox.UVToolEnv(in)...), sandbox.StoreEnv(in)), hook.AgentVariable+"=1")
	refusal := func(path string) string { return sandbox.Refusal(in, path, missing) }
	// Each bind is opened here, last, with no link followed and a writable
	// one only through the path its checks judged, and bubblewrap mounts
	// the descriptor (sandbox.Open, T248): a folder swapped for a link
	// after the checks is not followed, and one swapped before refuses the
	// run, as does a kernel or seccomp filter without openat2.
	// No descriptor a caller left open reaches bubblewrap or the program,
	// but the binds' (sandbox.CloseInherited, L4).
	if err := sandbox.CloseInherited(); err != nil {
		leave()
		fmt.Fprintf(wordsErr, "jhon sandbox: the descriptors this command inherited cannot be closed for the program (%v), so nothing was run; fix: run it again from a shell that leaves no descriptor open\n", err)
		return sandboxRefused, nil
	}
	// The project's top is checked against where it was taken from, the
	// working folder or the --project value as written (L4).
	in.ProjectFrom = "."
	if pinned != "" {
		in.ProjectFrom = pinnedAs
	}
	// The note of the project's own cdk the line runs (T286 S4, L50 D6).
	copyNote, untaken := sandbox.ProjectCDK(sandbox.ThisHost(), in, program)
	// The bridge of sandbox.deploy_tools (T286): a script's call of one
	// runs it in a sandbox of its own; none on a terminal or with no tool.
	// A line that runs the project's own cdk has the trusted cdk run in the
	// copy's place where the bridge hands the owner's credentials (T286
	// S5): the bridge then says the copy's note only if no call took it.
	if br := runBridge(in, bwrap, program); br != nil {
		defer br.Close()
		if copyNote != "" {
			// When only the first node on PATH keeps the trusted cdk out of
			// the copy's place (a dispatcher shim, a writable folder), the
			// note says so, with the fix.
			if armed, why := br.Substitute(sandbox.ThisHost(), in); armed {
				br.SetCopyNote(copyNote, untaken)
			} else if why != "" {
				copyNote += "; it does not in this run: " + why
			}
		}
		in.Bridge = br.View()
		runStarted, runEndNote = br.SetRoot, br.EndNote
	}
	// The empty read-only folders this run makes for a missing .claude or
	// .pi of a repository top in an opened folder are removed again when
	// it ends, each only while it is empty (T273b, B1).
	made := sandbox.MadeMountPoints(in)
	defer sandbox.RemoveMadeMountPoints(made)
	bound, p := sandbox.Open(in)
	if p != nil {
		leave()
		fmt.Fprintf(wordsErr, "jhon sandbox: %s, so nothing was run; fix: %s\n", p.Reason, p.Fix)
		return sandboxRefused, nil
	}
	// The program starts through jhon sandbox enter, which checks inside
	// the sandbox that every bind is the folder checked here, mounted where
	// it was meant to be (sandbox.Bound.Command, L4).
	// A supervised run learns from enter whether the program started
	// (sandbox.Bound.Started, L11), not from what the program printed.
	var started *os.File
	if supervisedOutput() {
		if started, err = bound.Started(); err != nil {
			bound.Close()
			leave()
			fmt.Fprintf(wordsErr, "jhon sandbox: the sandbox's start cannot be watched (%v), so nothing was run; fix: run the command again\n", err)
			return sandboxRefused, nil
		}
		defer started.Close()
	}
	// The line's deploy note (T285) and, once, the note of the project's own
	// cdk the line runs (T286 S4, L50 D6), which the bridge leaves out when
	// the trusted cdk took the copy's place (S5).
	runNote := sandbox.DeployNoteAt(sandbox.ThisHost(), in, program, kept)
	if copyNote != "" {
		if runNote != "" {
			runNote += "; "
		}
		runNote += copyNote
	}
	code, err := sandboxProgram(bwrap, append(append([]string{bwrap}, bound.Args...), bound.Command(program)...), env, profile, sandbox.DeliveryNoteAt(sandbox.ThisHost(), in, program, kept), runNote, sandbox.DockerNote(in), refusal, bound, started)
	bound.Close()
	leave()
	return code, err
}
